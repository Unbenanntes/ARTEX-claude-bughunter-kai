package sandbox

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Autumn-27/artex/internal/managementnet"
)

// neverCIDRs are never reachable through a task's proxy, whatever its scope, in
// both backends. It includes the unspecified addresses (0.0.0.0/8, ::), which
// reach the proxy's own host, and IPv4-mapped IPv6. Each backend adds its own
// networks and the NAT64 forms of the denied IPv4 ranges (withNAT64Never).
var neverCIDRs = func() []string {
	cidrs := []string{"0.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16",
		"::/128", "::1/128", "::ffff:0:0/96", "fe80::/10"}
	// Every cloud metadata destination, from the one list the other guards read:
	// the list was missed here one address at a time, so it is enumerated.
	for _, addr := range managementnet.MetadataEndpoints() {
		bits := 128
		if addr.Is4() {
			bits = 32
			// A 6to4 address (2002::/16) carries an IPv4 address in its next 32
			// bits, so 2002:a9fe:a9fe:: reaches 169.254.169.254 without ever
			// naming it. NAT64 forms come per denied IPv4 range from
			// withNAT64Never; the 6to4 forms of the metadata addresses are added
			// here, since those are never reachable whatever a scope says.
			cidrs = append(cidrs, sixToFour(addr).String())
		}
		cidrs = append(cidrs, netip.PrefixFrom(addr, bits).String())
	}
	for _, p := range managementnet.Prefixes() {
		cidrs = append(cidrs, p.String())
	}
	return cidrs
}()

// sixToFour returns the 2002::/16 prefix that carries v4: a 6to4 relay
// connects 2002:<v4>::/48 to the IPv4 address v4.
func sixToFour(v4 netip.Addr) netip.Prefix {
	b := v4.As4()
	var addr [16]byte
	addr[0], addr[1] = 0x20, 0x02
	copy(addr[2:6], b[:])
	return netip.PrefixFrom(netip.AddrFrom16(addr), 48)
}

// nat64WKP is the NAT64 well-known prefix (RFC 6052): a NAT64 gateway connects
// 64:ff9b::a.b.c.d to the IPv4 address a.b.c.d.
var nat64WKP = netip.MustParsePrefix("64:ff9b::/96")

// nat64Prefix returns the NAT64 form of the IPv4 prefix p: its address in the
// low 32 bits of 64:ff9b::/96, and a prefix length 96 bits longer.
func nat64Prefix(p netip.Prefix) netip.Prefix {
	b := nat64WKP.Addr().As16()
	v4 := p.Masked().Addr().As4()
	copy(b[12:], v4[:])
	return netip.PrefixFrom(netip.AddrFrom16(b), 96+p.Bits())
}

// withNAT64Never returns denied, the IPv4 ranges the proxy cannot reach without
// a scope: DefaultProxyDeniedCIDRs, then each IPv4 prefix of never and
// extraDenied they do not already cover. It also returns never with the NAT64
// form of each denied range appended: an IPv6 scope covering 64:ff9b::/96 would
// reach the range through NAT64, so no scope opens that form. RFC 6052 does not
// allow the prefix for non-global IPv4 (private, loopback, link-local).
func withNAT64Never(never, extraDenied []netip.Prefix) (_, denied []netip.Prefix) {
	denied = mustParsePrefixes(DefaultProxyDeniedCIDRs)
	for _, p := range append(slices.Clone(never), extraDenied...) {
		if p.Addr().Is4() && !slices.ContainsFunc(denied, func(d netip.Prefix) bool { return d.Bits() <= p.Bits() && d.Contains(p.Addr()) }) {
			denied = append(denied, p)
		}
	}
	for _, p := range denied {
		never = append(never, nat64Prefix(p))
	}
	return never, denied
}

// panelTransitionNever are IPv6 forms that embed an IPv4 address chosen by
// whoever runs the gateway or relay: the local-use NAT64 prefix (RFC 8215), 6to4
// (RFC 3056) and Teredo (RFC 4380). The panel cannot tell which IPv4 host they
// reach, so no scope opens them for a panel-side tool.
var panelTransitionNever = []string{"64:ff9b:1::/48", "2002::/16", "2001::/32"}

// localNetwork is one address of a panel interface and the network it is on.
type localNetwork struct {
	prefix       netip.Prefix // the address and the mask of its network
	pointToPoint bool         // a tun/WireGuard style link, no broadcast subnet
}

// localNetworks lists the panel's interface addresses. Tests replace it.
var localNetworks = func() []localNetwork {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []localNetwork
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			addr, ok := netip.AddrFromSlice(ipn.IP)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			ones, bits := ipn.Mask.Size()
			if bits == 128 && addr.Is4() {
				ones -= 96
			}
			if bits == 0 || ones < 0 || ones > addr.BitLen() {
				ones = addr.BitLen()
			}
			out = append(out, localNetwork{prefix: netip.PrefixFrom(addr, ones), pointToPoint: iface.Flags&net.FlagPointToPoint != 0})
		}
	}
	return out
}

