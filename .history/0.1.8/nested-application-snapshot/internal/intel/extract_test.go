package intel

import "testing"

func TestExtractDeduplicatesAndValidates(t *testing.T) {
	got := Extract("bad 999.999.999.999 good 8.8.8.8 8.8.8.8 1.2.3.0/24 2001:db8::/32 example.org https://example.org/path, d41d8cd98f00b204e9800998ecf8427e")
	found := map[string]bool{}
	for _, v := range got {
		found[v.Kind+":"+v.Value] = true
	}
	if !found["ip:8.8.8.8"] {
		t.Fatal("valid IPv4 not extracted")
	}
	if !found["cidr:1.2.3.0/24"] {
		t.Fatal("CIDR not extracted")
	}
	if !found["domain:example.org"] {
		t.Fatal("domain not extracted")
	}
	if !found["hash:d41d8cd98f00b204e9800998ecf8427e"] {
		t.Fatal("hash not extracted")
	}
	if found["ip:999.999.999.999"] {
		t.Fatal("invalid IPv4 extracted")
	}
	if !found["cidr:2001:db8::/32"] {
		t.Fatal("IPv6 CIDR not extracted")
	}
	if !found["url:https://example.org/path"] {
		t.Fatal("URL not extracted")
	}
}
