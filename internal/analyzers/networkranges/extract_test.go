package networkranges

import (
	"reflect"
	"testing"
)

func TestExtractCanonicalRanges(t *testing.T) {
	got := Extract("RU 1.2.3.4 1.2.3.0/24 1.2.3.9/24 2001:db8::1 2001:db8::/32 invalid 999.1.1.1")
	want := []string{"1.2.3.0/24", "1.2.3.4", "2001:db8::/32", "2001:db8::1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestExtractPrefixesExcludesBareHostsAndPartitionsFamilies(t *testing.T) {
	got := ExtractPrefixes("host 192.0.2.1 192.0.2.7/24 192.0.2.0/24 2001:db8::1 2001:db8::abcd/48 invalid/99")
	want := []string{"192.0.2.0/24", "2001:db8::/48"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}
