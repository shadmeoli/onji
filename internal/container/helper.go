package container

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const HelperArg = "relay-helper"

const (
	statusOK byte = iota
	statusErr
)

const (
	dialTimeout = 10 * time.Second
	maxMessage  = 1024
)

type message struct {
	id     uint64
	status byte
	text   string
	fd     int
}

type dialResult struct {
	conn net.Conn
	err  error
}

type helper struct {
	cmd     *exec.Cmd
	stderr  *limitedBuffer
	conn    *net.UnixConn
	done    chan struct{}
	mu      sync.Mutex
	next    uint64
	pending map[uint64]chan dialResult
	err     error
}

func startHelper(life, attempt context.Context, pid int) (*helper, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	parent, child, err := socketpair()
	if err != nil {
		return nil, err
	}
	h := newHelper(parent, make(chan struct{}))
	h.stderr = &limitedBuffer{limit: 4096}
	h.cmd = exec.CommandContext(life, "nsenter", "-U", "--preserve-credentials", "-n", "-t", strconv.Itoa(pid), "--", exe, HelperArg)
	h.cmd.ExtraFiles = []*os.File{child}
	h.cmd.Stderr = h.stderr
	h.cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	h.cmd.WaitDelay = time.Second
	err = h.cmd.Start()
	_ = child.Close()
	if err != nil {
		_ = parent.Close()
		return nil, fmt.Errorf("start relay helper: %w", err)
	}
	go func() {
		_ = h.cmd.Wait()
		close(h.done)
	}()
	if err := h.waitReady(attempt); err != nil {
		_ = h.Close()
		if msg := h.stderr.String(); msg != "" {
			return nil, fmt.Errorf("start relay helper: %s: %w", msg, err)
		}
		return nil, fmt.Errorf("start relay helper: %w", err)
	}
	go h.read()
	return h, nil
}

func newHelper(conn *net.UnixConn, done chan struct{}) *helper {
	return &helper{conn: conn, done: done, pending: make(map[uint64]chan dialResult)}
}

func (h *helper) waitReady(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() { _ = h.conn.SetReadDeadline(time.Now()) })
	m, err := readMsg(h.conn)
	if !stop() {
		if err == nil && m.fd >= 0 {
			_ = unix.Close(m.fd)
		}
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if m.fd >= 0 {
		_ = unix.Close(m.fd)
	}
	if m.status != statusOK {
		return errors.New(m.text)
	}
	return nil
}

func (h *helper) read() {
	for {
		m, err := readMsg(h.conn)
		if err != nil {
			h.fail(err)
			return
		}
		r := m.result()
		h.mu.Lock()
		ch, ok := h.pending[m.id]
		if ok {
			delete(h.pending, m.id)
			ch <- r
		}
		h.mu.Unlock()
		if !ok && r.conn != nil {
			_ = r.conn.Close()
		}
	}
}

func (h *helper) fail(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err == nil {
		h.err = fmt.Errorf("relay helper stopped: %w", err)
	}
	for id, ch := range h.pending {
		ch <- dialResult{err: h.err}
		delete(h.pending, id)
	}
}

func (h *helper) Dial(ctx context.Context, addr string) (net.Conn, error) {
	h.mu.Lock()
	if h.err != nil {
		h.mu.Unlock()
		return nil, h.err
	}
	h.next++
	id := h.next
	ch := make(chan dialResult, 1)
	h.pending[id] = ch
	h.mu.Unlock()

	if err := writeMsg(h.conn, message{id: id, status: statusOK, text: addr, fd: -1}); err != nil {
		h.forget(id, ch)
		return nil, err
	}
	select {
	case r := <-ch:
		return r.conn, r.err
	case <-ctx.Done():
		h.forget(id, ch)
		return nil, ctx.Err()
	}
}

func (h *helper) forget(id uint64, ch chan dialResult) {
	h.mu.Lock()
	delete(h.pending, id)
	h.mu.Unlock()
	select {
	case r := <-ch:
		if r.conn != nil {
			_ = r.conn.Close()
		}
	default:
	}
}

