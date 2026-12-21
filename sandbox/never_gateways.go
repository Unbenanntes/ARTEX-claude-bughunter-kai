package sandbox

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// readHostFile reads the files panelGateways parses. Tests replace it.
var readHostFile = os.ReadFile

// dockerDefaultGateway is the gateway of Docker's default bridge (docker0): an
// address of the Docker host, reachable from a container through its own
// gateway whether or not the container is attached to that bridge.
var dockerDefaultGateway = netip.MustParseAddr("172.17.0.1")

// dockerHostNames are the names Docker (and Podman) put in a container's
// /etc/hosts for the host: --add-host=host.docker.internal:host-gateway and
// Docker Desktop's built-in entries.
var dockerHostNames = []string{"host.docker.internal", "gateway.docker.internal", "host.containers.internal"}

// panelGateways returns addresses that reach the panel's host or its router
// rather than a target: Docker's default bridge gateway, every gateway in the
// panel's routing tables (/proc/net/route, /proc/net/ipv6_route), and the
// addresses dockerHostNames map to in /etc/hosts. The files are read on every
// call, on Linux only; elsewhere only the Docker default gateway is returned.
// Gateways of Docker networks the panel is not attached to, other than docker0,
// do not appear in the panel's routing table and are not found.
func panelGateways() []netip.Addr {
	out := []netip.Addr{dockerDefaultGateway}
	if runtime.GOOS != "linux" {
		return out
	}
	if b, err := readHostFile("/proc/net/route"); err == nil {
		out = append(out, parseRouteGateways(b)...)
	}
	if b, err := readHostFile("/proc/net/ipv6_route"); err == nil {
		out = append(out, parseIPv6RouteGateways(b)...)
	}
	if b, err := readHostFile("/etc/hosts"); err == nil {
		out = append(out, parseHostsAddrs(b, dockerHostNames)...)
	}
	return out
}

// parseRouteGateways returns the non-zero gateways of /proc/net/route. The
// kernel prints each address as a 32-bit number in host byte order.
func parseRouteGateways(b []byte) []netip.Addr {
	var out []netip.Addr
	sc := bufio.NewScanner(bytes.NewReader(b))
	for first := true; sc.Scan(); first = false {
		f := strings.Fields(sc.Text())
		if first || len(f) < 3 {
			continue // header: Iface Destination Gateway ...
		}
		v, err := strconv.ParseUint(f[2], 16, 32)
		if err != nil || v == 0 {
			continue
		}
		var a [4]byte
		binary.NativeEndian.PutUint32(a[:], uint32(v))
		out = append(out, netip.AddrFrom4(a))
	}
	return out
}

// parseIPv6RouteGateways returns the non-zero next hops of /proc/net/ipv6_route:
// destination, prefix length, source, prefix length, next hop, metric, ...
func parseIPv6RouteGateways(b []byte) []netip.Addr {
	var out []netip.Addr
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || len(f[4]) != 32 {
			continue
		}
		raw, err := hex.DecodeString(f[4])
		if err != nil {
			continue
		}
		a := netip.AddrFrom16([16]byte(raw)).Unmap()
		if !a.IsUnspecified() {
			out = append(out, a)
		}
	}
	return out
}

// parseHostsAddrs returns the addresses an /etc/hosts file maps any of names to.
func parseHostsAddrs(b []byte, names []string) []netip.Addr {
	var out []netip.Addr
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		a, err := netip.ParseAddr(f[0])
		if err != nil {
			continue
		}
		for _, n := range f[1:] {
			n = strings.TrimSuffix(n, ".")
			if slices.ContainsFunc(names, func(v string) bool { return strings.EqualFold(v, n) }) {
				out = append(out, a.Unmap().WithZone(""))
				break
			}
		}
	}
	return out
}
