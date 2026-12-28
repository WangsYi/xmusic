package rest

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsHomeLANRequest(t *testing.T) {
	t.Setenv("XMUSIC_BLOCKED_MESH_CIDRS", "10.200.0.0/24")
	cases := []struct {
		name       string
		remoteAddr string
		headers    map[string]string
		want       bool
	}{
		{
			name:       "direct home LAN IPv4",
			remoteAddr: "192.168.1.88:54321",
			want:       true,
		},
		{
			name:       "local docker proxy forwarding home LAN client",
			remoteAddr: "172.18.0.2:41234",
			headers:    map[string]string{"X-Forwarded-For": "192.168.1.25"},
			want:       true,
		},
		{
			name:       "loopback direct",
			remoteAddr: "127.0.0.1:45678",
			want:       true,
		},
		{
			name:       "external header injected by reverse proxy",
			remoteAddr: "127.0.0.1:45678",
			headers:    map[string]string{"X-XMusic-External": "1"},
			want:       false,
		},
		{
			name:       "configured overlay mesh peer blocked even without headers",
			remoteAddr: "10.200.0.1:52000",
			want:       false,
		},
		{
			name:       "loopback proxy forwarding public client in XFF",
			remoteAddr: "127.0.0.1:45678",
			headers:    map[string]string{"X-Forwarded-For": "203.0.113.64, 127.0.0.1"},
			want:       false,
		},
		{
			name:       "spoofed LAN IP prepended before real public IP in XFF",
			remoteAddr: "127.0.0.1:45678",
			headers:    map[string]string{"X-Forwarded-For": "192.168.1.5, 198.51.100.10"},
			want:       false,
		},
		{
			name:       "cloudflare tunnel blocked",
			remoteAddr: "127.0.0.1:45678",
			headers:    map[string]string{"CF-Connecting-IP": "1.2.3.4", "CF-Ray": "abc"},
			want:       false,
		},
		{
			name:       "public remote addr blocked",
			remoteAddr: "198.51.100.10:50000",
			want:       false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/cast/devices", nil)
			req.RemoteAddr = tc.remoteAddr
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			got := isHomeLANRequest(req)
			if got != tc.want {
				t.Fatalf("isHomeLANRequest() = %v, want %v", got, tc.want)
			}
		})
	}
}
