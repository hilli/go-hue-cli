package hue

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

const maxEventBytes = 1024 * 1024

// Event preserves one complete SSE frame, including the original Hue JSON array.
// ID is the SSE resume cursor, not the ID of an envelope or resource in Data.
type Event struct {
	ID    string          `json:"sse_id"`
	Event string          `json:"sse_event"`
	Data  json.RawMessage `json:"data"`
}

// EventStatus is a diagnostic, never part of the machine-readable event stream.
// Connected permits a bounded snapshot refresh before buffered events are read.
type EventStatus struct {
	Connected bool
	Message   string
}

// Events listens until cancellation or a permanent error. Network interruptions,
// HTTP 429 and server errors reconnect with a 1-30 second exponential backoff.
// Callbacks run synchronously; callback errors stop the stream without retrying.
func (c *Client) Events(ctx context.Context, handle func(Event) error, status func(EventStatus) error) error {
	if handle == nil || status == nil {
		return errors.New("event and status handlers are required")
	}
	lastID := ""
	delay := time.Second
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		received := false
		retry, err := c.eventConnection(ctx, &lastID, func(event Event) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := handle(event); err != nil {
				return err
			}
			received = true
			return nil
		}, status)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !retry {
			return err
		}
		if received {
			delay = time.Second
		}
		if err := status(EventStatus{Message: fmt.Sprintf("%s; reconnecting in %s (events may be missed).", err, delay)}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay = min(2*delay, 30*time.Second)
	}
}

func (c *Client) eventConnection(ctx context.Context, lastID *string, handle func(Event) error, status func(EventStatus) error) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/eventstream/clip/v2", nil)
	if err != nil {
		return false, errors.New("invalid bridge event request")
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("hue-application-key", c.key)
	if *lastID != "" {
		req.Header.Set("Last-Event-ID", *lastID)
	}
	// Keep the pinned transport and its connection/header deadlines, but not
	// the ordinary client's whole-request deadline on this long-lived body.
	client := *c.http
	client.Timeout = 0
	resp, err := client.Do(req)
	if err != nil {
		var record tls.RecordHeaderError
		var alert tls.AlertError
		var certificate *tls.CertificateVerificationError
		switch {
		case errors.Is(err, errCertificatePin):
			return false, errors.New("bridge certificate pin verification failed; re-pair explicitly if the certificate changed")
		case errors.Is(err, errRedirect):
			return false, errRedirect
		case errors.As(err, &record), errors.As(err, &alert), errors.As(err, &certificate):
			return false, errors.New("bridge event stream TLS handshake failed; check the bridge address and TLS configuration")
		default:
			return true, errors.New("bridge event stream connection failed; check the address, network and TLS configuration")
		}
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return false, errors.New("bridge authorization failed; press the link button and pair again")
	case resp.StatusCode == http.StatusNotFound:
		return false, errors.New("event streaming is unsupported by this Hue bridge/firmware")
	case resp.StatusCode != http.StatusOK:
		return resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 && resp.StatusCode < 600,
			fmt.Errorf("bridge event stream returned HTTP %d", resp.StatusCode)
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != "text/event-stream" {
		return false, errors.New("bridge event stream did not return text/event-stream")
	}
	if err := status(EventStatus{Connected: true, Message: "Listening for Hue events. Press Ctrl-C to stop."}); err != nil {
		return false, err
	}
	return readEvents(resp.Body, lastID, handle)
}

func readEvents(r io.Reader, lastID *string, handle func(Event) error) (bool, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), maxEventBytes+2)
	scanner.Split(eventLines)
	eventID, eventType := *lastID, "message"
	var data strings.Builder
	hasData, first := false, true
	size := 0
	for scanner.Scan() {
		line := scanner.Text()
		if first {
			line = strings.TrimPrefix(line, "\ufeff")
			first = false
		}
		if line == "" {
			if hasData {
				payload := []byte(data.String())
				var envelopes []Resource
				if json.Unmarshal(payload, &envelopes) != nil || envelopes == nil {
					return false, errors.New("invalid Hue event JSON; expected an array of event objects")
				}
				for _, envelope := range envelopes {
					if envelope == nil {
						return false, errors.New("invalid Hue event JSON; expected an array of event objects")
					}
				}
				if err := handle(Event{ID: eventID, Event: eventType, Data: payload}); err != nil {
					return false, err
				}
			}
			*lastID = eventID
			data.Reset()
			hasData, eventType, size = false, "message", 0
			continue
		}
		size += len(line) + 1
		if size > maxEventBytes {
			return false, errors.New("event frame from the Hue bridge exceeds 1 MiB")
		}
		name, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch name {
		case "id":
			if strings.ContainsRune(value, 0) {
				continue // SSE IDs containing NUL are ignored by the protocol.
			}
			for _, ch := range value {
				if ch < 0x20 && ch != '\t' || ch == 0x7f {
					return false, errors.New("invalid SSE event ID")
				}
			}
			eventID = value
		case "event":
			eventType = value
			if eventType == "" {
				eventType = "message"
			}
		case "data":
			if hasData {
				data.WriteByte('\n')
			}
			data.WriteString(value)
			hasData = true
		}
	}
	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		return false, errors.New("event frame from the Hue bridge exceeds 1 MiB")
	}
	if scanner.Err() != nil {
		return true, errors.New("bridge event stream read failed")
	}
	// An unterminated frame is not dispatched or acknowledged; reconnect from
	// the last complete frame rather than silently accepting a truncated event.
	return true, errors.New("bridge event stream closed")
}

func eventLines(data []byte, atEOF bool) (int, []byte, error) {
	for i, ch := range data {
		switch ch {
		case '\n':
			return i + 1, data[:i], nil
		case '\r':
			if i+1 == len(data) && !atEOF {
				return 0, nil, nil
			}
			advance := i + 1
			if advance < len(data) && data[advance] == '\n' {
				advance++
			}
			return advance, data[:i], nil
		}
	}
	if atEOF && len(data) != 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}
