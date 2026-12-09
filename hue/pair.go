package hue

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Pair requests an application key after the physical link button is pressed.
// It trusts the certificate on first use and returns its pin with the key.
func Pair(ctx context.Context, address string) (Bridge, error) {
	if !ValidAddress(address) {
		return Bridge{}, errors.New("bridge address must be a literal IP, optionally with a port")
	}
	b := Bridge{Address: address}
	var pin string
	c := newClient(b, &pin)
	defer c.Close()
	var info struct {
		BridgeID string `json:"bridgeid"`
	}
	if err := c.request(ctx, "GET", "/api/config", nil, &info); err != nil {
		return b, err
	}
	b.ID = strings.ToLower(info.BridgeID)
	if !ValidBridgeID(b.ID) {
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
