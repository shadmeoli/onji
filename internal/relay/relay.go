// Package relay forwards local TCP ports to addresses reached through a
// Dialer, for hosts that have no OpenSSH master to carry the traffic.
package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
)

type Dialer interface {
	Dial(ctx context.Context, addr string) (net.Conn, error)
}

type Forwarder struct {
	dialer Dialer
}

type Stats struct {
	Forwards    int `json:"forwards"`
	Connections int `json:"connections"`
}

func New(d Dialer) *Forwarder {
	return &Forwarder{dialer: d}
}

func (f *Forwarder) Forward(ctx context.Context, spec string) error {
	return errors.ErrUnsupported
}

func (f *Forwarder) CancelForward(ctx context.Context, spec string) error {
	return errors.ErrUnsupported
}

func (f *Forwarder) Close() error {
	return errors.ErrUnsupported
}

func (f *Forwarder) Stats() Stats {
	return Stats{}
}

func parseSpec(spec string) (local, remote string, err error) {
	host, rest, _ := strings.Cut(spec, ":")
	port, remote, ok := strings.Cut(rest, ":")

	if !ok {
		return "", "", fmt.Errorf("invalid forward spec %q: %w", spec, err)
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

func (f *Forwarder) serve(ln net.Listener, remote string) {}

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
