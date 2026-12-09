package main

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

type discoveredBridge struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Name    string `json:"name"`
}

func discover(ctx context.Context) ([]discoveredBridge, error) {
	if ctx.Err() != nil {
		return nil, errors.New("bridge discovery cancelled")
	}
	parent := ctx
	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, errors.New("cannot start mDNS discovery; use pair --address IP instead")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	entries := make(chan *zeroconf.ServiceEntry)
	if err := resolver.Browse(ctx, "_hue._tcp", "local.", entries); err != nil {
		return nil, errors.New("mDNS discovery failed; use pair --address IP instead")
	}
	found := map[string]discoveredBridge{}
	for entry := range entries {
		b := parseDiscovery(entry)
		if b.ID != "" {
			found[b.ID] = b
		}
	}
	if parent.Err() != nil {
		return nil, errors.New("bridge discovery cancelled")
	}
	result := make([]discoveredBridge, 0, len(found))
	for _, b := range found {
		result = append(result, b)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}

func parseDiscovery(entry *zeroconf.ServiceEntry) discoveredBridge {
	if entry == nil {
		return discoveredBridge{}
	}
	b := discoveredBridge{Name: entry.Instance}
	for _, txt := range entry.Text {
		if key, value, ok := strings.Cut(txt, "="); ok && strings.EqualFold(key, "bridgeid") {
			b.ID = strings.ToLower(value)
		}
	}
	if !bridgeIDPattern.MatchString(b.ID) {
		return discoveredBridge{}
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
		return discoveredBridge{}
	}
	if entry.Port > 0 && entry.Port != 443 {
		b.Address = net.JoinHostPort(b.Address, fmt.Sprint(entry.Port))
	}
	return b
}

func pair(ctx context.Context, address string) (bridge, error) {
	b := bridge{Address: address}
	var pin string
	c := newClient(b, &pin)
	defer c.close()
	var info struct {
		BridgeID string `json:"bridgeid"`
	}
	if err := c.request(ctx, "GET", "/api/config", nil, &info); err != nil {
		return b, err
	}
	b.ID = strings.ToLower(info.BridgeID)
	if !bridgeIDPattern.MatchString(b.ID) {
		return b, errors.New("address did not return a valid Hue bridge ID")
	}
	var responses []struct {
		Success *struct {
			Username string `json:"username"`
		} `json:"success"`
		Error *struct {
			Type int `json:"type"`
		} `json:"error"`
	}
	if err := c.request(ctx, "POST", "/api", map[string]string{"devicetype": "hue-cli#agent"}, &responses); err != nil {
		return b, err
	}
	if len(responses) != 1 {
		return b, errors.New("unexpected bridge pairing response")
	}
	response := responses[0]
	if response.Error != nil {
		if response.Error.Type == 101 {
			return b, errors.New("link button not pressed; press it, then retry pairing")
		}
		return b, fmt.Errorf("bridge rejected pairing (Hue error %d)", response.Error.Type)
	}
	if response.Success == nil || response.Success.Username == "" {
		return b, errors.New("bridge pairing response is missing the application key")
	}
	b.Key, b.Fingerprint = response.Success.Username, pin
	return b, nil
}
