package hue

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

var (
	errCertificatePin = errors.New("bridge certificate pin verification failed")
	errRedirect       = errors.New("bridge redirects are not allowed")
)

// Client talks to one paired bridge over certificate-pinned HTTPS.
type Client struct {
	base string
	key  string
	http *http.Client
}

// ValidAddress reports whether address is a literal IP, optionally with a port.
func ValidAddress(address string) bool {
	if net.ParseIP(address) != nil {
		return true
	}
	host, port, err := net.SplitHostPort(address)
	n, portErr := strconv.Atoi(port)
	return err == nil && net.ParseIP(host) != nil && portErr == nil && n > 0 && n <= 65535
}

// NewClient returns a client that requires the bridge's pinned certificate.
func NewClient(b Bridge) *Client { return newClient(b, nil) }

func newClient(b Bridge, observed *string) *Client {
	address := b.Address
	if net.ParseIP(address) != nil && strings.Contains(address, ":") {
		address = "[" + address + "]"
	}
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			// Hue uses a private certificate. Pairing trusts first use after a
			// physical button press; subsequent requests require this exact pin.
			InsecureSkipVerify: true,
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return errCertificatePin
				}
				sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
				pin := hex.EncodeToString(sum[:])
				if b.Fingerprint != "" && pin != b.Fingerprint {
					return errCertificatePin
				}
				if b.Fingerprint == "" && observed == nil {
					return errCertificatePin
				}
				if observed != nil {
					if *observed != "" && *observed != pin {
						return errCertificatePin
					}
					*observed = pin
				}
				return nil
			},
		},
	}
	return &Client{
		base: "https://" + address, key: b.Key,
		http: &http.Client{
			Timeout: 10 * time.Second, Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return errRedirect
			},
		},
	}
}

// Close releases idle connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) request(ctx context.Context, method, path string, body any, dst any) error {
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
			return errors.New("resource not found or unsupported by this Hue bridge/firmware")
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

// Resource is a Hue API v2 resource with its fields preserved as returned.
type Resource map[string]json.RawMessage

// Reference identifies a related Hue resource.
type Reference struct {
	ID   string `json:"rid"`
	Type string `json:"rtype"`
}

func (r Resource) Reference(key string) Reference {
	var ref Reference
	_ = json.Unmarshal(r[key], &ref)
	return ref
}

func (r Resource) References(key string) []Reference {
	var refs []Reference
	_ = json.Unmarshal(r[key], &refs)
	return refs
}

// Text returns a top-level string field, or "".
func (r Resource) Text(key string) string {
	var value string
	_ = json.Unmarshal(r[key], &value)
	return value
}

// Name returns metadata.name, or the top-level name used by
// motion_area_configuration resources.
func (r Resource) Name() string {
	var metadata struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(r["metadata"], &metadata) == nil && metadata.Name != "" {
		return metadata.Name
	}
	return r.Text("name")
}

func (c *Client) resources(ctx context.Context, method, kind, id string, body any) ([]Resource, error) {
	path := "/clip/v2/resource"
	if kind != "" {
		path += "/" + kind
	}
	if id != "" {
		path += "/" + id
	}
	var response struct {
		Errors []json.RawMessage `json:"errors"`
		Data   []Resource        `json:"data"`
	}
	if err := c.request(ctx, method, path, body, &response); err != nil {
		return nil, err
	}
	if len(response.Errors) != 0 {
		// Never echo bridge-supplied descriptions: they can contain credentials.
		return nil, fmt.Errorf("the Hue bridge rejected the request (%d API errors); check resource capabilities and input; read state before retrying", len(response.Errors))
	}
	if response.Data == nil || response.Errors == nil {
		return nil, errors.New("bridge response is missing its data or errors array")
	}
	if method == http.MethodGet {
		for _, item := range response.Data {
			if !ValidID(item.Text("id")) || item.Text("type") == "" || (kind != "" && item.Text("type") != kind) {
				return nil, errors.New("bridge returned an invalid resource ID or type")
			}
		}
	}
	return response.Data, nil
}
