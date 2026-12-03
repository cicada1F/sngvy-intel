package analysis

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// TrafficGuardFeature is a conservative source-code capability signal. It
// records evidence that a code snapshot contains a recognizable mechanism;
// it does not assert that the mechanism is reachable, correct, or safe.
type TrafficGuardFeature struct {
	Name     string
	Patterns []*regexp.Regexp
}

var trafficGuardFeatures = []TrafficGuardFeature{
	{"firewall-iptables", []*regexp.Regexp{regexp.MustCompile(`(?i)iptables`), regexp.MustCompile(`(?i)iptables-restore`)}},
	{"firewall-ip6tables", []*regexp.Regexp{regexp.MustCompile(`(?i)ip6tables`)}},
	{"ipset-management", []*regexp.Regexp{regexp.MustCompile(`(?i)\bipset\b`)}},
	{"network-list-download", []*regexp.Regexp{regexp.MustCompile(`(?i)http\.Get|http\.NewRequest|Download\(`), regexp.MustCompile(`(?i)https?://`)}},
	{"ipv4-support", []*regexp.Regexp{regexp.MustCompile(`(?i)IPv4`)}},
	{"ipv6-support", []*regexp.Regexp{regexp.MustCompile(`(?i)IPv6`)}},
	{"systemd-persistence", []*regexp.Regexp{regexp.MustCompile(`(?i)systemctl|\.service|systemd`)}},
	{"firewall-persistence", []*regexp.Regexp{regexp.MustCompile(`(?i)netfilter-persistent|iptables-save|ip6tables-save|ipset\.conf`)}},
	{"logging-and-aggregation", []*regexp.Regexp{regexp.MustCompile(`(?i)rsyslog|logrotate|aggregate|\.csv`)}},
	{"install-lifecycle", []*regexp.Regexp{regexp.MustCompile(`(?i)install`)}},
	{"uninstall-lifecycle", []*regexp.Regexp{regexp.MustCompile(`(?i)uninstall`)}},
	{"privileged-command-execution", []*regexp.Regexp{regexp.MustCompile(`(?i)exec\.Command|RunShell|sudo|CheckRootPrivileges`)}},
	{"firewall-destructive-operations", []*regexp.Regexp{regexp.MustCompile(`(?i)FlushAll|FlushChain|iptables.*-F|ip6tables.*-F`)}},
}

type TrafficGuardDelta struct {
	Upstream, Fork string
	ComparedPaths  int
	FeatureDeltas  int
	Persisted      int64
}

