package sandbox

import (
	"context"
	"net/netip"
	"slices"
	"testing"
)

// stubLocalNetworks makes PanelNeverPrefixes see nets as the panel's
// interface addresses, and no routes or /etc/hosts, for the rest of the test.
func stubLocalNetworks(t *testing.T, nets ...localNetwork) {
	t.Helper()
	prev := localNetworks
	localNetworks = func() []localNetwork { return nets }
	t.Cleanup(func() { localNetworks = prev })
	stubHostFiles(t, nil)
}

func testPanelNetworks(t *testing.T) {
	stubLocalNetworks(t,
		localNetwork{prefix: netip.MustParsePrefix("127.0.0.1/8")},
		localNetwork{prefix: netip.MustParsePrefix("172.18.0.5/16")},                   // Docker bridge: denied whole
		localNetwork{prefix: netip.MustParsePrefix("fd00:1::5/64")},                    // ULA bridge: denied whole
		localNetwork{prefix: netip.MustParsePrefix("203.0.113.7/24")},                  // public: own address only
		localNetwork{prefix: netip.MustParsePrefix("10.8.0.2/24"), pointToPoint: true}, // VPN: own address only
		localNetwork{prefix: netip.MustParsePrefix("2606:4700:10::7/64")},              // public IPv6: own address only
	)
}

func TestPanelNeverPrefixesListsLocalNetworks(t *testing.T) {
	testPanelNetworks(t)
	never := PanelNeverPrefixes()
	for _, want := range []string{
		"127.0.0.0/8", "169.254.0.0/16", "fd00:ec2::254/128", "0.0.0.0/8",
		"172.18.0.0/16", "fd00:1::/64", "203.0.113.7/32", "10.8.0.2/32", "2606:4700:10::7/128",
		"64:ff9b:1::/48", "2002::/16", "2001::/32",
		"64:ff9b::7f00:0/104",    // NAT64 of 127.0.0.0/8
		"64:ff9b::ac12:0/112",    // NAT64 of the panel bridge 172.18.0.0/16 (inside 172.16.0.0/12: covered)
		"64:ff9b::cb00:7107/128", // NAT64 of the panel's public address
	} {
		p := netip.MustParsePrefix(want)
		if !slices.ContainsFunc(never, func(q netip.Prefix) bool { return q.Bits() <= p.Bits() && q.Contains(p.Addr()) }) {
			t.Errorf("PanelNeverPrefixes does not cover %s: %v", want, never)
		}
	}
	for _, notWant := range []string{"203.0.113.8/32", "10.8.0.3/32", "10.1.2.3/32", "2606:4700:10::8/128"} {
		p := netip.MustParsePrefix(notWant)
		if slices.ContainsFunc(never, func(q netip.Prefix) bool { return q.Contains(p.Addr()) }) {
			t.Errorf("PanelNeverPrefixes covers %s, which is not the panel's: %v", notWant, never)
		}
	}
}

