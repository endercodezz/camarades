package app

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
	"time"
)

// errPrivateProvider means a provider address resolved into an internal network.
var errPrivateProvider = errors.New("provider address not allowed")

var (
	sharedAddress = netip.MustParsePrefix("100.64.0.0/10")
	benchmarking  = netip.MustParsePrefix("198.18.0.0/15")
	protocolIPv4  = netip.MustParsePrefix("192.0.0.0/24")
	nat64         = netip.MustParsePrefix("64:ff9b::/96")
)

// publicAddress reports whether ip is a globally routable unicast address.
func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if nat64.Contains(ip) {
		// NAT64 embeds the IPv4 destination in the last four bytes.
		b := ip.As16()
		ip = netip.AddrFrom4([4]byte(b[12:]))
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedAddress.Contains(ip) &&
		!benchmarking.Contains(ip) && !protocolIPv4.Contains(ip)
}

// providerDialer refuses connections to internal addresses unless allowed.
// The check runs on the resolved address, so later DNS changes cannot bypass it.
func providerDialer(allowed []netip.Prefix) *net.Dialer {
	return &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		target, err := netip.ParseAddrPort(address)
		if err != nil {
			return errPrivateProvider
		}
		ip := target.Addr().Unmap()
		for _, network := range allowed {
			if network.Contains(ip) {
				return nil
			}
		}
		if !publicAddress(ip) {
			return errPrivateProvider
		}
		return nil
	}}
}
