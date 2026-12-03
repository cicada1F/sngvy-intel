package analysis

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"git.cherryon.art/cherrygit/sngvy-intel/internal/analyzers/networkranges"
)

type rangeArtifactRecord struct {
	Prefix        string `json:"prefix"`
	Family        int    `json:"family"`
	Repository    string `json:"repository"`
	Path          string `json:"path"`
	Commit        string `json:"commit"`
	ObservedAt    string `json:"observed_at"`
	Semantics     string `json:"source_semantics"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
}

// recordNetworkRangeSnapshot appends a per-file range snapshot. Ranges removed
// from a changed file receive an explicit absent observation; older facts stay.
func recordNetworkRangeSnapshot(ctx context.Context, tx *sql.Tx, repoID int64, path, commit, fileState, body, semantics, contentSHA, observedAt string) error {
	current := make(map[string]bool)
	if fileState == "present" {
		for _, prefix := range networkranges.ExtractPrefixes(body) {
			current[prefix] = true
		}
	}
	rows, err := tx.QueryContext(ctx, `
SELECT nr.id, nr.prefix, o.state
FROM network_ranges nr
JOIN network_range_observations o ON o.range_id=nr.id
WHERE o.repository_id=? AND o.file_path=?
AND NOT EXISTS (
 SELECT 1
 FROM network_range_observations newer
 JOIN commits newer_commit ON newer_commit.repository_id=newer.repository_id AND newer_commit.sha=newer.commit_sha
 JOIN commits older_commit ON older_commit.repository_id=o.repository_id AND older_commit.sha=o.commit_sha
 WHERE newer.range_id=o.range_id AND newer.repository_id=o.repository_id AND newer.file_path=o.file_path
 AND (
   COALESCE(NULLIF(newer_commit.committed_at,''),newer_commit.observed_at) > COALESCE(NULLIF(older_commit.committed_at,''),older_commit.observed_at)
   OR (COALESCE(NULLIF(newer_commit.committed_at,''),newer_commit.observed_at) = COALESCE(NULLIF(older_commit.committed_at,''),older_commit.observed_at) AND newer_commit.id>older_commit.id)
 )
)`, repoID, path)
	if err != nil {
		return err
	}
	type previous struct {
		id            int64
		prefix, state string
	}
	var old []previous
	for rows.Next() {
		var item previous
		if err := rows.Scan(&item.id, &item.prefix, &item.state); err != nil {
			rows.Close()
			return err
		}
		old = append(old, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range old {
		if current[item.prefix] || item.state != "present" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO network_range_observations(range_id,repository_id,file_path,commit_sha,state,source_semantics,content_sha256,observed_at) VALUES(?,?,?,?, 'absent',?,?,?)`, item.id, repoID, path, commit, semantics, contentSHA, observedAt); err != nil {
			return err
		}
	}
	for prefix := range current {
		parsed, err := netip.ParsePrefix(prefix)
		if err != nil {
			return fmt.Errorf("internal non-canonical prefix %q: %w", prefix, err)
		}
		family := 6
		if parsed.Addr().Is4() {
			family = 4
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO network_ranges(family,prefix,first_seen,last_seen) VALUES(?,?,?,?) ON CONFLICT(family,prefix) DO UPDATE SET first_seen=MIN(network_ranges.first_seen,excluded.first_seen),last_seen=MAX(network_ranges.last_seen,excluded.last_seen)`, family, prefix, observedAt, observedAt); err != nil {
			return err
		}
		var rangeID int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM network_ranges WHERE family=? AND prefix=?`, family, prefix).Scan(&rangeID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO network_range_observations(range_id,repository_id,file_path,commit_sha,state,source_semantics,content_sha256,observed_at) VALUES(?,?,?,?, 'present',?,?,?)`, rangeID, repoID, path, commit, semantics, contentSHA, observedAt); err != nil {
			return err
		}
	}
	return nil
}

// ExportNetworkRangeArtifacts writes local, reviewable IPv4/IPv6 staging files.
// The plain-text files are suitable as range-list inputs; JSONL sidecars retain
// source provenance. No CrowdSec or production configuration is modified.
func ExportNetworkRangeArtifacts(ctx context.Context, db *sql.DB, dir string) error {
	if db == nil || strings.TrimSpace(dir) == "" {
		return fmt.Errorf("database and staging directory are required")
	}
	var repoID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM repositories WHERE owner='sngvy' AND name='RussianSubnetsHandbook'`).Scan(&repoID); err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, `
SELECT f.path, f.commit_sha, f.observed_at, f.content, f.content_encoding, f.content_sha256
FROM files f
WHERE f.repository_id=?
  AND f.id=(SELECT MAX(latest.id) FROM files latest WHERE latest.repository_id=f.repository_id AND latest.path=f.path)
  AND f.state='present'
ORDER BY f.path`, repoID)
	if err != nil {
		return err
	}
	var records []rangeArtifactRecord
	for rows.Next() {
		var path, commit, observedAt, content, encoding, contentSHA string
		if err := rows.Scan(&path, &commit, &observedAt, &content, &encoding, &contentSHA); err != nil {
			rows.Close()
			return err
		}
		var body []byte
		switch encoding {
		case "utf-8":
			body = []byte(content)
		case "base64":
			body, err = base64.StdEncoding.DecodeString(content)
			if err != nil {
				rows.Close()
				return fmt.Errorf("decode current range file %s: %w", path, err)
			}
			if !utf8.Valid(body) {
				continue
			}
		default:
			continue
		}
		for _, value := range networkranges.ExtractPrefixes(string(body)) {
			prefix, parseErr := netip.ParsePrefix(value)
			if parseErr != nil {
				rows.Close()
				return parseErr
			}
			family := 6
			if prefix.Addr().Is4() {
				family = 4
			}
			records = append(records, rangeArtifactRecord{Prefix: value, Family: family, Repository: "sngvy/RussianSubnetsHandbook", Path: path, Commit: commit, ObservedAt: observedAt, Semantics: "geographic-reference-not-malicious", ContentSHA256: contentSHA})
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if err := validateNetworkRangeRecords(records); err != nil {
		return fmt.Errorf("validate network range export: %w", err)
	}
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	for _, family := range []int{4, 6} {
		label := fmt.Sprintf("ipv%d", family)
		var prefixes []string
		var provenance strings.Builder
		for _, rec := range records {
			if rec.Family != family {
				continue
			}
			prefixes = append(prefixes, rec.Prefix)
			b, _ := json.Marshal(rec)
			provenance.Write(b)
			provenance.WriteByte('\n')
		}
		sort.Strings(prefixes)
		prefixes = uniqueStrings(prefixes)
		textContent := strings.Join(prefixes, "\n")
		if len(prefixes) > 0 {
			textContent += "\n"
		}
		if err := writeStagedArtifact(ctx, db, filepath.Join(dir, label+".txt"), "network-ranges-"+label, []byte(textContent)); err != nil {
			return err
		}
		if err := writeStagedArtifact(ctx, db, filepath.Join(dir, label+".provenance.jsonl"), "network-ranges-"+label+"-provenance", []byte(provenance.String())); err != nil {
			return err
		}
	}
	return nil
}

func uniqueStrings(in []string) []string {
	if len(in) == 0 {
		return in
	}
	out := in[:1]
	for _, value := range in[1:] {
		if value != out[len(out)-1] {
			out = append(out, value)
		}
	}
	return out
}

func writeStagedArtifact(ctx context.Context, db *sql.DB, path, name string, content []byte) error {
	tmpFile, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	if _, err := tmpFile.Write(content); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := tmpFile.Chmod(0640); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	sum := sha256.Sum256(content)
	_, err = db.ExecContext(ctx, `INSERT INTO staging_artifacts(asset_type,name,path,content_sha256,validation_state,validation_report,created_at) SELECT 'network_range',?,?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM staging_artifacts WHERE asset_type='network_range' AND name=? AND content_sha256=?)`, name, path, hex.EncodeToString(sum[:]), "validated", "canonical CIDR output; source provenance retained in SQLite and JSONL sidecar", time.Now().UTC().Format(time.RFC3339Nano), name, hex.EncodeToString(sum[:]))
	return err
}

func validateNetworkRangeRecords(records []rangeArtifactRecord) error {
	for _, rec := range records {
		prefix, err := netip.ParsePrefix(rec.Prefix)
		if err != nil {
			return fmt.Errorf("invalid prefix %q: %w", rec.Prefix, err)
		}
		if prefix.Masked().String() != rec.Prefix {
			return fmt.Errorf("prefix %q is not canonical", rec.Prefix)
		}
		family := 6
		if prefix.Addr().Is4() {
			family = 4
		}
		if family != rec.Family {
			return fmt.Errorf("prefix %q family %d does not match stored family %d", rec.Prefix, family, rec.Family)
		}
		if rec.Repository != "sngvy/RussianSubnetsHandbook" || rec.Path == "" || rec.Commit == "" {
			return fmt.Errorf("prefix %q has incomplete source provenance", rec.Prefix)
		}
	}
	return nil
}
