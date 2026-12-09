package hue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

const eventTestKey = "do-not-print-the-event-key"

func eventTestBridge(t *testing.T, handler http.HandlerFunc) (*Client, Bridge) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	pin := sha256.Sum256(server.Certificate().Raw)
	b := Bridge{Address: strings.TrimPrefix(server.URL, "https://"), Key: eventTestKey, Fingerprint: hex.EncodeToString(pin[:])}
	client := NewClient(b)
	t.Cleanup(client.Close)
	return client, b
}

func TestEventsResumeCompleteFramesWithoutRequestLifetimeTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var requests atomic.Int32
	client, _ := eventTestBridge(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/eventstream/clip/v2" ||
			r.Header.Get("Accept") != "text/event-stream" || r.Header.Get("hue-application-key") != eventTestKey {
			t.Error("incorrect SSE request or credentials")
		}
		attempt := requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.(http.Flusher).Flush()
		switch attempt {
		case 1:
			if r.Header.Get("Last-Event-ID") != "" {
				t.Error("unexpected initial resume cursor")
			}
			select {
			case <-time.After(60 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, "id: complete\r\nevent: update\r\n: keepalive\r\n"+
				"data: [{\"type\":\"update\",\"data\":[{\"id\":\"light\",\"on\":{\"on\":false}}]},\r\n"+
				"data: {\"type\":\"future\",\"unknown\":{\"precise\":9007199254740993}}]\r\n\r\n")
			w.(http.Flusher).Flush()
			fmt.Fprint(w, "id: incomplete\ndata: [{\"type\":\"update\"")
		case 2:
			if r.Header.Get("Last-Event-ID") != "complete" {
				t.Errorf("resumed from %q, not the last complete frame", r.Header.Get("Last-Event-ID"))
			}
			fmt.Fprint(w, "id:\nevent: future-type\ndata: [{\"type\":\"future\",\"data\":[]}]\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			t.Error("unexpected additional connection")
		}
	})
	client.http.Timeout = 20 * time.Millisecond
	var events []Event
	var statuses []string
	err := client.Events(ctx, func(event Event) error {
		events = append(events, event)
		if len(events) == 2 {
			cancel()
		}
		return nil
	}, func(status EventStatus) error {
		statuses = append(statuses, status.Message)
		return nil
	})
	if !errors.Is(err, context.Canceled) || len(events) != 2 || requests.Load() != 2 {
		t.Fatalf("events=%d, requests=%d, error=%v", len(events), requests.Load(), err)
	}
	if events[0].ID != "complete" || events[0].Event != "update" ||
		!strings.Contains(string(events[0].Data), `"on":false`) ||
		!strings.Contains(string(events[0].Data), "9007199254740993") ||
		events[1].ID != "" || events[1].Event != "future-type" {
		t.Fatalf("lost framing, partial update, precision or ID reset: %+v", events)
	}
	if client.http.Timeout != 20*time.Millisecond {
		t.Fatal("event listener changed the ordinary request timeout")
	}
	if !strings.Contains(strings.Join(statuses, "\n"), "reconnecting in 1s") {
		t.Fatalf("missing reconnect diagnostic: %v", statuses)
	}
}

func TestReadEventsLineEndingsAndCursorSemantics(t *testing.T) {
	input := "\ufeff: hello\rid: cursor\r\r" +
		"data: [{\"type\":\"update\",\rdata: \"data\":[]}]\r\r" +
		"id: bad\x00cursor\nevent: custom\nretry: 1000\ndata: []\n\n" +
		"id\ndata: []\n\n" +
		"data: []\n\n" +
		"id: uncommitted\ndata: []\n"
	lastID := "previous"
	var events []Event
	retry, err := readEvents(iotest.OneByteReader(strings.NewReader(input)), &lastID, func(event Event) error {
		events = append(events, event)
		return nil
	})
	if !retry || err == nil || len(events) != 4 || lastID != "" {
		t.Fatalf("events=%+v, cursor=%q, retry=%v, error=%v", events, lastID, retry, err)
	}
	for i, want := range []string{"cursor", "cursor", "", ""} {
		if events[i].ID != want {
			t.Errorf("event %d cursor = %q, want %q", i, events[i].ID, want)
		}
	}
	if events[1].Event != "custom" || events[2].Event != "message" {
		t.Fatal("SSE event type did not reset between frames")
	}
}

