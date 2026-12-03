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
