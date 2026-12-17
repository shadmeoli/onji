package discovery

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"onji/internal/config"
)

type localRunner struct{}

func (localRunner) Run(ctx context.Context, script string) ([]byte, error) {
	b, err := exec.CommandContext(ctx, "sh", "-c", script).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, b)
	}
	return b, nil
}

func TestDiscoverListenerAndRemoval(t *testing.T) {
	for _, bin := range []string{"python3", "ss"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " required")
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	host := config.Host{IncludePorts: []int{port}}
	services, err := Scan(ctx, localRunner{}, host, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(services) != 1 || services[0].Port != port || services[0].Identity == "" {
		t.Fatalf("unexpected discovery: %+v", services)
	}
	ln.Close()
	services, err = Scan(ctx, localRunner{}, host, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(services) != 0 {
		t.Fatalf("closed service retained: %+v", services)
	}
}

type noSSRunner struct{ path string }

func newNoSSRunner(t *testing.T) noSSRunner {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 required")
	}
	dir := t.TempDir()
	if err := os.Symlink(python, filepath.Join(dir, "python3")); err != nil {
		t.Fatal(err)
	}
	return noSSRunner{path: dir}
}

func (r noSSRunner) Run(ctx context.Context, script string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	cmd.Env = []string{"PATH=" + r.path}
	b, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, b)
	}
	return b, nil
}

func TestDiscoverWithoutSS(t *testing.T) {
	r := newNoSSRunner(t)
	var ports []int
	var want []Listener
	for _, addr := range []string{"127.0.0.1:0", "0.0.0.0:0", "[::1]:0", "[::]:0"} {
		network := "tcp4"
		if addr[0] == '[' {
			network = "tcp6"
		}
		ln, err := net.Listen(network, addr)
		if err != nil {
			continue
		}
		defer ln.Close()
		a := ln.Addr().(*net.TCPAddr)
		ports = append(ports, a.Port)
		want = append(want, Listener{Address: a.IP.String(), Port: a.Port, PID: os.Getpid()})
	}
	if len(want) == 0 {
		t.Skip("cannot listen on loopback")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	host := config.Host{IncludePorts: ports}
	services, err := Scan(ctx, r, host, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]Listener, 0, len(services))
	for _, s := range services {
		if s.Identity == "" || s.Name == "" {
			t.Errorf("service %s has no process details: %+v", s.ID(), s)
		}
		got = append(got, Listener{Address: s.Address, Port: s.Port, PID: s.PID})
	}
	byID := func(a, b Listener) int { return cmp.Compare(a.ID(), b.ID()) }
	slices.SortFunc(got, byID)
	slices.SortFunc(want, byID)
	if !slices.Equal(got, want) {
		t.Fatalf("Scan without ss = %+v, want %+v", got, want)
	}
}

func TestDiscoverWithAndWithoutSSAgree(t *testing.T) {
	if _, err := exec.LookPath("ss"); err != nil {
		t.Skip("ss required")
	}
	r := newNoSSRunner(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	host := config.Host{IncludePorts: []int{ln.Addr().(*net.TCPAddr).Port}}
	withSS, err := Scan(ctx, localRunner{}, host, 10)
	if err != nil {
		t.Fatal(err)
	}
	withoutSS, err := Scan(ctx, r, host, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(withSS, withoutSS) {
		t.Fatalf("with ss = %+v, without ss = %+v", withSS, withoutSS)
	}
}
