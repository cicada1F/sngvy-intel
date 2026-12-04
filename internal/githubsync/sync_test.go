package githubsync

import "testing"

func TestManifestSelection(t *testing.T) {
	r := Repository{Include: []string{"**/*.go", "README.md"}, Exclude: []string{"vendor/**", "node_modules/**"}}
	cases := []struct {
		path string
		want bool
	}{
		{"main.go", true}, {"internal/api/server.go", true}, {"README.md", true},
		{"vendor/lib.go", false}, {"node_modules/pkg/index.go", false}, {"config/app.yaml", false},
	}
	for _, tc := range cases {
		if got := selected(r, tc.path); got != tc.want {
			t.Errorf("selected(%q)=%v, want %v", tc.path, got, tc.want)
		}
	}
}
func TestEmptyIncludeMeansAllExceptExcludes(t *testing.T) {
	r := Repository{Exclude: []string{"vendor/**"}}
	if !selected(r, "cmd/main.go") {
		t.Fatal("empty include must include files by default")
	}
	if selected(r, "vendor/lib.go") {
		t.Fatal("exclude must take precedence")
	}
}

func TestManifestGlobRecursiveAndRootFiles(t *testing.T) {
	r := Repository{Include: []string{"**/*.yaml", "scripts/**"}, Exclude: []string{"**/*.lock"}}
	cases := []struct {
		path string
		want bool
	}{
		{"config.yaml", true},
		{"config/app.yaml", true},
		{"scripts/deploy/install.sh", true},
		{"scripts/cache.lock", false},
		{"README.md", false},
	}
	for _, tc := range cases {
		if got := selected(r, tc.path); got != tc.want {
			t.Errorf("selected(%q)=%v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestDecodeGitContentBase64WithWrappedLines(t *testing.T) {
	got, err := decodeGitContent("AAEC\nAw==\r\n", "base64")
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0, 1, 2, 3}
	if string(got) != string(want) {
		t.Fatalf("decoded %v, want %v", got, want)
	}
}

func TestBinaryContentIsStoredLosslesslyAsBase64(t *testing.T) {
	original := []byte{0, 0xff, 0x10, 0x80, 0x00}
	stored, encoding, digest := encodeStoredContent(original)
	if encoding != "base64" {
		t.Fatalf("encoding=%q, want base64", encoding)
	}
	decoded, err := decodeGitContent(stored, encoding)
	if err != nil {
		t.Fatal(err)
	}
	if string(decoded) != string(original) {
		t.Fatalf("binary roundtrip mismatch: %v != %v", decoded, original)
	}
	if len(digest) != 64 {
		t.Fatalf("unexpected SHA-256: %q", digest)
	}
}

func TestUTF8ContentRemainsReadable(t *testing.T) {
	original := []byte("hello, мир\n")
	stored, encoding, digest := encodeStoredContent(original)
	if encoding != "utf-8" || stored != string(original) {
		t.Fatalf("unexpected UTF-8 storage: %q %q", stored, encoding)
	}
	if len(digest) != 64 {
		t.Fatalf("unexpected SHA-256: %q", digest)
	}
}

func TestDeletedPathsTracksOnlyRemovedPaths(t *testing.T) {
	previous := map[string]bool{"README.md": true, "old.conf": true, "same.yaml": true}
	current := map[string]bool{"README.md": true, "same.yaml": true, "new.conf": true}
	got := deletedPaths(previous, current)
	if len(got) != 1 || got[0] != "old.conf" {
		t.Fatalf("deletedPaths()=%v, want [old.conf]", got)
	}
}

func TestDeletedPathsEmptyOnFirstSnapshot(t *testing.T) {
	if got := deletedPaths(nil, map[string]bool{"README.md": true}); len(got) != 0 {
		t.Fatalf("first snapshot must not invent deletions: %v", got)
	}
}

func TestHistoricalBaselineOnlyUsesReachablePreviouslySyncedHead(t *testing.T) {
	cases := []struct {
		name  string
		head  string
		found bool
		want  bool
	}{
		{name: "first sync", want: false},
		{name: "legacy backfill", head: "newest-head", found: false, want: false},
		{name: "force pushed branch", head: "old-head", found: false, want: false},
		{name: "incremental sync", head: "stored-head", found: true, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldSeedHistoricalBaseline(tc.head, tc.found); got != tc.want {
				t.Fatalf("shouldSeedHistoricalBaseline(%q,%v)=%v, want %v", tc.head, tc.found, got, tc.want)
			}
		})
	}
}

func TestCompareFileStatesClassifiesForkContributionWithoutIOCJudgement(t *testing.T) {
	upstream := map[string]string{
		"README.md": "same-sha",
		"main.go":   "upstream-sha",
		"old.go":    "old-sha",
	}
	fork := map[string]string{
		"README.md": "same-sha",
		"main.go":   "fork-sha",
		"extra.go":  "extra-sha",
	}
	got := CompareFileStates(upstream, fork)
	if len(got) != 4 {
		t.Fatalf("got %d path differences, want 4: %#v", len(got), got)
	}
	want := map[string]string{
		"README.md": "identical",
		"main.go":   "modified",
		"old.go":    "upstream_only",
		"extra.go":  "fork_only",
	}
	for _, diff := range got {
		if diff.Status != want[diff.Path] {
			t.Errorf("%s status=%q, want %q", diff.Path, diff.Status, want[diff.Path])
		}
	}
	if got[0].Path != "README.md" || got[1].Path != "extra.go" || got[2].Path != "main.go" || got[3].Path != "old.go" {
		t.Fatalf("comparison output is not deterministic: %#v", got)
	}
}

func TestGitBlobSHAUsesGitObjectFraming(t *testing.T) {
	got := gitBlobSHA([]byte("hello\n"))
	want := "ce013625030ba8dba906f756967f9e9ca394464a"
	if got != want {
		t.Fatalf("gitBlobSHA()=%s, want %s", got, want)
	}
	if err := verifyGitBlob(want, []byte("hello\n")); err != nil {
		t.Fatalf("valid Git blob rejected: %v", err)
	}
	if err := verifyGitBlob(want, []byte("tampered\n")); err == nil {
		t.Fatal("tampered Git blob must fail verification")
	}
}
