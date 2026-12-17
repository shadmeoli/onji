// Package relay forwards local TCP ports to addresses reached through a
// Dialer, for hosts that have no OpenSSH master to carry the traffic.
package relay

import (
	"context"
	"errors"
	"net"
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
	return "", "", errors.ErrUnsupported
}

func (f *Forwarder) serve(ln net.Listener, remote string) {}

func pipe(local, remote net.Conn) {}
