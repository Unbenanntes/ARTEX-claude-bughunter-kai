package sandbox

import (
	"context"
	"encoding/binary"
	"fmt"
	"io/fs"
	"net/netip"
	"runtime"
	"slices"
	"testing"
)

// stubHostFiles makes panelGateways read files from the map (a missing name
// reads as fs.ErrNotExist) for the rest of the test.
func stubHostFiles(t *testing.T, files map[string]string) {
	t.Helper()
	prev := readHostFile
	readHostFile = func(name string) ([]byte, error) {
		if s, ok := files[name]; ok {
			return []byte(s), nil
		}
		return nil, fs.ErrNotExist
	}
	t.Cleanup(func() { readHostFile = prev })
}

// routeHex is an IPv4 address as /proc/net/route prints it: a 32-bit number in
// host byte order.
func routeHex(ip string) string {
	a := netip.MustParseAddr(ip).As4()
	return fmt.Sprintf("%08X", binary.NativeEndian.Uint32(a[:]))
}

func testHostFiles() map[string]string {
	return map[string]string{
		"/proc/net/route": "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
			"eth0\t00000000\t" + routeHex("172.18.0.1") + "\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" +
			"eth0\t" + routeHex("172.18.0.0") + "\t00000000\t0001\t0\t0\t0\t" + routeHex("255.255.0.0") + "\t0\t0\t0\n" +
			"eth1\t" + routeHex("10.99.0.0") + "\t" + routeHex("192.0.2.254") + "\t0003\t0\t0\t0\t" + routeHex("255.255.0.0") + "\t0\t0\t0\n",
		"/proc/net/ipv6_route": "00000000000000000000000000000000 00 00000000000000000000000000000000 00 20010db8000000000000000000000001 00000400 00000001 00000000 00000003 eth0\n" +
			"fd000001000000000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001 eth0\n" +
			"00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 eth1\n",
		"/etc/hosts": "127.0.0.1\tlocalhost\n" +
			"# 198.51.100.99 host.docker.internal\n" +
			"192.168.65.254\thost.docker.internal\n" +
			"192.168.65.1 gateway.docker.internal. # Docker Desktop\n" +
			"198.51.100.20 Host.Containers.Internal\n" +
			"198.51.100.30 unrelated.example\n",
	}
}

func TestPanelGatewaysParsesRoutesAndHosts(t *testing.T) {
	stubHostFiles(t, testHostFiles())
	got := panelGateways()
	want := []string{"172.17.0.1"}
	if runtime.GOOS == "linux" {
		want = append(want, "172.18.0.1", "192.0.2.254", "2001:db8::1", "fe80::1", "192.168.65.254", "192.168.65.1", "198.51.100.20")
	}
	var gotS []string
	for _, a := range got {
		gotS = append(gotS, a.String())
	}
	if !slices.Equal(gotS, want) {
		t.Fatalf("panelGateways() = %v, want %v", gotS, want)
	}

	stubHostFiles(t, nil)
	if got := panelGateways(); len(got) != 1 || got[0] != dockerDefaultGateway {
		t.Fatalf("panelGateways() without files = %v, want only %s", got, dockerDefaultGateway)
	}
}

// No scope opens a gateway or a Docker host address for a panel-side tool,
// while a neighbour of a gateway on a network the panel is not on still opens.
func TestPanelEgressPolicyRefusesGateways(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("routes and /etc/hosts are read on Linux only")
	}
	stubLocalNetworks(t, localNetwork{prefix: netip.MustParsePrefix("172.18.0.5/16")})
	stubHostFiles(t, testHostFiles())
	ctx := context.Background()
	wide := []string{"0.0.0.0/0", "::/0"}
	pol, err := NewPanelEgressPolicy("panel", nil, wide)
	if err != nil {
		t.Fatal(err)
	}
	never := pol.Never
	for _, ip := range []string{"172.17.0.1", "172.18.0.1", "192.0.2.254", "2001:db8::1", "192.168.65.254", "192.168.65.1", "198.51.100.20"} {
		if _, err := pol.ResolveAndCheck(ctx, ip); err == nil {
			t.Errorf("ResolveAndCheck(%s) allowed under %v (never %v)", ip, wide, never)
		}
	}
	// The NAT64 form of a gateway is refused too.
	if _, err := pol.ResolveAndCheck(ctx, "64:ff9b::c000:2fe"); err == nil {
		t.Error("NAT64 form of 192.0.2.254 allowed")
	}
	for _, ip := range []string{"172.17.0.2", "192.0.2.253", "2001:db8::2", "192.168.65.2", "198.51.100.30", "198.51.100.99"} {
		if _, err := pol.ResolveAndCheck(ctx, ip); err != nil {
			t.Errorf("ResolveAndCheck(%s) under %v: %v", ip, wide, err)
		}
	}
}
