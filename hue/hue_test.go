package hue

import (
	"encoding/json"
	"net"
	"strings"
	"testing"

	"github.com/grandcat/zeroconf"
)

const bridgeID = "001788fffe123456"

func TestParseDiscovery(t *testing.T) {
	entry := &zeroconf.ServiceEntry{
		Port: 443, Text: []string{"bridgeid=" + strings.ToUpper(bridgeID)},
		AddrIPv4: []net.IP{net.ParseIP("192.0.2.1")},
	}
	entry.Instance = "Hue Bridge"
	b := parseDiscovery(entry)
	if b.ID != bridgeID || b.Address != "192.0.2.1" || b.Name != "Hue Bridge" {
		t.Fatalf("unexpected discovery: %#v", b)
	}
	entry.AddrIPv4 = nil
	entry.AddrIPv6 = []net.IP{net.ParseIP("fe80::1"), net.ParseIP("2001:db8::1")}
	entry.Port = 8443
	b = parseDiscovery(entry)
	if b.Address != "[2001:db8::1]:8443" || !ValidAddress(b.Address) {
		t.Fatalf("IPv6 discovery failed: %#v", b)
	}
	entry.Text = []string{"bridgeid=invalid"}
	if parseDiscovery(entry).ID != "" || parseDiscovery(nil).ID != "" {
		t.Fatal("invalid bridge advertised")
	}
}

func TestResourceNameFallsBackToTopLevelName(t *testing.T) {
	for raw, want := range map[string]string{
		`{"metadata":{"name":"Desk"},"name":"ignored"}`: "Desk",
		`{"name":"Motion area køkken"}`:                 "Motion area køkken",
		`{"metadata":{}}`:                               "",
	} {
		var r Resource
		if err := json.Unmarshal([]byte(raw), &r); err != nil || r.Name() != want {
			t.Fatalf("%s: Name() = %q, want %q", raw, r.Name(), want)
		}
	}
}

func TestMatchPrefersExactThenCaseInsensitive(t *testing.T) {
	items := []Named{
		{ID: "a", Name: "Desk"}, {ID: "b", Name: "desk"},
		{ID: "c", Name: "Relax", Qualified: "Stue/Relax"}, {ID: "d", Name: "Bad dør"},
	}
	for ref, want := range map[string]string{"Desk": "a", "desk": "b", "DESK": "a,b", "stue/relax": "c", "BAD DØR": "d", "Des": ""} {
		var ids []string
		for _, m := range Match(items, ref) {
			ids = append(ids, m.ID)
		}
		if strings.Join(ids, ",") != want {
			t.Fatalf("Match(%q) = %v, want %s", ref, ids, want)
		}
	}
}

func TestPrintableRemovesControlCharacters(t *testing.T) {
	if got := Printable("a\tb\nc\x1b[31m"); got != "a b c [31m" {
		t.Fatalf("Printable = %q", got)
	}
}
