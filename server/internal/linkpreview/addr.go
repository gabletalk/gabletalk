package linkpreview

import "net/netip"

// blocked lists every range that is not a public unicast address: loopback,
// private, shared (CGNAT), link-local, documentation, benchmarking,
// multicast, reserved, and IPv6 ranges that embed an IPv4 address
// (NAT64, 6to4, Teredo, IPv4-compatible) so they cannot smuggle one in.
var blocked = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
		"::/96", "::1/128", "::ffff:0:0/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23",
		"2001:db8::/32", "2002::/16", "3fff::/20", "5f00::/16", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// PublicIP reports whether a is a public unicast address.
func PublicIP(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.Zone() != "" {
		return false
	}
	for _, p := range blocked {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// PublicAddr is the production connection rule: a public unicast address on
// port 80 or 443.
func PublicAddr(ap netip.AddrPort) bool {
	return (ap.Port() == 80 || ap.Port() == 443) && PublicIP(ap.Addr())
}
