package desktop

import "testing"

func TestNavigationDecision(t *testing.T) {
	origin := "http://127.0.0.1:3999"
	tests := []struct {
		name     string
		url      string
		allow    bool
		external string
	}{
		{name: "same origin path", url: origin + "/console", allow: true},
		{name: "same origin query", url: origin + "/?a=1", allow: true},
		{name: "different port", url: "http://127.0.0.1:4000/", external: "http://127.0.0.1:4000/"},
		{name: "different host", url: "https://example.com/docs", external: "https://example.com/docs"},
		{name: "invalid port is dropped", url: "http://127.0.0.1:3999.evil.com/"},
		{name: "javascript", url: "javascript:alert(1)"},
		{name: "file", url: "file:///etc/passwd"},
		{name: "relative", url: "/console/log"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			allow, external := navigationDecision(tt.url, origin)
			if allow != tt.allow || external != tt.external {
				t.Fatalf("navigationDecision(%q) = (%v, %q), want (%v, %q)", tt.url, allow, external, tt.allow, tt.external)
			}
		})
	}
}

func TestMainWindowOriginOnlyAcceptsLoopbackHTTP(t *testing.T) {
	origin, err := mainWindowOrigin("http://127.0.0.1:3999/")
	if err != nil || origin != "http://127.0.0.1:3999" {
		t.Fatalf("origin = %q, err = %v", origin, err)
	}
	for _, raw := range []string{
		"https://example.com/",
		"http://192.168.1.10:3999/",
		"http://127.0.0.1/",
		"javascript:alert(1)",
		"://bad",
	} {
		if _, err := mainWindowOrigin(raw); err == nil {
			t.Fatalf("%q must be rejected", raw)
		}
	}
}
