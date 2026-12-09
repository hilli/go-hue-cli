package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var fingerprintPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type client struct {
	base string
	key  string
	http *http.Client
}

func validAddress(address string) bool {
	if net.ParseIP(address) != nil {
		return true
	}
	host, port, err := net.SplitHostPort(address)
	n, portErr := strconv.Atoi(port)
	return err == nil && net.ParseIP(host) != nil && portErr == nil && n > 0 && n <= 65535
}

func newClient(b bridge, observed *string) *client {
	address := b.Address
	if net.ParseIP(address) != nil && strings.Contains(address, ":") {
		address = "[" + address + "]"
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			// Hue uses a private certificate. Pairing trusts first use after a
			// physical button press; subsequent requests require this exact pin.
			InsecureSkipVerify: true,
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return errors.New("missing bridge certificate")
				}
				sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
				pin := hex.EncodeToString(sum[:])
				if b.Fingerprint != "" && pin != b.Fingerprint {
					return errors.New("bridge certificate changed")
				}
				if b.Fingerprint == "" && observed == nil {
					return errors.New("bridge certificate is not pinned")
				}
				if observed != nil {
					if *observed != "" && *observed != pin {
						return errors.New("bridge certificate changed during pairing")
					}
					*observed = pin
				}
				return nil
			},
		},
	}
	return &client{
		base: "https://" + address, key: b.Key,
		http: &http.Client{
			Timeout: 10 * time.Second, Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return errors.New("bridge redirects are not allowed")
			},
		},
	}
}

func (c *client) close() { c.http.CloseIdleConnections() }

func (c *client) request(ctx context.Context, method, path string, body any, dst any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return errors.New("cannot encode bridge request")
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return errors.New("invalid bridge request")
	}
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("hue-application-key", c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("bridge request cancelled or timed out")
		}
		return errors.New("bridge connection failed; check address, network and certificate pin (re-pair explicitly if the certificate changed)")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		switch resp.StatusCode {
		case 401, 403:
			return errors.New("bridge authorization failed; press the link button and pair again")
		case 404:
			return errors.New("Hue resource not found or unsupported by this bridge/firmware")
		case 429:
			return errors.New("bridge rate limit reached; wait before retrying")
		default:
			return fmt.Errorf("bridge returned HTTP %d; state may be unchanged or partially applied; read state before retrying", resp.StatusCode)
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if err != nil || len(data) > 4*1024*1024 {
		return errors.New("cannot read bridge response or response exceeds 4 MiB")
	}
	if json.Unmarshal(data, dst) != nil {
		return errors.New("invalid JSON response from bridge")
	}
	return nil
}

type resource map[string]json.RawMessage

func (r resource) text(key string) string {
	var value string
	_ = json.Unmarshal(r[key], &value)
	return value
}

func (c *client) resources(ctx context.Context, method, kind, id string, body any) ([]resource, error) {
	path := "/clip/v2/resource/" + kind
	if id != "" {
		path += "/" + id
	}
	var response struct {
		Errors []json.RawMessage `json:"errors"`
		Data   []resource        `json:"data"`
	}
	if err := c.request(ctx, method, path, body, &response); err != nil {
		return nil, err
	}
	if len(response.Errors) != 0 {
		// Never echo bridge-supplied descriptions: they can contain credentials.
		return nil, fmt.Errorf("Hue rejected the request (%d API errors); check resource capabilities and input; read state before retrying", len(response.Errors))
	}
	if response.Data == nil || response.Errors == nil {
		return nil, errors.New("bridge response is missing its data or errors array")
	}
	if method == "GET" {
		for _, item := range response.Data {
			if !resourceIDPattern.MatchString(item.text("id")) || item.text("type") != kind {
				return nil, errors.New("bridge returned an invalid resource ID or type")
			}
		}
	}
	return response.Data, nil
}
