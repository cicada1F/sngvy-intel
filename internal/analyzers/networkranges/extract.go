// Package networkranges extracts canonical network ranges without assigning maliciousness.
package networkranges

import (
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

var candidate = regexp.MustCompile(`(?i)(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?:/[0-9]{1,2})?|[0-9a-f:]{2,}(?:/[0-9]{1,3})?`)

// Extract returns canonical, deduplicated IP addresses and prefixes. It deliberately
// does not infer geography, reputation, direction, or a ban decision.
func Extract(input string) []string {
	set := make(map[string]struct{})
	for _, raw := range candidate.FindAllString(input, -1) {
		raw = strings.Trim(raw, "[](){}<>,;\"'`")
		if p, err := netip.ParsePrefix(raw); err == nil {
			set[p.Masked().String()] = struct{}{}
			continue
		}
		if a, err := netip.ParseAddr(raw); err == nil {
			set[a.String()] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// ExtractPrefixes returns only explicit CIDR prefixes. Bare host addresses are
// intentionally excluded: this analyzer builds subnet reference artifacts,
// not an IP-host list. Prefixes are masked to their canonical network address.
func ExtractPrefixes(input string) []string {
	set := make(map[string]struct{})
	for _, raw := range candidate.FindAllString(input, -1) {
		raw = strings.Trim(raw, "[](){}<>,;\"'`")
		if !strings.Contains(raw, "/") {
			continue
		}
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			continue
		}
		set[p.Masked().String()] = struct{}{}
	}
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}
