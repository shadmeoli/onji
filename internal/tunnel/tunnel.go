// Package tunnel manages the local port forwards for discovered services.
package tunnel

import (
	"context"
	"fmt"
	"net"
	"strconv"

	"onji/internal/discovery"
)

// Transport adds and removes port forwards given in ssh -L syntax.
type Transport interface {
	Forward(context.Context, string) error
	CancelForward(context.Context, string) error
}

// Forward is an active port forward: Local is the local address and Spec its
// ssh -L specification.
type Forward struct{ Local, Spec string }

// Manager tracks the forwards made through one Transport. It is not safe for
// concurrent use.
type Manager struct {
	transport Transport
	active    map[string]Forward
}

// New returns a Manager with no forwards that uses t.
func New(t Transport) *Manager { return &Manager{transport: t, active: make(map[string]Forward)} }

// Lookup returns the active forward for service id, if there is one.
func (m *Manager) Lookup(id string) (Forward, bool) {
	f, ok := m.active[id]
	return f, ok
}

// IDs returns the service IDs that have an active forward.
func (m *Manager) IDs() []string {
	ids := make([]string, 0, len(m.active))
	for id := range m.active {
		ids = append(ids, id)
	}
	return ids
}

// Add forwards l to the same local port if it is free, otherwise to another
// free port, and returns the forward. If l is already forwarded, Add returns
// the existing forward.
func (m *Manager) Add(ctx context.Context, l discovery.Listener) (Forward, error) {
	if f, ok := m.Lookup(l.ID()); ok {
		return f, nil
	}
	var last error
	for attempt := range 8 {
		if err := ctx.Err(); err != nil {
			return Forward{}, err
		}
		port := l.Port
		if attempt > 0 {
			// OpenSSH owns the final bind. The temporary reservation is only a
			// candidate; a race is retried, never reported as a working tunnel.
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				return Forward{}, err
			}
			port = ln.Addr().(*net.TCPAddr).Port
			_ = ln.Close() // Only the port number was needed.
		}
		local := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		spec := local + ":" + net.JoinHostPort(l.Destination(), strconv.Itoa(l.Port))
		if err := m.transport.Forward(ctx, spec); err != nil {
			last = err
			continue
		}
		f := Forward{Local: local, Spec: spec}
		m.active[l.ID()] = f
		return f, nil
	}
	return Forward{}, fmt.Errorf("cannot create forward: %w", last)
}

// Remove cancels the forward for service id. It does nothing if id has no
// forward.
func (m *Manager) Remove(ctx context.Context, id string) error {
	f, ok := m.active[id]
	if !ok {
		return nil
	}
	if err := m.transport.CancelForward(ctx, f.Spec); err != nil {
		return err
	}
	delete(m.active, id)
	return nil
}
