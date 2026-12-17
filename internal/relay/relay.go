// Package relay forwards local TCP ports to addresses reached through a
// Dialer, for hosts that have no OpenSSH master to carry the traffic.
// Also I am new to linux epoll is if it breaks something, yikeeees souweeee
package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Dialer interface {
	Dial(ctx context.Context, addr string) (net.Conn, error)
}

const dialTimeout = 10 * time.Second

type Forwarder struct {
	dialer   Dialer
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	closed   bool
	forwards map[string]*forward
	wg       sync.WaitGroup
}

type forward struct {
	ctx    context.Context
	cancel context.CancelFunc
	ln     net.Listener
	conns  map[net.Conn]bool
}

func (fw *forward) close() {
	fw.cancel()
	_ = fw.ln.Close()
	for c := range fw.conns {
		_ = c.Close()
	}
	clear(fw.conns)
}

type Stats struct {
	Forwards    int `json:"forwards"`
	Connections int `json:"connections"`
}

func New(d Dialer) *Forwarder {
	ctx, cancel := context.WithCancel(context.Background())
	return &Forwarder{
		dialer:   d,
		ctx:      ctx,
		cancel:   cancel,
		forwards: make(map[string]*forward),
	}
}

func (f *Forwarder) Forward(ctx context.Context, spec string) error {
	local, remote, err := parseSpec(spec)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return net.ErrClosed
	}
	if _, ok := f.forwards[spec]; ok {
		return nil
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", local)
	if err != nil {
		return err
	}
	fwCtx, fwCancel := context.WithCancel(f.ctx)
	fw := &forward{ctx: fwCtx, cancel: fwCancel, ln: ln, conns: make(map[net.Conn]bool)}
	f.forwards[spec] = fw
	f.wg.Go(func() { f.serve(spec, fw, remote) })
	return nil
}

func (f *Forwarder) CancelForward(ctx context.Context, spec string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fw, ok := f.forwards[spec]
	if !ok {
		return nil
	}
	delete(f.forwards, spec)
	fw.close()
	return nil
}

func (f *Forwarder) Close() error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.closed = true
	f.cancel()
	for _, fw := range f.forwards {
		fw.close()
	}
	clear(f.forwards)
	f.mu.Unlock()
	f.wg.Wait()
	return nil
}

func (f *Forwarder) Stats() Stats {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := Stats{Forwards: len(f.forwards)}
	for _, fw := range f.forwards {
		for _, local := range fw.conns {
			if local {
				s.Connections++
			}
		}
	}
	return s
}

func parseSpec(spec string) (local, remote string, err error) {
	host, rest, _ := strings.Cut(spec, ":")
	port, remote, ok := strings.Cut(rest, ":")

	if !ok {
		return "", "", fmt.Errorf("invalid forward spec %q", spec)
	}
	local = net.JoinHostPort(host, port)
	for _, addr := range []string{local, remote} {
		if err := checkAddr(addr); err != nil {
			return "", "", fmt.Errorf("invalid forward spec %q: %w", spec, err)
		}
	}

	return local, remote, nil

}

func checkAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "" {
		return errors.New("missing host")

	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("invalid port %q", port)
	}

	return nil
}

func (f *Forwarder) serve(spec string, fw *forward, remote string) {
	for {
		c, err := fw.ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			select {
			case <-f.ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		if !f.track(spec, fw, c, true) {
			_ = c.Close()
			return
		}
		f.wg.Go(func() { f.handle(spec, fw, c, remote) })
	}
}

func (f *Forwarder) handle(spec string, fw *forward, local net.Conn, remote string) {
	defer f.untrack(fw, local)
	ctx, cancel := context.WithTimeout(fw.ctx, dialTimeout)
	r, err := f.dialer.Dial(ctx, remote)
	cancel()
	if err != nil {
		_ = local.Close()
		return
	}
	if !f.track(spec, fw, r, false) {
		_ = r.Close()
		_ = local.Close()
		return
	}
	defer f.untrack(fw, r)
	pipe(local, r)
}

func (f *Forwarder) track(spec string, fw *forward, c net.Conn, local bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || f.forwards[spec] != fw {
		return false
	}
	fw.conns[c] = local
	return true
}

func (f *Forwarder) untrack(fw *forward, c net.Conn) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(fw.conns, c)
}

func pipe(local, remote net.Conn) {
	defer local.Close()
	defer remote.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		copyHalf(remote, local)
	}()
	copyHalf(local, remote)
	<-done
}

func copyHalf(dst, src net.Conn) {
	if _, err := io.Copy(dst, src); err != nil {
		_ = src.Close()
		_ = dst.Close()
		return
	}
	if cw, ok := dst.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}
