package pkg

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"
)

var privateCIDRs []*net.IPNet

func init() {
	cidrs := []string{
		"127.0.0.0/8",    // IPv4 loopback
		"10.0.0.0/8",     // RFC1918
		"172.16.0.0/12",  // RFC1918
		"192.168.0.0/16", // RFC1918
		"169.254.0.0/16", // IPv4 link-local & cloud metadata
		"100.64.0.0/10",  // Carrier-grade NAT
		"0.0.0.0/8",      // Unspecified
		"::1/128",        // IPv6 loopback
		"fc00::/7",       // IPv6 unique local
		"fe80::/10",      // IPv6 link-local
	}
	for _, c := range cidrs {
		_, ipNet, err := net.ParseCIDR(c)
		if err == nil {
			privateCIDRs = append(privateCIDRs, ipNet)
		}
	}
}

// IsPrivateOrReservedIP returns true if ip is loopback, private RFC1918, link-local,
// cloud metadata, multicast, or unspecified.
func IsPrivateOrReservedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, n := range privateCIDRs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// NewSafeHTTPClient builds an http.Client that blocks SSRF connections to private/loopback/metadata IPs
// unless allowPrivate is explicitly enabled by the NAS administrator.
func NewSafeHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	if !allowPrivate {
		dialer.Control = func(network, address string, c syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				host = address
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return fmt.Errorf("ssrf guard: invalid dial ip %q", host)
			}
			if IsPrivateOrReservedIP(ip) {
				return fmt.Errorf("ssrf guard: blocked private/reserved ip %s", ip.String())
			}
			return nil
		}
	}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if !allowPrivate {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				if ip := net.ParseIP(host); ip != nil {
					if IsPrivateOrReservedIP(ip) {
						return nil, fmt.Errorf("ssrf guard: blocked private/reserved ip %s", ip.String())
					}
				} else {
					ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
					if err != nil {
						return nil, err
					}
					for _, ipAddr := range ips {
						if IsPrivateOrReservedIP(ipAddr.IP) {
							return nil, fmt.Errorf("ssrf guard: host %s resolved to blocked ip %s", host, ipAddr.IP.String())
						}
					}
					if len(ips) > 0 {
						addr = net.JoinHostPort(ips[0].IP.String(), port)
					}
				}
			}
			return dialer.DialContext(ctx, network, addr)
		},
		MaxIdleConns:        16,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("unsupported redirect scheme: %s", req.URL.Scheme)
			}
			return nil
		},
	}
}