func (h *helper) alive() bool {
	select {
	case <-h.done:
		return false
	default:
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.err == nil
}

func (h *helper) Close() error {
	_ = h.conn.Close()
	if h.cmd != nil && h.cmd.Process != nil {
		select {
		case <-h.done:
		case <-time.After(time.Second):
			_ = h.cmd.Process.Kill()
			<-h.done
		}
	}
	h.fail(net.ErrClosed)
	return nil
}

func (m message) result() dialResult {
	if m.status != statusOK || m.fd < 0 {
		if m.fd >= 0 {
			_ = unix.Close(m.fd)
		}
		if m.text == "" {
			m.text = "relay helper sent no connection"
		}
		return dialResult{err: errors.New(m.text)}
	}
	f := os.NewFile(uintptr(m.fd), "container")
	c, err := net.FileConn(f)
	_ = f.Close()
	return dialResult{conn: c, err: err}
}

func RunHelper() error {
	f := os.NewFile(3, "relay-helper")
	c, err := net.FileConn(f)
	_ = f.Close()
	if err != nil {
		return err
	}
	uc, ok := c.(*net.UnixConn)
	if !ok {
		_ = c.Close()
		return errors.New("fd 3 is not a Unix socket")
	}
	return ServeHelper(uc)
}

func ServeHelper(c *net.UnixConn) error {
	defer c.Close()
	var wg sync.WaitGroup
	defer wg.Wait()
	if err := writeMsg(c, message{status: statusOK, text: "ready", fd: -1}); err != nil {
		return err
	}
	for {
		m, err := readMsg(c)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if m.fd >= 0 {
			_ = unix.Close(m.fd)
		}
		wg.Go(func() { serveDial(c, m.id, m.text) })
	}
}

func serveDial(c *net.UnixConn, id uint64, addr string) {
	reply := func(err error) {
		_ = writeMsg(c, message{id: id, status: statusErr, text: err.Error(), fd: -1})
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		reply(err)
		return
	}
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.Dial("tcp", addr)
	if err != nil {
		reply(err)
		return
	}
	defer conn.Close()
	f, err := conn.(*net.TCPConn).File()
	if err != nil {
		reply(err)
		return
	}
	defer f.Close()
	_ = writeMsg(c, message{id: id, status: statusOK, fd: int(f.Fd())})
}

func socketpair() (*net.UnixConn, *os.File, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	pf := os.NewFile(uintptr(fds[0]), "relay-helper")
	child := os.NewFile(uintptr(fds[1]), "relay-helper")
	c, err := net.FileConn(pf)
	_ = pf.Close()
	if err != nil {
		_ = child.Close()
		return nil, nil, err
	}
	return c.(*net.UnixConn), child, nil
}

func writeMsg(c *net.UnixConn, m message) error {
	if len(m.text) > maxMessage-9 {
		m.text = m.text[:maxMessage-9]
	}
	b := make([]byte, 9+len(m.text))
	binary.BigEndian.PutUint64(b, m.id)
	b[8] = m.status
	copy(b[9:], m.text)
	var oob []byte
	if m.fd >= 0 {
		oob = unix.UnixRights(m.fd)
	}
	_, _, err := c.WriteMsgUnix(b, oob, nil)
	return err
}

func readMsg(c *net.UnixConn) (message, error) {
	b := make([]byte, maxMessage)
	oob := make([]byte, unix.CmsgSpace(4))
	n, oobn, _, _, err := c.ReadMsgUnix(b, oob)
	if err != nil {
		return message{}, err
	}
	fd := -1
	if oobn > 0 {
		cmsgs, err := unix.ParseSocketControlMessage(oob[:oobn])
		if err == nil {
			for i := range cmsgs {
				fds, err := unix.ParseUnixRights(&cmsgs[i])
				if err != nil {
					continue
				}
				for _, f := range fds {
					if fd < 0 {
						fd = f
					} else {
						_ = unix.Close(f)
					}
				}
			}
		}
	}
	if n == 0 {
		if fd >= 0 {
			_ = unix.Close(fd)
		}
		return message{}, io.EOF
	}
	if n < 9 {
		if fd >= 0 {
			_ = unix.Close(fd)
		}
		return message{}, errors.New("relay helper sent a short message")
	}
	return message{id: binary.BigEndian.Uint64(b), status: b[8], text: string(b[9:n]), fd: fd}, nil
}
