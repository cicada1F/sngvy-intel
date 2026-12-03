package analysis

import "testing"

func TestTrafficGuardFeatureSignals(t *testing.T) {
	cases := []struct {
		name, content string
		want          bool
	}{
		{"firewall-iptables", `exec.Command("iptables", "-A", "INPUT")`, true},
		{"firewall-ip6tables", `ip6tables -A INPUT`, true},
		{"ipset-management", `ipset create SCANNERS-BLOCK hash:net`, true},
		{"systemd-persistence", `systemctl enable antiscan.service`, true},
		{"firewall-destructive-operations", `FlushChain(version, table, chain)`, true},
		{"ipv4-support", `case IPv4:`, true},
		{"ipv6-support", `case IPv6:`, true},
		{"firewall-iptables", `fmt.Println("hello")`, false},
	}
	for _, tc := range cases {
		if got := HasTrafficGuardFeature(tc.name, tc.content); got != tc.want {
			t.Errorf("HasTrafficGuardFeature(%q)=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTrafficGuardFeatureEvidenceIsStable(t *testing.T) {
	feature := TrafficGuardFeature{Name: "test", Patterns: trafficGuardFeatures[0].Patterns}
	first := featureEvidence(feature, `iptables iptables-restore`)
	second := featureEvidence(feature, `iptables iptables-restore`)
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("unexpected evidence: %v / %v", first, second)
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("evidence is not deterministic: %v / %v", first, second)
		}
	}
}
