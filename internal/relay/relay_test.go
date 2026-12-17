package relay

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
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

type dialFunc func(ctx context.Context, addr string) (net.Conn, error)

func (d dialFunc) Dial(ctx context.Context, addr string) (net.Conn, error) { return d(ctx, addr) }

func netDialer() Dialer {
	return dialFunc(func(ctx context.Context, addr string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	})
}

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

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func newForwarder(t *testing.T, d Dialer) *Forwarder {
	t.Helper()
	f := New(d)
	t.Cleanup(func() { f.Close() })
	return f
}

func dialLocal(t *testing.T, addr string) *net.TCPConn {
	t.Helper()
	c, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(5 * time.Second))
	return c.(*net.TCPConn)
}

func TestForwardRelaysThroughDialer(t *testing.T) {
	f := newForwarder(t, netDialer())
	local := freeAddr(t)
	if err := f.Forward(t.Context(), local+":"+echoServer(t)); err != nil {
		t.Fatal(err)
	}

	c := dialLocal(t, local)
	c.Write([]byte("hello"))
	c.CloseWrite()
	if got, err := io.ReadAll(c); err != nil || string(got) != "hello" {
		t.Fatalf("read %q, %v; want \"hello\", EOF", got, err)
	}
}

func TestForwardReportsBusyPort(t *testing.T) {
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()

	f := newForwarder(t, netDialer())
	if err := f.Forward(t.Context(), busy.Addr().String()+":127.0.0.1:1"); err == nil {
		t.Fatal("Forward on a busy port returned nil, want an error")
	}
}

func TestForwardSurvivesDialFailure(t *testing.T) {
	f := newForwarder(t, dialFunc(func(context.Context, string) (net.Conn, error) {
		return nil, errors.New("connection refused")
	}))
	local := freeAddr(t)
	if err := f.Forward(t.Context(), local+":127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		c := dialLocal(t, local)
		if _, err := io.ReadAll(c); errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal("connection stayed open after the dial failed")
		}
	}
}

func TestCloseCutsOpenConnections(t *testing.T) {
	f := New(netDialer())
	local := freeAddr(t)
	if err := f.Forward(t.Context(), local+":"+echoServer(t)); err != nil {
		t.Fatal(err)
	}
	c := dialLocal(t, local)
	c.Write([]byte("hi"))
	if _, err := io.ReadFull(c, make([]byte, 2)); err != nil {
		t.Fatal(err)
	}

	closed := make(chan error)
	go func() { closed <- f.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return")
	}
	if _, err := io.ReadAll(c); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("connection stayed open after Close")
	}
	if err := f.Forward(t.Context(), freeAddr(t)+":127.0.0.1:1"); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Forward after Close = %v, want net.ErrClosed", err)
	}
}

func TestCancelForwardClosesListenerAndConnections(t *testing.T) {
	f := newForwarder(t, netDialer())
	local := freeAddr(t)
	spec := local + ":" + echoServer(t)
	if err := f.Forward(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	c := dialLocal(t, local)
	c.Write([]byte("hi"))
	if _, err := io.ReadFull(c, make([]byte, 2)); err != nil {
		t.Fatal(err)
	}

	if err := f.CancelForward(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(c); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("open connection stayed open after CancelForward")
	}
	if c, err := net.Dial("tcp4", local); err == nil {
		c.Close()
		t.Fatal("new connection accepted after CancelForward")
	}

	if err := f.Forward(t.Context(), spec); err != nil {
		t.Fatalf("Forward again after CancelForward: %v", err)
	}
	if err := f.CancelForward(t.Context(), "127.0.0.1:1:127.0.0.1:1"); err != nil {
		t.Fatalf("CancelForward of an unknown spec = %v, want nil", err)
	}
}

func TestCancelForwardStopsPendingDial(t *testing.T) {
	dialing := make(chan struct{})
	stopped := make(chan error, 1)
	f := newForwarder(t, dialFunc(func(ctx context.Context, _ string) (net.Conn, error) {
		close(dialing)
		<-ctx.Done()
		stopped <- ctx.Err()
		return nil, ctx.Err()
	}))
	local := freeAddr(t)
	spec := local + ":127.0.0.1:1"
	if err := f.Forward(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	dialLocal(t, local)
	<-dialing

	if err := f.CancelForward(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("dial stopped with %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("pending dial was not cancelled by CancelForward")
	}
}

func TestParseSpecErrorMessage(t *testing.T) {
	_, _, err := parseSpec("127.0.0.1:3000")
	if err == nil || strings.Contains(err.Error(), "%!") {
		t.Fatalf("parseSpec error = %v, want a clean message", err)
	}
}

func TestStatsCountsForwardsAndConnections(t *testing.T) {
	f := newForwarder(t, netDialer())
	echo := echoServer(t)
	first, second := freeAddr(t), freeAddr(t)
	for _, local := range []string{first, second} {
		if err := f.Forward(t.Context(), local+":"+echo); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := f.Stats(), (Stats{Forwards: 2}); got != want {
		t.Fatalf("Stats() = %+v, want %+v", got, want)
	}

	for _, local := range []string{first, first, second} {
		c := dialLocal(t, local)
		c.Write([]byte("hi"))
		if _, err := io.ReadFull(c, make([]byte, 2)); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := f.Stats(), (Stats{Forwards: 2, Connections: 3}); got != want {
		t.Fatalf("Stats() = %+v, want %+v", got, want)
	}

	if err := f.CancelForward(t.Context(), first+":"+echo); err != nil {
		t.Fatal(err)
	}
	if got, want := f.Stats(), (Stats{Forwards: 1, Connections: 1}); got != want {
		t.Fatalf("Stats() after CancelForward = %+v, want %+v", got, want)
	}
}
