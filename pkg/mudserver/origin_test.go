package mudserver

import "testing"

func TestOriginAllowed(t *testing.T) {
	allowed := []string{"https://talesmud.io", "http://localhost:8010"}
	if !OriginAllowed("", allowed) {
		t.Fatal("empty origin should be allowed for non-browser clients")
	}
	if !OriginAllowed("https://talesmud.io", allowed) {
		t.Fatal("listed origin should be allowed")
	}
	if OriginAllowed("https://evil.example", allowed) {
		t.Fatal("unknown origin should be rejected")
	}
}

func TestOriginAllowedForHost(t *testing.T) {
	// Release-mode CORS intentionally drops localhost from the allowlist; the
	// self-hosted browser at http://localhost:8010/play must still upgrade
	// because it is the same host that served the page.
	allowed := []string{"https://talesmud.io"}

	tests := []struct {
		name   string
		origin string
		host   string
		want   bool
	}{
		{
			name:   "same origin not in allowlist",
			origin: "http://localhost:8010",
			host:   "localhost:8010",
			want:   true,
		},
		{
			name:   "unknown cross origin",
			origin: "https://evil.example",
			host:   "localhost:8010",
			want:   false,
		},
		{
			name:   "empty origin",
			origin: "",
			host:   "localhost:8010",
			want:   true,
		},
		{
			name:   "same host different scheme",
			origin: "https://example.com",
			host:   "example.com",
			want:   true,
		},
		{
			name:   "same origin case insensitive",
			origin: "http://LOCALHOST:8010",
			host:   "localhost:8010",
			want:   true,
		},
		{
			name:   "listed cross origin",
			origin: "https://talesmud.io",
			host:   "localhost:8010",
			want:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := OriginAllowedForHost(tt.origin, tt.host, allowed); got != tt.want {
				t.Fatalf("OriginAllowedForHost(%q, %q, %v) = %v, want %v", tt.origin, tt.host, allowed, got, tt.want)
			}
		})
	}
}