// PanelNeverPrefixes is the never-list of an egress policy enforced in the
// panel process (WebFetch, HTTP custom tools, wire tools, target fingerprint,
// shared-browser navigation): neverCIDRs, panelTransitionNever, the panel's own
// interface networks, its gateways and the Docker host's addresses
// (panelGateways, each as a single address), and the NAT64 forms of the denied
// IPv4 ranges. The
// runner's proxies get the same hard deny from ARTEX_NEVER_CIDRS; panel tools
// dial from the panel's own network namespace, so its subnets (in Docker, the
// bridge networks it is attached to and their gateways, addresses of the host)
// take the place of the runner's Docker networks. A private interface network
// is denied whole; a public or point-to-point (VPN) one only by the panel's own
// address on it, so a scope can still open its neighbours. Interfaces, routes
// and /etc/hosts are read on every call: a network attached later is found the
// next time.
func PanelNeverPrefixes() []netip.Prefix {
	never := mustParsePrefixes(neverCIDRs)
	add := func(p netip.Prefix) {
		if !slices.ContainsFunc(never, func(q netip.Prefix) bool { return q.Bits() <= p.Bits() && q.Contains(p.Addr()) }) {
			never = append(never, p)
		}
	}
	for _, p := range mustParsePrefixes(panelTransitionNever) {
		add(p)
	}
	for _, n := range localNetworks() {
		addr := n.prefix.Addr().WithZone("")
		if n.pointToPoint || !isDefaultDeniedAddr(addr) {
			add(netip.PrefixFrom(addr, addr.BitLen()))
		} else {
			add(netip.PrefixFrom(addr, n.prefix.Bits()).Masked())
		}
	}
	for _, a := range panelGateways() {
		add(netip.PrefixFrom(a, a.BitLen()))
	}
	for _, p := range PanelClusterPrefixes() {
		add(p)
	}
	never, _ = withNAT64Never(never, nil)
	if exempt := panelNeverExempt.Load(); exempt != nil {
		never = slices.DeleteFunc(never, func(p netip.Prefix) bool {
			return slices.ContainsFunc(*exempt, p.Overlaps)
		})
	}
	return never
}

// panelClusterNever holds the cluster ranges SetPanelClusterCIDRs configured.
var panelClusterNever atomic.Pointer[[]netip.Prefix]

// SetPanelClusterCIDRs sets the Kubernetes cluster ranges (pod, service and
// node CIDRs and the API server addresses, ARTEX_KUBE_CLUSTER_CIDRS) that the
// panel adds to PanelNeverPrefixes and that no operator scope may overlap
// (PanelClusterPrefixes). The runner's proxies already deny them; a panel-side
// tool dials from the panel pod, inside the cluster, so it needs the same list.
// Each entry is a CIDR or a single address; it returns the previous set's
// restore function. An invalid entry fails and changes nothing.
func SetPanelClusterCIDRs(cidrs []string) (restore func(), err error) {
	var ps []netip.Prefix
	for _, c := range cidrs {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if a, aerr := netip.ParseAddr(c); aerr == nil {
			a = a.Unmap()
			ps = append(ps, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		p, perr := configPrefix(c)
		if perr != nil {
			return func() {}, fmt.Errorf("%s: %q: %v", EnvKubeClusterCIDRs, c, perr)
		}
		ps = append(ps, p)
	}
	var next *[]netip.Prefix
	if len(ps) > 0 {
		next = &ps
	}
	prev := panelClusterNever.Swap(next)
	return func() { panelClusterNever.Store(prev) }, nil
}

// PanelClusterPrefixes returns the cluster ranges SetPanelClusterCIDRs set (nil
// outside Kubernetes).
func PanelClusterPrefixes() []netip.Prefix {
	if p := panelClusterNever.Load(); p != nil {
		return slices.Clone(*p)
	}
	return nil
}

// OverlapsPanelClusterCIDRs reports whether pfx overlaps a configured cluster
// range (an IPv4-mapped prefix is read as the IPv4 range it maps).
func OverlapsPanelClusterCIDRs(pfx netip.Prefix) bool {
	pfx = unmapDenyPrefix(pfx).Masked()
	return slices.ContainsFunc(PanelClusterPrefixes(), pfx.Overlaps)
}

// panelNeverExempt holds the prefixes SetPanelNeverExemptForTest opens.
var panelNeverExempt atomic.Pointer[[]netip.Prefix]

// SetPanelNeverExemptForTest drops from PanelNeverPrefixes every entry that
// overlaps one of exempt, so tests of other packages can still scope a loopback
// httptest server for a panel-side tool. Such an address is then refused or
// allowed by the scope as before. It returns a function that restores the
// previous set. Test code only: production code must never call it.
func SetPanelNeverExemptForTest(exempt ...netip.Prefix) (restore func()) {
	var next *[]netip.Prefix
	if len(exempt) > 0 {
		next = &exempt
	}
	prev := panelNeverExempt.Swap(next)
	return func() { panelNeverExempt.Store(prev) }
}

// NewPanelEgressPolicy is NewEgressPolicy for a policy enforced in the panel
// process: its Never is PanelNeverPrefixes, which no scope CIDR opens. A Reload
// result keeps it (EgressPolicy.current appends the caller's Never).
func NewPanelEgressPolicy(taskID string, domains, cidrs []string) (*EgressPolicy, error) {
	p, err := NewEgressPolicy(taskID, domains, cidrs, nil)
	if err != nil {
		return nil, err
	}
	p.Never = PanelNeverPrefixes()
	return p, nil
}

// joinPrefixes is the ARTEX_NEVER_CIDRS form of ps.
func joinPrefixes(ps []netip.Prefix) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return strings.Join(out, ",")
}
