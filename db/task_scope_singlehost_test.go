package db

import "testing"

// TestSingleHostCIDR locks the fix for the scope-approval banner: a /32 or /128
// must classify as a single host ("ip"), so operator approval of an
// auto-discovered host promotes that row rather than inserting a duplicate.
// Example addresses use the RFC 5737 / RFC 3849 documentation ranges.
func TestSingleHostCIDR(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"192.0.2.1/32":      "ip",
		"198.51.100.193/32": "ip",
		"198.51.100.0/24":   "cidr",
		"203.0.113.0/24":    "cidr",
		"2001:db8::1/128":   "ip",
		"2001:db8::/48":     "cidr",
	}
	for v, want := range cases {
		if got := hostPrefixKind("cidr", v); got != want {
			t.Errorf("hostPrefixKind(cidr, %q) = %q, want %q", v, got, want)
		}
	}
}
