package server

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/sandbox"
)

// The shortest prefixes an operator can approve as scope. A wider range is
// almost always a typo or a paste of a default route (0.0.0.0/0, ::/0), and it
// would let every tool of the task reach a large part of the Internet; such a
// target is split into several narrower entries instead. An IPv4 /8 (a whole
// RFC 1918 10.0.0.0/8 lab) and an IPv6 /16 are still accepted.
const (
	minScopePrefixBitsV4 = 8
	minScopePrefixBitsV6 = 16
)

// checkScopePrefix refuses an IP or CIDR an operator asks to approve as scope
// when it overlaps the hard never-list (sandbox.IsNeverAllowedPrefix: loopback,
// unspecified, link-local, cloud metadata, management overlays and their
// IPv4-mapped or NAT64 forms) or, in Kubernetes, the cluster's own ranges
// (sandbox.SetPanelClusterCIDRs), which the egress proxies refuse whatever the
// scope, or when it is wider than minScopePrefixBitsV4/V6.
func checkScopePrefix(pfx netip.Prefix) error {
	if a := pfx.Addr(); a.Is4In6() && pfx.Bits() >= 96 {
		pfx = netip.PrefixFrom(a.Unmap(), pfx.Bits()-96)
	}
	pfx = pfx.Masked()
	if sandbox.IsNeverAllowedPrefix(pfx) {
		return fmt.Errorf("scope %s overlaps a range no task scope may open (loopback, unspecified, link-local, cloud metadata, management networks or their IPv4-mapped/NAT64 forms)", pfx)
	}
	if sandbox.OverlapsPanelClusterCIDRs(pfx) {
		return fmt.Errorf("scope %s overlaps the Kubernetes cluster's own ranges (pod, service or node CIDRs or the API server, %s), which no task scope may open", pfx, sandbox.EnvKubeClusterCIDRs)
	}
	minBits := minScopePrefixBitsV6
	if pfx.Addr().Is4() {
		minBits = minScopePrefixBitsV4
	}
	if pfx.Bits() < minBits {
		return fmt.Errorf("scope %s is too broad: the shortest accepted prefix is /%d for IPv4 and /%d for IPv6; add narrower ranges instead", pfx, minScopePrefixBitsV4, minScopePrefixBitsV6)
	}
	return nil
}

// checkTaskScopeInput applies checkScopePrefix to an ip or cidr task scope
// entry, parsed as the store will parse it. Other kinds and invalid values are
// left to the store.
func checkTaskScopeInput(kind, value string) error {
	if pfx, ok := db.ScopePrefix(kind, value); ok {
		return checkScopePrefix(pfx)
	}
	return nil
}

// checkCompanyScopeInputs applies checkScopePrefix to every ip or cidr rule of
// an operator company scope write, parsed as the store will parse it, and
// reports all refused rules at once. Invalid rules are left to the store.
func checkCompanyScopeInputs(inputs []db.ScopeInput) error {
	var refused []string
	for _, in := range inputs {
		rule, err := db.ParseScopeInput(in)
		if err != nil || (rule.Kind != "ip" && rule.Kind != "cidr") {
			continue
		}
		pfx, err := netip.ParsePrefix(rule.Net)
		if err != nil {
			continue
		}
		if err := checkScopePrefix(pfx); err != nil {
			refused = append(refused, err.Error())
		}
	}
	if len(refused) > 0 {
		return fmt.Errorf("%s", strings.Join(refused, "; "))
	}
	return nil
}
