package callback

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// errPrivateAddress refuses a receiver on the gateway's own network.
var errPrivateAddress = errors.New("callback: the receiver's address is on a private or reserved network")

// privateRanges are the networks a callback may not reach when
// Options.BlockPrivate is set, beyond what netip already names (loopback,
// private, link-local, multicast, unspecified): shared carrier-grade NAT,
// "this network", benchmarking, documentation and the IPv4 reserved block,
// and their IPv6 counterparts.
var privateRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
}

// publicAddress reports whether a callback may be posted to ip.
func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() {
		return false
	}
	for _, p := range privateRanges {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// publicOnlyClient posts only to public addresses.
//
// The check runs on the address actually dialled, after DNS, and on every
// redirect, so neither a name that resolves to 10.0.0.1 nor a public receiver
// answering 307 to http://169.254.169.254/ gets through. It is what a gateway
// shared by several accounts needs: a callback URL is anyone's to choose, and
// without it a customer could have the gateway post to services on its own
// network. No proxy is used, since the check must see the receiver itself.
func publicOnlyClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("%w: %s", errPrivateAddress, address)
			}
			if !publicAddress(ap.Addr()) {
				return fmt.Errorf("%w: %s", errPrivateAddress, ap.Addr())
			}
			return nil
		},
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}

// blocked reports whether a delivery failed on the private-address guard:
// asking again reaches the same address, so it is a permanent failure.
func blocked(err error) bool {
	return errors.Is(err, errPrivateAddress)
}
