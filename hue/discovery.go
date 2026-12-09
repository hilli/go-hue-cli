package hue

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/grandcat/zeroconf"
)

// DiscoveredBridge is a bridge advertised over mDNS; it carries no credentials.
type DiscoveredBridge struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Name    string `json:"name"`
}

// Discover browses _hue._tcp.local for five seconds.
func Discover(ctx context.Context) ([]DiscoveredBridge, error) {
	if ctx.Err() != nil {
		return nil, errors.New("bridge discovery cancelled")
	}
	parent := ctx
	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, errors.New("cannot start mDNS discovery; pair with an explicit IP address instead")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	entries := make(chan *zeroconf.ServiceEntry)
	if err := resolver.Browse(ctx, "_hue._tcp", "local.", entries); err != nil {
		return nil, errors.New("mDNS discovery failed; pair with an explicit IP address instead")
	}
	found := map[string]DiscoveredBridge{}
	for entry := range entries {
		b := parseDiscovery(entry)
		if b.ID != "" {
			found[b.ID] = b
		}
	}
	if parent.Err() != nil {
		return nil, errors.New("bridge discovery cancelled")
	}
	result := make([]DiscoveredBridge, 0, len(found))
	for _, b := range found {
		result = append(result, b)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}

func parseDiscovery(entry *zeroconf.ServiceEntry) DiscoveredBridge {
	if entry == nil {
		return DiscoveredBridge{}
	}
	b := DiscoveredBridge{Name: entry.Instance}
	for _, txt := range entry.Text {
		if key, value, ok := strings.Cut(txt, "="); ok && strings.EqualFold(key, "bridgeid") {
			b.ID = strings.ToLower(value)
		}
	}
	if !ValidBridgeID(b.ID) {
		return DiscoveredBridge{}
	}
	if len(entry.AddrIPv4) > 0 {
		b.Address = entry.AddrIPv4[0].String()
	} else {
		for _, ip := range entry.AddrIPv6 {
			if !ip.IsLinkLocalUnicast() {
				b.Address = ip.String()
				break
			}
		}
	}
	if b.Address == "" {
		return DiscoveredBridge{}
	}
	if entry.Port > 0 && entry.Port != 443 {
		b.Address = net.JoinHostPort(b.Address, fmt.Sprint(entry.Port))
	}
	return b
}
