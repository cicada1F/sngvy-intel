package config

import (
	"os"
	"testing"
)

func TestManifestHasThirteenDistinctRepositories(t *testing.T) {
	c, err := Load("../../config/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.GitHub.Repos) != 13 {
		t.Fatalf("want 13 repos, got %d", len(c.GitHub.Repos))
	}
	if c.Publisher.ProductionPublishEnabled {
		t.Fatal("production publishing must remain disabled")
	}
}

func TestRepositoryManifestRetainsSourceSemanticsAndOutputs(t *testing.T) {
	repos, err := LoadRepositoryManifest("../../config/repositories/manifest.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 13 {
		t.Fatalf("want 13 repositories, got %d", len(repos))
	}
	byName := map[string]Repo{}
	for _, r := range repos {
		byName[r.Owner+"/"+r.Name] = r
	}
	if got := byName["sngvy/AntiScanner"].Semantics; got != "candidate-only-requires-corroboration" {
		t.Fatalf("AntiScanner semantics lost: %q", got)
	}
	if got := byName["sngvy/SpamhausBlocker"].Semantics; got != "outbound-destination-intelligence" {
		t.Fatalf("Spamhaus semantics lost: %q", got)
	}
	if got := byName["sngvy/RussianSubnetsHandbook"].Outputs; len(got) != 2 || got[0] != "network-ranges-ipv4" || got[1] != "network-ranges-ipv6" {
		t.Fatalf("RussianSubnets outputs lost: %#v", got)
	}
}

func TestRepositoryManifestRejectsUnknownFields(t *testing.T) {
	path := t.TempDir() + "/manifest.yaml"
	body := "version: 1\nrepositories:\n  - owner: example\n    name: repo\n    branch: main\n    profile: test\n    semantics: reference\n    unknowable: true\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRepositoryManifest(path); err == nil {
		t.Fatal("expected unknown manifest field to be rejected")
	}
}

func TestRepositoryManifestRejectsInvalidGlobAndTrailingDocument(t *testing.T) {
	path := t.TempDir() + "/manifest.yaml"
	invalidGlob := "version: 1\nrepositories:\n  - owner: example\n    name: repo\n    branch: main\n    profile: test\n    semantics: reference\n    include: ['[']\n"
	if err := os.WriteFile(path, []byte(invalidGlob), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRepositoryManifest(path); err == nil {
		t.Fatal("expected invalid glob to be rejected")
	}
	trailing := "version: 1\nrepositories:\n  - owner: example\n    name: repo\n    branch: main\n    profile: test\n    semantics: reference\n---\nextra: true\n"
	if err := os.WriteFile(path, []byte(trailing), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRepositoryManifest(path); err == nil {
		t.Fatal("expected trailing YAML document to be rejected")
	}
}
