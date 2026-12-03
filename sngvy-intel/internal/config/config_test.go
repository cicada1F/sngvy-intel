package config

import "testing"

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
