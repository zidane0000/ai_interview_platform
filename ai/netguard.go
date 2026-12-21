// Network guard for user-supplied AI endpoints (SSRF protection)
package ai

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// ErrBlockedAddress is returned when a guarded connection targets a non-public address
var ErrBlockedAddress = errors.New("connection to a non-public address is blocked")

// blockedPrefixes are non-public ranges that net.IP has no helper for. The IPv6 entries
// are translation and tunnel prefixes that can embed an internal IPv4 address.
var blockedPrefixes = mustParsePrefixes(
	"0.0.0.0/8",      // "this network"
	"100.64.0.0/10",  // carrier-grade NAT
	"192.0.0.0/24",   // IETF protocol assignments
	"198.18.0.0/15",  // benchmarking
	"240.0.0.0/4",    // reserved, includes broadcast
	"::/96",          // IPv4-compatible IPv6 (deprecated)
	"64:ff9b::/96",   // NAT64
	"64:ff9b:1::/48", // local-use NAT64
	"100::/64",       // discard
	"2001::/32",      // Teredo
	"2001:db8::/32",  // documentation
	"2002::/16",      // 6to4
)

func mustParsePrefixes(cidrs ...string) []netip.Prefix {
	prefixes := make([]netip.Prefix, len(cidrs))
	for i, cidr := range cidrs {
		prefixes[i] = netip.MustParsePrefix(cidr)
	}
	return prefixes
}

// guardedTransport is shared by all guarded clients; the guard itself is stateless
var guardedTransport = newGuardedTransport()

// IsPublicIP reports whether ip is a globally routable unicast address.
// It rejects loopback, private (RFC 1918 / IPv6 ULA), link-local (which includes
// cloud metadata at 169.254.169.254), multicast, unspecified and CGNAT addresses.
func IsPublicIP(ip net.IP) bool {
	if ip == nil ||
		ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap() // check IPv4-mapped IPv6 as plain IPv4
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// guardDialControl runs after DNS resolution, right before each TCP connection.
// Checking the resolved address here (not the hostname) also blocks DNS rebinding
// and redirects to internal hosts.
func guardDialControl(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("invalid address %q: %w", address, err)
	}
	if !IsPublicIP(net.ParseIP(host)) {
		return fmt.Errorf("%w: %s", ErrBlockedAddress, host)
	}
	return nil
}

// newGuardedTransport returns an HTTP transport that only connects to public IP addresses.
// It ignores proxy environment variables, because a proxy would hide the real destination
// from the check.
func newGuardedTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   guardDialControl,
	}
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}
