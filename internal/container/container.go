// Package container connects onjid to a local Docker container without SSH.
package container

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"

	"onji/internal/config"
	"onji/internal/discovery"
	"onji/internal/relay"
)

type Conn struct {
	name      string
	pid       int
	pidfd     int
	fwd       *relay.Forwarder
	helper    *helper
	closed    atomic.Bool
	closeOnce sync.Once
}

type details struct {
	State struct {
		Running bool
		Pid     int
	}
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress         string
			GlobalIPv6Address string
		}
	}
}

func Connect(life, attempt context.Context, name string) (*Conn, error) {
	info, err := inspect(attempt, name)
	if err != nil {
		return nil, err
	}
	if !info.State.Running || info.State.Pid <= 0 {
		return nil, fmt.Errorf("container %s is not running", name)
	}
	pidfd, err := unix.PidfdOpen(info.State.Pid, 0)
	if err != nil {
		return nil, fmt.Errorf("watch container %s: %w", name, err)
	}
	c := &Conn{name: name, pid: info.State.Pid, pidfd: pidfd}
	again, err := inspect(attempt, name)
	if err == nil && again.State.Pid != info.State.Pid {
		err = fmt.Errorf("container %s restarted while connecting", name)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	rootless, err := isRootless(attempt)
	if err != nil {
		c.Close()
		return nil, err
	}
	var d relay.Dialer
	if rootless {
		h, err := startHelper(life, attempt, info.State.Pid)
		if err != nil {
			c.Close()
			return nil, err
		}
		c.helper, d = h, h
	} else {
		b, err := newBridgeDialer(name, info)
		if err != nil {
			c.Close()
			return nil, err
		}
		d = b
	}
	c.fwd = relay.New(d)
	return c, nil
}

func (c *Conn) Run(ctx context.Context, script string) ([]byte, error) {
	if !c.Alive() {
		return nil, fmt.Errorf("container %s is not running", c.name)
	}
	return docker(ctx, "exec", c.name, "sh", "-c", script)
}

func (c *Conn) Scan(_ context.Context, host config.Host, limit int) ([]discovery.Listener, error) {
	listeners, err := discovery.ReadProcNet(c.pid)
	// A dead container's PID may have been reused.
	if !c.Alive() {
		return nil, fmt.Errorf("container %s is not running", c.name)
	}
	if err != nil {
		return nil, err
	}
	return discovery.Filter(listeners, host, limit)
}

func (c *Conn) Forward(ctx context.Context, spec string) error {
	return c.fwd.Forward(ctx, spec)
}

func (c *Conn) CancelForward(ctx context.Context, spec string) error {
	return c.fwd.CancelForward(ctx, spec)
}

func (c *Conn) Alive() bool {
	if c.closed.Load() {
		return false
	}
	fds := []unix.PollFd{{Fd: int32(c.pidfd), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, 0)
	if errors.Is(err, unix.EINTR) {
		return true
	}
	if err != nil || n > 0 {
		return false
	}
	return c.helper == nil || c.helper.alive()
}

func (c *Conn) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		if c.fwd != nil {
			_ = c.fwd.Close()
		}
		if c.helper != nil {
			_ = c.helper.Close()
		}
		_ = unix.Close(c.pidfd)
	})
	return nil
}

func inspect(ctx context.Context, name string) (details, error) {
	out, err := docker(ctx, "inspect", "--type", "container", "--", name)
	if err != nil {
		return details{}, err
	}
	var all []details
	if err := json.Unmarshal(out, &all); err != nil {
		return details{}, fmt.Errorf("docker inspect %s: %w", name, err)
	}
	if len(all) != 1 {
		return details{}, fmt.Errorf("docker inspect %s: want one container, got %d", name, len(all))
	}
	return all[0], nil
}

func isRootless(ctx context.Context) (bool, error) {
	out, err := docker(ctx, "info", "--format", "{{json .SecurityOptions}}")
	if err != nil {
		return false, err
	}
	var opts []string
	if err := json.Unmarshal(out, &opts); err != nil {
		return false, fmt.Errorf("docker info: %w", err)
	}
	return slices.ContainsFunc(opts, func(o string) bool { return strings.Contains(o, "name=rootless") }), nil
}

type bridgeDialer struct{ v4, v6 string }

func newBridgeDialer(name string, info details) (bridgeDialer, error) {
	var b bridgeDialer
	networks := info.NetworkSettings.Networks
	keys := make([]string, 0, len(networks))
	for k := range networks {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if b.v4 == "" {
			b.v4 = networks[k].IPAddress
		}
		if b.v6 == "" {
			b.v6 = networks[k].GlobalIPv6Address
		}
	}
	if b.v4 == "" && b.v6 == "" {
		return b, fmt.Errorf("container %s has no bridge network address; host networking is not supported", name)
	}
	return b, nil
}

func (b bridgeDialer) target(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return addr, nil
	}
	first, second := b.v4, b.v6
	if ip.To4() == nil {
		first, second = b.v6, b.v4
	}
	if first == "" {
		first = second
	}
	return net.JoinHostPort(first, port), nil
}

func (b bridgeDialer) Dial(ctx context.Context, addr string) (net.Conn, error) {
	target, err := b.target(addr)
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", target)
}

type limitedBuffer struct {
	mu       sync.Mutex
	b        bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if left := b.limit - b.b.Len(); len(p) > left {
		p = p[:left]
		b.overflow = true
	}
	_, _ = b.b.Write(p)
	return n, nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func docker(ctx context.Context, args ...string) ([]byte, error) {
	out, stderr := &limitedBuffer{limit: 2 << 20}, &limitedBuffer{limit: 4096}
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout, cmd.Stderr = out, stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("docker: %s: %w", msg, err)
		}
		return nil, fmt.Errorf("docker: %w", err)
	}
	if out.overflow {
		return nil, errors.New("docker output exceeded 2 MiB; narrow discovery rules")
	}
	return []byte(out.String()), nil
}
