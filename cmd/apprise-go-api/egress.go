package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/unraid/apprise-go/internal/notify"
)

// The egress filter: a notification URL is chosen by whoever configures a
// receiver, so without it json://consul.service:8500/… or the cloud metadata
// address would be a request this server makes on their behalf (SSRF).
//
// The check runs in the dialer's Control hook, on the address actually being
// connected to, after DNS resolution. A hostname that resolves to a private
// address is refused, rebinding between a check and the dial is not possible,
// and a redirect to a private address is refused at its own dial.
//
// It covers every plugin that sends through net/http (classHTTP); apprise-go
// uses http.DefaultClient's transport whenever one is set. Plugins with their
// own sockets do not pass through it, which is why they are classSocket and
// never enabled by default.

// blocked are ranges no notification should reach, beyond what netip's
// predicates already cover (loopback, private, link-local, multicast,
// unspecified).
var blocked = mustPrefixes(
	"0.0.0.0/8",       // "this network"
	"100.64.0.0/10",   // carrier-grade NAT, often an internal overlay
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"240.0.0.0/4",     // reserved, and 255.255.255.255
	"64:ff9b:1::/48",  // local-use NAT64
	"2001:db8::/32",   // documentation
)

// nat64 embeds an IPv4 address in its last 32 bits; the embedded address is
// what is really reached, so it is checked in its place.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

func mustPrefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// parsePrefixes reads APPRISE_ALLOW_CIDRS: ranges exempt from the filter, for
// a self-hosted ntfy or gotify on the internal network. A bare address is a
// single host.
func parsePrefixes(spec string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, raw := range strings.Split(spec, ",") {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			a, err := netip.ParseAddr(s)
			if err != nil {
				return nil, fmt.Errorf("APPRISE_ALLOW_CIDRS: %q: %w", s, err)
			}
			out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("APPRISE_ALLOW_CIDRS: %q: %w", s, err)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// checkAddr refuses a dial to anything but a public unicast address, unless
// it falls in allow.
func checkAddr(address string, allow []netip.Prefix) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("egress: %w", err)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("egress: %q is not an address", host)
	}
	addr = addr.Unmap().WithZone("")
	for _, p := range allow {
		if p.Contains(addr) {
			return nil
		}
	}
	check := addr
	if nat64.Contains(addr) {
		b := addr.As16()
		check = netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
	}
	if !check.IsGlobalUnicast() || check.IsPrivate() || check.IsLoopback() ||
		check.IsLinkLocalUnicast() || check.IsMulticast() || check.IsUnspecified() {
		return fmt.Errorf("egress: %s is not a public address", addr)
	}
	for _, p := range blocked {
		if p.Contains(check) {
			return fmt.Errorf("egress: %s is in reserved range %s", addr, p)
		}
	}
	return nil
}

// egressTransport is the filtered transport. No proxy is honored: a proxy
// from the environment would make every dial go to the proxy's address and
// the filter would see only that.
func egressTransport(allow []netip.Prefix) *http.Transport {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			return checkAddr(address, allow)
		},
	}
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		ExpectContinueTimeout: time.Second,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
	}
}

// installEgress routes all of net/http through the filter: the default
// client, which apprise-go's plugins use, and the default transport, for any
// client built without one. The mailto plugin's SMTP dials get the same check.
func installEgress(allow []netip.Prefix) {
	t := egressTransport(allow)
	http.DefaultTransport = t
	http.DefaultClient.Transport = t
	notify.DialControl = func(_, address string, _ syscall.RawConn) error {
		return checkAddr(address, allow)
	}
}
