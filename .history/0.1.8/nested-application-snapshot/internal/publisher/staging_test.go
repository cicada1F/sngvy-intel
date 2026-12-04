package publisher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteAlwaysMarksAssetAsStagingOnly(t *testing.T) {
	dir := t.TempDir()
	path, err := (Publisher{Dir: dir}).Write(Asset{Name: "../../candidate", Type: "scenario", Source: "unit-test"})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != dir {
		t.Fatalf("asset escaped staging directory: %s", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got Asset
	if err = json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "staging-only" {
		t.Fatalf("unexpected status: %q", got.Status)
	}
}
