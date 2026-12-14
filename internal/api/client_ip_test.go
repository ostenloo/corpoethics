package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		cfIP       string
		xff        string
		want       string
	}{
		{
			name:       "docker bridge trusts CF-Connecting-IP",
			remoteAddr: "172.18.0.5:43210",
			cfIP:       "198.51.100.42",
			xff:        "203.0.113.7, 172.18.0.1",
			want:       "198.51.100.42",
		},
		{
			name:       "tailscale peer trusts X-Forwarded-For fallback",
			remoteAddr: "100.71.95.25:51234",
			xff:        "203.0.113.7, 100.71.95.25",
			want:       "203.0.113.7",
		},
		{
			name:       "loopback trusts forwarded header",
			remoteAddr: "127.0.0.1:1234",
			cfIP:       "2001:db8::1",
			want:       "2001:db8::1",
		},
		{
			name:       "public peer ignores spoofed headers",
			remoteAddr: "203.0.113.9:1234",
			cfIP:       "198.51.100.42",
			xff:        "198.51.100.99",
			want:       "203.0.113.9",
		},
		{
			name:       "trusted peer without headers returns peer",
			remoteAddr: "172.18.0.5:43210",
			want:       "172.18.0.5",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/v1/issues", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.cfIP != "" {
				req.Header.Set("CF-Connecting-IP", tc.cfIP)
			}
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if got := clientIP(req); got != tc.want {
				t.Fatalf("clientIP() = %q, want %q", got, tc.want)
			}
		})
	}
}
