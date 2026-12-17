package relay

import "testing"

func TestParseSpec(t *testing.T) {
	for _, tt := range []struct {
		name, spec, local, remote string
		valid                     bool
	}{
		{"ipv4", "127.0.0.1:3000:127.0.0.1:3000", "127.0.0.1:3000", "127.0.0.1:3000", true},
		{"ipv6 remote", "127.0.0.1:41233:[::1]:8080", "127.0.0.1:41233", "[::1]:8080", true},
		{"no remote", "127.0.0.1:3000", "", "", false},
		{"remote without port", "127.0.0.1:3000:[::1]", "", "", false},
		{"bad local port", "127.0.0.1:x:127.0.0.1:3000", "", "", false},
		{"port out of range", "127.0.0.1:70000:127.0.0.1:3000", "", "", false},
		{"empty", "", "", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			local, remote, err := parseSpec(tt.spec)
			if (err == nil) != tt.valid {
				t.Fatalf("parseSpec(%q) error = %v, want valid=%v", tt.spec, err, tt.valid)
			}
			if local != tt.local || remote != tt.remote {
				t.Errorf("parseSpec(%q) = %q, %q; want %q, %q", tt.spec, local, remote, tt.local, tt.remote)
			}
		})
	}
}