// AnalyzeTrafficGuardComparison fingerprints recognizable implementation
// features in the already-pinned upstream/fork file comparison. It is
// deliberately evidence-oriented: presence is not proof of runtime behavior.
func AnalyzeTrafficGuardComparison(ctx context.Context, db *sql.DB) ([]TrafficGuardDelta, error) {
	if db == nil {
		return nil, fmt.Errorf("traffic-guard analysis requires database")
	}
	rows, err := db.QueryContext(ctx, `
SELECT DISTINCT uc.owner||'/'||uc.name, fc.owner||'/'||fc.name,
 c.upstream_repository_id,c.upstream_commit_sha,c.fork_repository_id,c.fork_commit_sha
FROM repository_comparisons c
JOIN repositories uc ON uc.id=c.upstream_repository_id
JOIN repositories fc ON fc.id=c.fork_repository_id
WHERE lower(uc.name)='traffic-guard' AND lower(fc.name)='traffic-guard'
ORDER BY c.upstream_commit_sha,c.fork_commit_sha`)
	if err != nil {
		return nil, err
	}
	type pair struct {
		upstream, fork   string
		uid, fid         int64
		ucommit, fcommit string
	}
	var pairs []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.upstream, &p.fork, &p.uid, &p.ucommit, &p.fid, &p.fcommit); err != nil {
			rows.Close()
			return nil, err
		}
		pairs = append(pairs, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	results := make([]TrafficGuardDelta, 0, len(pairs))
	for _, p := range pairs {
		res := TrafficGuardDelta{Upstream: p.upstream, Fork: p.fork}
		files, err := db.QueryContext(ctx, `SELECT path,upstream_blob_sha,fork_blob_sha FROM repository_comparisons WHERE upstream_repository_id=? AND upstream_commit_sha=? AND fork_repository_id=? AND fork_commit_sha=? ORDER BY path`, p.uid, p.ucommit, p.fid, p.fcommit)
		if err != nil {
			return results, err
		}
		type filePair struct{ path, upstreamSHA, forkSHA string }
		var snapshots []filePair
		for files.Next() {
			var f filePair
			if err := files.Scan(&f.path, &f.upstreamSHA, &f.forkSHA); err != nil {
				files.Close()
				return results, err
			}
			snapshots = append(snapshots, f)
		}
		if err := files.Err(); err != nil {
			files.Close()
			return results, err
		}
		files.Close()
		res.ComparedPaths = len(snapshots)
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return results, err
		}
		for _, f := range snapshots {
			// Documentation is useful as context, but it is not implementation
			// evidence. Keep this first capability pass scoped to source/config files.
			if strings.HasSuffix(strings.ToLower(f.path), ".md") {
				continue
			}
			upText, err := readBlobText(ctx, tx, f.upstreamSHA)
			if err != nil {
				tx.Rollback()
				return results, err
			}
			forkText, err := readBlobText(ctx, tx, f.forkSHA)
			if err != nil {
				tx.Rollback()
				return results, err
			}
			for _, feature := range trafficGuardFeatures {
				uEvidence := featureEvidence(feature, upText)
				fEvidence := featureEvidence(feature, forkText)
				if len(uEvidence) == 0 && len(fEvidence) == 0 {
					continue
				}
				delta := "shared"
				if len(uEvidence) == 0 {
					delta = "added_in_fork"
				} else if len(fEvidence) == 0 {
					delta = "missing_in_fork"
				}
				usum := sha256.Sum256([]byte(upText))
				fsum := sha256.Sum256([]byte(forkText))
				result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO traffic_guard_semantic_deltas(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path,feature,delta,upstream_evidence,fork_evidence,upstream_content_sha256,fork_content_sha256,analyzer_version,observed_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, p.uid, p.ucommit, p.fid, p.fcommit, f.path, feature.Name, delta, strings.Join(uEvidence, "; "), strings.Join(fEvidence, "; "), hex.EncodeToString(usum[:]), hex.EncodeToString(fsum[:]), "traffic-guard-features-0.1.0", time.Now().UTC().Format(time.RFC3339Nano))
				if err != nil {
					tx.Rollback()
					return results, err
				}
				if n, e := result.RowsAffected(); e == nil {
					res.Persisted += n
				}
				res.FeatureDeltas++
			}
		}
		if err := tx.Commit(); err != nil {
			return results, err
		}
		results = append(results, res)
	}
	return results, nil
}

func readBlobText(ctx context.Context, tx *sql.Tx, sha string) (string, error) {
	if sha == "" {
		return "", nil
	}
	var content, encoding string
	err := tx.QueryRowContext(ctx, `SELECT content,content_encoding FROM content_blobs WHERE git_blob_sha=?`, sha).Scan(&content, &encoding)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if encoding == "base64" {
		b, e := base64.StdEncoding.DecodeString(content)
		if e != nil {
			return "", fmt.Errorf("decode blob %s: %w", sha, e)
		}
		content = string(b)
	}
	return content, nil
}

func featureEvidence(feature TrafficGuardFeature, content string) []string {
	if content == "" {
		return nil
	}
	var found []string
	for i, p := range feature.Patterns {
		if p.MatchString(content) {
			found = append(found, fmt.Sprintf("pattern_%d:%s", i+1, p.String()))
		}
	}
	sort.Strings(found)
	return found
}

// The lexical feature rules are intentionally testable and deterministic.
func HasTrafficGuardFeature(name, content string) bool {
	for _, feature := range trafficGuardFeatures {
		if feature.Name == name {
			return len(featureEvidence(feature, content)) > 0
		}
	}
	return false
}
