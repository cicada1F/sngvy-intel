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