func TestEventsPermanentErrorsAreVisibleAndDoNotRetry(t *testing.T) {
	tests := []struct {
		name, contentType, body, want string
		status                        int
	}{
		{"unauthorized", "", eventTestKey, "authorization failed", 401},
		{"forbidden", "", eventTestKey, "authorization failed", 403},
		{"unsupported", "", eventTestKey, "unsupported", 404},
		{"redirect", "", eventTestKey, "redirects", 302},
		{"wrong-media-type", "application/json", "[]", "text/event-stream", 200},
		{"invalid-json", "text/event-stream", "data: " + eventTestKey + "\n\n", "invalid Hue event JSON", 200},
		{"not-array", "text/event-stream", "data: {}\n\n", "array of event objects", 200},
		{"null-event", "text/event-stream", "data: [null]\n\n", "array of event objects", 200},
		{"huge-line", "text/event-stream", "data: " + strings.Repeat("x", maxEventBytes+1) + "\n\n", "exceeds 1 MiB", 200},
		{"huge-frame", "text/event-stream", strings.Repeat("data: "+strings.Repeat("x", 1024)+"\n", 1024) + "\n", "exceeds 1 MiB", 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client, _ := eventTestBridge(t, func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", tt.contentType)
				w.Header().Set("Location", "https://127.0.0.1:1/must-not-follow")
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			called := false
			err := client.Events(ctx, func(Event) error {
				called = true
				return nil
			}, func(EventStatus) error { return nil })
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), eventTestKey) ||
				called || requests.Load() != 1 {
				t.Fatalf("error=%v, events=%v, requests=%d", err, called, requests.Load())
			}
		})
	}
}

func TestEventsRequirePinnedCertificate(t *testing.T) {
	var requests atomic.Int32
	_, bridge := eventTestBridge(t, func(_ http.ResponseWriter, _ *http.Request) { requests.Add(1) })
	for _, pin := range []string{"", strings.Repeat("0", 64)} {
		bridge.Fingerprint = pin
		client := NewClient(bridge)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := client.Events(ctx, func(Event) error { t.Error("received untrusted event"); return nil },
			func(EventStatus) error { t.Error("retried a pin failure"); return nil })
		cancel()
		client.Close()
		if err == nil || !strings.Contains(err.Error(), "certificate pin") || requests.Load() != 0 {
			t.Fatalf("pin accepted or failure hidden: %v, requests=%d", err, requests.Load())
		}
	}
}

func TestEventsCancelDuringIdleReadAndBackoff(t *testing.T) {
	for _, statusCode := range []int{200, 429, 503} {
		t.Run(fmt.Sprint(statusCode), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var requests atomic.Int32
			client, _ := eventTestBridge(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(statusCode)
				w.(http.Flusher).Flush()
				if statusCode == 200 {
					<-r.Context().Done()
				} else {
					fmt.Fprint(w, eventTestKey)
				}
			})
			var diagnostic string
			err := client.Events(ctx, func(Event) error { t.Error("unexpected event"); return nil },
				func(status EventStatus) error {
					diagnostic = status.Message
					cancel()
					return nil
				})
			if !errors.Is(err, context.Canceled) || requests.Load() != 1 || strings.Contains(diagnostic, eventTestKey) {
				t.Fatalf("cancellation: %v, requests=%d, status=%s", err, requests.Load(), diagnostic)
			}
			if statusCode != 200 && !strings.Contains(diagnostic, fmt.Sprintf("HTTP %d", statusCode)) {
				t.Fatalf("transient error hidden: %q", diagnostic)
			}
		})
	}
}

func TestEventsHandlerFailureDoesNotAcknowledgeOrReconnect(t *testing.T) {
	lastID := "previous"
	retry, err := readEvents(strings.NewReader("id: new\ndata: []\n\n"), &lastID, func(Event) error {
		return io.ErrClosedPipe
	})
	if retry || !errors.Is(err, io.ErrClosedPipe) || lastID != "previous" {
		t.Fatalf("handler failure: retry=%v, error=%v, cursor=%q", retry, err, lastID)
	}
	retry, err = readEvents(iotest.ErrReader(errors.New(eventTestKey)), &lastID, func(Event) error { return nil })
	if !retry || err == nil || strings.Contains(err.Error(), eventTestKey) {
		t.Fatalf("unsafe or hidden read error: %v", err)
	}
}
