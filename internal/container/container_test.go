package container

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"onji/internal/relay"
)

func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 1024)
				for {
					n, err := c.Read(buf)
					if n > 0 {
						c.Write(buf[:n])
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func testHelper(t *testing.T) *helper {
	t.Helper()
	parent, child, err := socketpair()
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.FileConn(child)
	child.Close()
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- ServeHelper(c.(*net.UnixConn)) }()

	h := newHelper(parent, make(chan struct{}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := h.waitReady(ctx); err != nil {
		t.Fatal(err)
	}
	go h.read()
	t.Cleanup(func() {
		h.Close()
		select {
		case err := <-served:
			if err != nil {
				t.Errorf("ServeHelper = %v, want nil after the client closes", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("ServeHelper did not return after the client closed")
		}
	})
	return h
}

func TestHelperDialPassesConnectedSocket(t *testing.T) {
	h := testHelper(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := h.Dial(ctx, echoServer(t))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	c.Write([]byte("hello"))
	c.(*net.TCPConn).CloseWrite()
	if got, err := io.ReadAll(c); err != nil || string(got) != "hello" {
		t.Fatalf("read %q, %v; want \"hello\", EOF", got, err)
	}
}

func TestHelperDialReportsFailure(t *testing.T) {
	h := testHelper(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := h.Dial(ctx, "127.0.0.1:1"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("Dial to a closed port = %v, want connection refused", err)
	}
	if !h.alive() {
		t.Fatal("helper not alive after a failed dial")
	}
}

func TestHelperConcurrentDials(t *testing.T) {
	h := testHelper(t)
	addr := echoServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	errs := make(chan error, 20)
	for range 20 {
		go func() {
			c, err := h.Dial(ctx, addr)
			if err == nil {
				c.Close()
			}
			errs <- err
		}()
	}
	for range 20 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

func TestHelperFailsPendingDialsWhenClosed(t *testing.T) {
	h := testHelper(t)
	h.Close()
	if _, err := h.Dial(t.Context(), "127.0.0.1:1"); err == nil {
		t.Fatal("Dial after Close returned nil error")
	}
	if h.alive() {
		t.Fatal("helper alive after Close")
	}
}

func TestRelayThroughHelper(t *testing.T) {
	f := relay.New(testHelper(t))
	defer f.Close()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	local := ln.Addr().String()
	ln.Close()
	if err := f.Forward(t.Context(), local+":"+echoServer(t)); err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp4", local)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	c.Write([]byte("ping"))
	c.(*net.TCPConn).CloseWrite()
	if got, err := io.ReadAll(c); err != nil || string(got) != "ping" {
		t.Fatalf("read %q, %v; want \"ping\", EOF", got, err)
	}
}

func TestBridgeTarget(t *testing.T) {
	both := bridgeDialer{v4: "172.17.0.2", v6: "fd00::2"}
	for _, tt := range []struct {
		name string
		b    bridgeDialer
		addr string
		want string
	}{
		{"ipv4 loopback", both, "127.0.0.1:3000", "172.17.0.2:3000"},
		{"ipv6 loopback", both, "[::1]:3000", "[fd00::2]:3000"},
		{"ipv6 loopback without ipv6 network", bridgeDialer{v4: "172.17.0.2"}, "[::1]:3000", "172.17.0.2:3000"},
		{"container address kept", both, "172.17.0.2:8080", "172.17.0.2:8080"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.b.target(tt.addr)
			if err != nil || got != tt.want {
				t.Fatalf("target(%q) = %q, %v; want %q", tt.addr, got, err, tt.want)
			}
		})
	}
}

func TestNewBridgeDialerRejectsHostNetwork(t *testing.T) {
	var info details
	info.NetworkSettings.Networks = map[string]struct {
		IPAddress         string
		GlobalIPv6Address string
	}{"host": {}}
	if _, err := newBridgeDialer("app", info); err == nil {
		t.Fatal("newBridgeDialer accepted a container with no bridge address")
	}
}
