package discovery

import (
	"net"
	"os"
	"slices"
	"strings"
	"testing"

	"onji/internal/config"
)

func TestParseProcNet(t *testing.T) {
	const sample = `  sl  local_address rem_address   st
   0: 0100007F:0BB8 00000000:0000 0A
   1: 0100007F:0BB8 0100007F:C350 01
   2: 00000000000000000000000000000000:1F90 00000000000000000000000000000000:0000 0A
   3: 00000000000000000000000001000000:1F91 00000000000000000000000000000000:0000 0A
`
	got, err := parseProcNet(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := []Listener{{Address: "127.0.0.1", Port: 3000}, {Address: "::", Port: 8080}, {Address: "::1", Port: 8081}}
	if !slices.Equal(got, want) {
		t.Errorf("parseProcNet() = %+v, want %+v", got, want)
	}
	for _, addr := range []string{"0100:0BB8", "ZZZZZZZZ:0BB8", "0100007F", "0100007F:XYZ"} {
		if _, err := parseProcNet(strings.NewReader("header\n0: " + addr + " 0 0A\n")); err == nil {
			t.Errorf("parseProcNet accepted %q", addr)
		}
	}
}

func TestReadProcNet(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got, err := ReadProcNet(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	want := Listener{Address: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port}
	if !slices.Contains(got, want) {
		t.Errorf("ReadProcNet() = %+v, want it to contain %+v", got, want)
	}
}

func TestFilter(t *testing.T) {
	a, b, c := Listener{Address: "127.0.0.1", Port: 22}, Listener{Address: "127.0.0.1", Port: 3000}, Listener{Address: "::1", Port: 8080}
	all := []Listener{a, b, b, c}
	for _, tt := range []struct {
		host config.Host
		want []Listener
	}{
		{config.Host{}, []Listener{a, b, c}},
		{config.Host{ExcludePorts: []int{22}}, []Listener{b, c}},
		{config.Host{IncludePorts: []int{22, 3000}, ExcludePorts: []int{22}}, []Listener{b}},
	} {
		got, err := Filter(all, tt.host, 3)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("Filter(%+v) = %+v, %v; want %+v", tt.host, got, err, tt.want)
		}
	}
	if _, err := Filter(all, config.Host{}, 2); err == nil {
		t.Error("Filter ignored the limit")
	}
}
