package sandbox

import (
	"net/netip"
	"slices"
	"testing"
)

// K1: in Kubernetes the panel's never-list carries the cluster's own ranges
// (ARTEX_KUBE_CLUSTER_CIDRS), with their NAT64 forms, as the runner's does.
func TestPanelNeverPrefixesIncludesClusterCIDRs(t *testing.T) {
	stubLocalNetworks(t, localNetwork{prefix: netip.MustParsePrefix("127.0.0.1/8")})
	restore, err := SetPanelClusterCIDRs([]string{"10.42.0.0/16", " 10.43.0.0/16", "34.118.224.1", "fd00:42::/56", ""})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	never := PanelNeverPrefixes()
	covers := func(s string) bool {
		p := netip.MustParsePrefix(s)
		return slices.ContainsFunc(never, func(q netip.Prefix) bool { return q.Bits() <= p.Bits() && q.Contains(p.Addr()) })
	}
	for _, want := range []string{"10.42.7.0/24", "10.43.0.1/32", "34.118.224.1/32", "fd00:42::1/128", "64:ff9b::a2b:1/128", "64:ff9b::2276:e001/128"} {
		if !covers(want) {
			t.Errorf("PanelNeverPrefixes does not cover %s: %v", want, never)
		}
	}
	if covers("34.118.224.2/32") {
		t.Errorf("a single API server address widened to its neighbours: %v", never)
	}
	for _, s := range []string{"10.43.128.0/17", "::ffff:10.42.1.0/120", "10.0.0.0/8"} {
		if !OverlapsPanelClusterCIDRs(netip.MustParsePrefix(s)) {
			t.Errorf("OverlapsPanelClusterCIDRs(%s) = false", s)
		}
	}
	if OverlapsPanelClusterCIDRs(netip.MustParsePrefix("10.44.0.0/16")) {
		t.Error("OverlapsPanelClusterCIDRs matched a range outside the cluster")
	}

	restore()
	if PanelClusterPrefixes() != nil || OverlapsPanelClusterCIDRs(netip.MustParsePrefix("10.42.0.0/16")) {
		t.Fatal("restore left the cluster ranges in place")
	}
	if _, err := SetPanelClusterCIDRs([]string{"0.0.0.0/0"}); err == nil {
		t.Fatal("a /0 cluster CIDR was accepted")
	}
	if PanelClusterPrefixes() != nil {
		t.Fatal("a refused list changed the configured ranges")
	}
}

func TestPanelConfigFromEnvReadsClusterCIDRs(t *testing.T) {
	t.Setenv(EnvSandboxMode, ModeOff)
	t.Setenv(EnvRunnerToken, "")
	t.Setenv(EnvKubeClusterCIDRs, "10.42.0.0/16, 10.43.0.0/16")
	cfg, err := PanelConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.ClusterCIDRs, []string{"10.42.0.0/16", "10.43.0.0/16"}) {
		t.Fatalf("ClusterCIDRs = %v", cfg.ClusterCIDRs)
	}
}
