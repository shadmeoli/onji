package relay

import (
	"io"
	"net"
	"testing"
	"time"
)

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

func tcpPair(t *testing.T) (client, server *net.TCPConn) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	s, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); s.Close() })
	return c.(*net.TCPConn), s.(*net.TCPConn)
}

func TestPipeCopiesBothWaysAndHalfCloses(t *testing.T) {
	user, localEnd := tcpPair(t)
	remoteEnd, service := tcpPair(t)
	for _, c := range []*net.TCPConn{user, service} {
		c.SetDeadline(time.Now().Add(5 * time.Second))
	}
	done := make(chan struct{})
	go func() { pipe(localEnd, remoteEnd); close(done) }()

	user.Write([]byte("ping"))
	user.CloseWrite()
	if got, err := io.ReadAll(service); err != nil || string(got) != "ping" {
		t.Fatalf("service read %q, %v; want \"ping\", EOF", got, err)
	}

	service.Write([]byte("pong"))
	service.Close()
	if got, err := io.ReadAll(user); err != nil || string(got) != "pong" {
		t.Fatalf("user read %q, %v; want \"pong\", EOF", got, err)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("pipe did not return after both sides finished")
	}
}
