package pkg

import (
	"net"
	"testing"
)

func TestIsPrivateOrReservedIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"10.0.0.5",
		"172.16.1.1",
		"192.168.1.100",
		"169.254.169.254",
		"0.0.0.0",
		"::1",
		"fe80::1",
		"fc00::1",
	}
	for _, s := range blocked {
		if !IsPrivateOrReservedIP(net.ParseIP(s)) {
			t.Fatalf("expected %s to be blocked", s)
		}
	}

	allowed := []string{
		"1.1.1.1",
		"8.8.8.8",
		"114.114.114.114",
		"2606:4700:4700::1111",
	}
	for _, s := range allowed {
		if IsPrivateOrReservedIP(net.ParseIP(s)) {
			t.Fatalf("expected %s to be allowed", s)
		}
	}
}