// No scope opens a hard-denied or panel-local address for a panel-side tool;
// a scope still opens an RFC 1918 address that is not the panel's, and no
// scope is still needed for it.
func TestPanelEgressPolicyNoScopeOpensNever(t *testing.T) {
	testPanelNetworks(t)
	ctx := context.Background()
	wide := []string{"0.0.0.0/0", "::/0"}
	pol, err := NewPanelEgressPolicy("panel", nil, wide)
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range []string{
		"127.0.0.1", "127.1.2.3", "::1", "0.0.0.0", "0.1.2.3", "::",
		"169.254.169.254", "169.254.170.2", "fe80::1", "fd00:ec2::254", "fd20:ce::254",
		"168.63.129.16", "100.100.100.200", "100.64.0.1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254",
		"64:ff9b::7f00:1", "64:ff9b::a9fe:a9fe", "64:ff9b::ac12:9", // NAT64
		"64:ff9b:1::7f00:1",                     // local-use NAT64
		"2002:7f00:1::1",                        // 6to4 of 127.0.0.1
		"2002:a9fe:a9fe::1",                     // 6to4 of 169.254.169.254
		"2001:0:4136:e378::1",                   // Teredo
		"172.18.0.1", "172.18.0.9", "fd00:1::1", // the panel's bridge networks and their gateways
		"203.0.113.7", "10.8.0.2", "2606:4700:10::7", // the panel's own addresses
	} {
		addr := netip.MustParseAddr(ip)
		if pol.HostInScope(ip) {
			t.Errorf("HostInScope(%s) = true under %v", ip, wide)
		}
		if _, err := pol.ResolveAndCheck(ctx, ip); err == nil {
			t.Errorf("ResolveAndCheck(%s) allowed under %v", ip, wide)
		}
		if err := pol.CheckURL(ctx, "http://"+netip.AddrPortFrom(addr, 80).String()+"/"); err == nil {
			t.Errorf("CheckURL(%s) allowed under %v", ip, wide)
		}
	}
	for _, ip := range []string{"10.1.2.3", "192.168.1.10", "172.19.0.2", "203.0.113.8", "10.8.0.3", "198.51.100.1", "2606:4700::1"} {
		if _, err := pol.ResolveAndCheck(ctx, ip); err != nil {
			t.Errorf("ResolveAndCheck(%s) under %v: %v", ip, wide, err)
		}
	}
	none, err := NewPanelEgressPolicy("panel", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := none.ResolveAndCheck(ctx, "10.1.2.3"); err == nil {
		t.Error("RFC 1918 address allowed without a scope CIDR")
	}
}

// A scoped name resolving to loopback or metadata is refused even when a
// scope CIDR names that range, and so is one through a Reload.
func TestPanelEgressPolicyRefusesNamesResolvingToNever(t *testing.T) {
	testPanelNetworks(t)
	ctx := context.Background()
	resolver := func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "loop.example.com":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		case "meta.example.com":
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		case "bridge.example.com":
			return []netip.Addr{netip.MustParseAddr("172.18.0.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("198.51.100.1")}, nil
	}
	cidrs := []string{"127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12"}
	direct, err := NewPanelEgressPolicy("panel", []string{"example.com"}, cidrs)
	if err != nil {
		t.Fatal(err)
	}
	direct.Resolver = resolver
	reloaded, err := NewPanelEgressPolicy("panel", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.Resolver = resolver
	reloaded.Reload = func(context.Context) (*EgressPolicy, error) {
		return NewEgressPolicy("panel", []string{"example.com"}, cidrs, nil)
	}
	for name, pol := range map[string]*EgressPolicy{"direct": direct, "reload": reloaded} {
		for _, host := range []string{"loop.example.com", "meta.example.com", "bridge.example.com", "127.0.0.1", "169.254.169.254", "172.18.0.1"} {
			if _, err := pol.ResolveAndCheck(ctx, host); err == nil {
				t.Errorf("%s: ResolveAndCheck(%s) allowed", name, host)
			}
			if err := pol.CheckURL(ctx, "https://"+host+"/"); err == nil {
				t.Errorf("%s: CheckURL(%s) allowed", name, host)
			}
		}
		if _, err := pol.ResolveAndCheck(ctx, "www.example.com"); err != nil {
			t.Errorf("%s: in-scope public name refused: %v", name, err)
		}
		if _, err := pol.ResolveAndCheck(ctx, "172.20.0.1"); err != nil {
			t.Errorf("%s: scoped RFC 1918 address outside the panel networks refused: %v", name, err)
		}
	}
}

func TestSetPanelNeverExemptForTest(t *testing.T) {
	stubLocalNetworks(t)
	restore := SetPanelNeverExemptForTest(netip.MustParsePrefix("127.0.0.0/8"))
	pol, err := NewPanelEgressPolicy("panel", nil, []string{"127.0.0.1/32"})
	restore()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pol.ResolveAndCheck(context.Background(), "127.0.0.1"); err != nil {
		t.Fatalf("exempted loopback refused: %v", err)
	}
	if _, err := pol.ResolveAndCheck(context.Background(), "169.254.169.254"); err == nil {
		t.Fatal("metadata allowed")
	}
	pol, _ = NewPanelEgressPolicy("panel", nil, []string{"127.0.0.1/32"})
	if _, err := pol.ResolveAndCheck(context.Background(), "127.0.0.1"); err == nil {
		t.Fatal("loopback allowed after the exemption was restored")
	}
}
