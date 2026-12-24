package discovery

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"

	"onji/internal/config"
)

// decodeAddr converts an address from /proc/net/tcp or tcp6, such as
// 0100007F, to its usual form, such as 127.0.0.1.
func decodeAddr(s string) (string, error) {
	b, err := hex.DecodeString(s)
	if err != nil {
		return "", fmt.Errorf("invalid address %q: %w", s, err)
	}
	if len(b) != 4 && len(b) != 16 {
		return "", fmt.Errorf("invalid address %q", s)
	}
	// The kernel prints each 4-byte word in little-endian order on amd64 and
	// arm64.
	for i := 0; i < len(b); i += 4 {
		slices.Reverse(b[i : i+4])
	}
	ip, _ := netip.AddrFromSlice(b)
	return ip.String(), nil
}

// stateListen is the kernel's code for a listening TCP socket.
const stateListen = "0A"

// parseProcNet returns the listening sockets in r, which is in the format of
// /proc/net/tcp and tcp6. The owning processes are not filled in.
func parseProcNet(r io.Reader) ([]Listener, error) {
	var listeners []Listener
	sc := bufio.NewScanner(r)
	sc.Scan()

	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 || fields[3] != stateListen {
			continue
		}
		addrHex, portHex, ok := strings.Cut(fields[1], ":")
		if !ok {
			return nil, fmt.Errorf("invalid local address %q", fields[1])
		}
		addr, err := decodeAddr(addrHex)
		if err != nil {
			return nil, err
		}
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil {
			return nil, fmt.Errorf("invalid port %q: %w", portHex, err)
		}
		listeners = append(listeners, Listener{Address: addr, Port: int(port)})
	}
	return listeners, sc.Err()
}

// ReadProcNet returns the sockets listening in the network namespace of the
// local process pid.
func ReadProcNet(pid int) ([]Listener, error) {
	var all []Listener
	for _, name := range []string{"tcp", "tcp6"} {
		f, err := os.Open(fmt.Sprintf("/proc/%d/net/%s", pid, name))
		if name == "tcp6" && errors.Is(err, fs.ErrNotExist) {
			continue // IPv6 is disabled.
		}
		if err != nil {
			return nil, err
		}
		found, err := parseProcNet(f)
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		all = append(all, found...)
	}
	return all, nil
}

// Filter applies host's port rules to listeners and drops duplicates. It fails
// if more than limit remain.
func Filter(listeners []Listener, host config.Host, limit int) ([]Listener, error) {
	var result []Listener
	seen := make(map[string]bool)
	for _, l := range listeners {
		included := len(host.IncludePorts) == 0 || slices.Contains(host.IncludePorts, l.Port)
		if !included || slices.Contains(host.ExcludePorts, l.Port) || seen[l.ID()] {
			continue
		}
		seen[l.ID()] = true
		result = append(result, l)
	}
	if len(result) > limit {
		return nil, errors.New("service limit exceeded; narrow include_ports or increase max_services_per_host")
	}
	return result, nil
}
