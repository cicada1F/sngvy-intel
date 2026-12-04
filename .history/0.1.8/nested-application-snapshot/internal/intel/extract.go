package intel

import (
	"net"
	"regexp"
	"strings"
)

type Indicator struct {
	Kind       string  `json:"kind"`
	Value      string  `json:"value"`
	Direction  string  `json:"direction"`
	Confidence float64 `json:"confidence"`
}

var (
	ipv4RE   = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)
	cidrRE   = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}/(?:[0-9]|[12][0-9]|3[0-2])\b`)
	ipv6RE   = regexp.MustCompile(`(?i)(?:[0-9a-f]{0,4}:){2,}[0-9a-f:]{0,4}`)
	v6cidrRE = regexp.MustCompile(`(?i)[0-9a-f:]+/[0-9]{1,3}`)
	hashRE   = regexp.MustCompile(`\b[a-fA-F0-9]{64}\b|\b[a-fA-F0-9]{40}\b|\b[a-fA-F0-9]{32}\b`)
	domainRE = regexp.MustCompile(`(?i)\b(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}\b`)
	urlRE    = regexp.MustCompile(`(?i)\bhttps?://[^\s"'<>]+`)
)

func Extract(text string) []Indicator {
	seen := map[string]bool{}
	out := []Indicator{}
	add := func(kind, value string) {
		key := kind + "|" + strings.ToLower(value)
		if !seen[key] {
			seen[key] = true
			out = append(out, Indicator{Kind: kind, Value: value, Direction: "unknown", Confidence: 0.5})
		}
	}
	for _, value := range v6cidrRE.FindAllString(text, -1) {
		if _, _, err := net.ParseCIDR(value); err == nil {
			add("cidr", strings.ToLower(value))
		}
	}
	for _, value := range cidrRE.FindAllString(text, -1) {
		if _, _, err := net.ParseCIDR(value); err == nil {
			add("cidr", value)
		}
	}
	for _, value := range ipv4RE.FindAllString(text, -1) {
		if ip := net.ParseIP(value); ip != nil {
			add("ip", ip.String())
		}
	}
	for _, value := range ipv6RE.FindAllString(text, -1) {
		if ip := net.ParseIP(value); ip != nil && strings.Contains(value, ":") {
			add("ip", strings.ToLower(ip.String()))
		}
	}
	for _, value := range hashRE.FindAllString(text, -1) {
		add("hash", strings.ToLower(value))
	}
	for _, value := range urlRE.FindAllString(text, -1) {
		value = strings.TrimRight(value, ".,;:!?)]}")
		if value != "" {
			add("url", value)
		}
	}
	for _, value := range domainRE.FindAllString(text, -1) {
		if net.ParseIP(value) == nil {
			add("domain", strings.ToLower(value))
		}
	}
	return out
}
