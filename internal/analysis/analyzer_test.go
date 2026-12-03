package analysis

import "testing"

func TestPolicyForSemanticsKeepsSourceTypesDistinct(t *testing.T) {
	cases := []struct {
		semantics, class, direction string
		confidence                  float64
	}{
		{"geographic-reference-not-malicious", "geographic_reference", "unknown", 0.5},
		{"candidate-only-requires-corroboration", "candidate", "unknown", 0.25},
		{"outbound-destination-intelligence", "outbound_destination", "outbound", 0.65},
		{"distinguish-peer-dht-bootstrap-and-flow; no-auto-malicious-classification", "network_behavior_reference", "unknown", 0.4},
		{"", "unclassified_reference", "unknown", 0.35},
	}
	for _, tc := range cases {
		got := PolicyForSemantics(tc.semantics)
		if got.Classification != tc.class || got.Direction != tc.direction || got.Confidence != tc.confidence {
			t.Errorf("PolicyForSemantics(%q)=%+v", tc.semantics, got)
		}
	}
}

func TestEffectiveAnalyzerVersionTracksSourcePolicy(t *testing.T) {
	a := effectiveAnalyzerVersion("candidate-only-requires-corroboration")
	b := effectiveAnalyzerVersion("outbound-destination-intelligence")
	if a == b {
		t.Fatal("different source semantics must produce different analysis identities")
	}
	if a != effectiveAnalyzerVersion("candidate-only-requires-corroboration") {
		t.Fatal("analysis identity must be deterministic")
	}
}
