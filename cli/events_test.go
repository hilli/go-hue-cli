package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hilli/go-hue-cli/hue"
)

type eventOutput struct {
	bytes.Buffer
	cancel context.CancelFunc
	lines  int
}

func (w *eventOutput) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	w.lines -= bytes.Count(p, []byte{'\n'})
	if w.lines <= 0 {
		w.cancel()
	}
	return n, err
}

func (w *eventOutput) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func TestEventJSONRecordsPreserveCompleteHuePayloads(t *testing.T) {
	payload := fmt.Sprintf(`[{"id":"envelope","creationtime":"2026-12-09T15:00:00Z","type":"update",`+
		`"data":[{"id":%q,"type":"light","dimming":{"brightness":0},"future":{"precise":9007199254740993}}]},`+
		`{"type":"future_event","unknown":[null,false,{"x":"a\nb"}]}]`, testID)
	for _, args := range [][]string{{"events", "--json"}, {"--json", "events"}, {"agent", "events", "--json=false"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var requests atomic.Int32
			installBridge(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != "GET" || r.URL.Path != "/eventstream/clip/v2" {
					t.Errorf("JSON mode performed a non-stream request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "id: cursor\nevent: future-sse-type\ndata: %s\n\n", payload)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			out := &eventOutput{cancel: cancel, lines: 1}
			var stderr bytes.Buffer
			err := Execute(ctx, args, out, &stderr)
			if err != nil || requests.Load() != 1 || bytes.Count(out.Bytes(), []byte{'\n'}) != 1 {
				t.Fatalf("stream: error=%v, requests=%d, output=%s", err, requests.Load(), out.String())
			}
			var record map[string]json.RawMessage
			if json.Unmarshal(out.Bytes(), &record) != nil || len(record) != 3 ||
				string(record["sse_id"]) != `"cursor"` || string(record["sse_event"]) != `"future-sse-type"` {
				t.Fatalf("incorrect JSONL shape: %s", out.String())
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, []byte(payload)); err != nil || string(record["data"]) != compact.String() {
				t.Fatalf("Hue data lost fields, batch boundaries or precision: %s", out.String())
			}
			if !strings.Contains(stderr.String(), "Listening") || strings.Contains(out.String()+stderr.String(), testKey) {
				t.Fatalf("missing diagnostics or leaked key: %s", stderr.String())
			}
		})
	}
}

func TestHumanEventsUseCachedNamesAndOnlyReportedChanges(t *testing.T) {
	snapshot := fmt.Sprintf(`[
		{"id":%q,"type":"room","metadata":{"name":"Office"},"children":[{"rid":%q,"rtype":"device"},{"rid":%q,"rtype":"device"}]},
		{"id":%q,"type":"zone","metadata":{"name":"Upstairs"},"children":[{"rid":%q,"rtype":"device"}]},
		{"id":%q,"type":"device","metadata":{"name":"Desk device"}},
		{"id":%q,"type":"device","metadata":{"name":"Hallway"}},
		{"id":%q,"type":"light","metadata":{"name":"Desk","archetype":"classic_bulb"},"owner":{"rid":%q,"rtype":"device"},"on":{"on":true},"dimming":{"brightness":55}},
		{"id":%q,"type":"grouped_light","owner":{"rid":%q,"rtype":"room"}},
		{"id":%q,"type":"scene","metadata":{"name":"Relax"},"group":{"rid":%q,"rtype":"zone"}},
		{"id":%q,"type":"motion_area_configuration","name":"Hallway","group":{"rid":%q,"rtype":"room"},"enabled":false},
		{"id":%q,"type":"motion","owner":{"rid":%q,"rtype":"device"}},
		{"id":%q,"type":"convenience_area_motion","owner":{"rid":%q,"rtype":"motion_area_configuration"}},
		{"id":%q,"type":"button","owner":{"rid":%q,"rtype":"device"},"metadata":{"control_id":1}},
		{"id":%q,"type":"temperature","owner":{"rid":%q,"rtype":"device"}},
		{"id":%q,"type":"bridge_home"},
		{"id":%q,"type":"grouped_motion","owner":{"rid":%q,"rtype":"room"}},
		{"id":%q,"type":"grouped_motion","owner":{"rid":%q,"rtype":"bridge_home"}}]`,
		roomID, deviceID, otherDeviceID, zoneID, deviceID, deviceID, otherDeviceID, testID, deviceID,
		secondID, roomID, thirdID, zoneID, fourthID, roomID, secondID, otherDeviceID,
		thirdID, fourthID, fourthID, otherDeviceID, thirdID, otherDeviceID,
		officeID, testID, roomID, secondID, officeID)
	frames := []string{
		fmt.Sprintf(`[{"type":"update","creationtime":"2026-12-09T15:00:00Z","data":[
			{"id":%q,"type":"light","on":{"on":false},"owner":{"rid":%q,"rtype":"device"},"service_id":0},
			{"id":%q,"type":"grouped_light","on":{"on":true},"dimming":{"brightness":0}},
			{"id":%q,"type":"scene","status":{"active":"static"}},
			{"id":%q,"type":"motion_area_configuration","enabled":true},
			{"id":%q,"type":"motion","motion":{"motion_report":{"motion":false}}},
			{"id":%q,"type":"button","button":{"button_report":{"event":"short_release"}}},
			{"id":%q,"type":"temperature","temperature":{"temperature_valid":false,"temperature":22}},
			{"id":%q,"type":"grouped_motion","motion":{"motion":false},"owner":{"rid":%q,"rtype":"room"}},
			{"id":%q,"type":"grouped_motion","motion":{"motion":false},"owner":{"rid":%q,"rtype":"bridge_home"}}]}]`,
			testID, deviceID, secondID, thirdID, fourthID, secondID, fourthID, thirdID, testID, roomID, secondID, officeID),
		fmt.Sprintf(`[{"type":"update","data":[
			{"id":%q,"type":"room","metadata":{"name":"Study"}},
			{"id":%q,"type":"light","metadata":{"archetype":"table_lamp"},"dimming":{"brightness":42}},
			{"id":%q,"type":"motion","motion":{"motion_report":{"motion":true}}},
			{"id":%q,"type":"convenience_area_motion","motion":{"motion":true}}]}]`,
			roomID, testID, secondID, thirdID),
		fmt.Sprintf(`[{"type":"add","data":[{"id":%q,"type":"light","metadata":{"name":"Window"},"owner":{"rid":%q,"rtype":"device"}}]}]`, fourthID, deviceID),
		fmt.Sprintf(`[{"type":"delete","data":[{"id":%q,"type":"light"}]}]`, fourthID),
		fmt.Sprintf(`[{"type":"update","data":[{"id":%q,"type":"light","dimming":{"brightness":12}}]}]`, fourthID),
		fmt.Sprintf(`[{"type":"future_operation","data":[{"id":%q,"type":"light","future_field":{"rid":%q}}]}]`, testID, fourthID),
	}
	var snapshots, streams atomic.Int32
	installBridge(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("listener attempted %s", r.Method)
		}
		switch r.URL.Path {
		case "/clip/v2/resource":
			snapshots.Add(1)
			fmt.Fprintf(w, `{"errors":[],"data":%s}`, snapshot)
		case "/eventstream/clip/v2":
			streams.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			for _, frame := range frames {
				for _, line := range strings.Split(frame, "\n") {
					fmt.Fprintf(w, "data: %s\r\n", line)
				}
				fmt.Fprint(w, "\r\n")
				w.(http.Flusher).Flush()
			}
			<-r.Context().Done()
		default:
			t.Errorf("unexpected event lookup: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out := &eventOutput{cancel: cancel, lines: 17}
	var stderr bytes.Buffer
	err := Execute(ctx, []string{"events", "--bridge", testBridgeID}, out, &stderr)
	if err != nil || snapshots.Load() != 1 || streams.Load() != 1 {
		t.Fatalf("stream: %v, snapshots=%d, streams=%d\n%s", err, snapshots.Load(), streams.Load(), out.String())
	}
	assertHumanOutput(t, out.String(),
		"2026-12-09T15:00:00Z  Light Desk in Office: off\n",
		"Lights Office: on, brightness 0%",
		"Scene Relax in Upstairs: scene active",
		"Motion zone Hallway in Office: enabled",
		"Motion sensor Hallway in Office: no motion",
		"Button Hallway #1 in Office: short release",
		"Temperature sensor Hallway in Office: temperature unavailable",
		"Grouped motion Office: no motion",
		"Grouped motion Home: no motion",
		"Light Desk in Study: brightness 42%, metadata changed",
		"Motion sensor Hallway in Study: motion detected",
		"Area motion Hallway in Study: motion detected",
		"Light Window in Study: removed",
		"Light (unnamed): brightness 12%",
		"Light Desk in Study: future operation event, future field changed")
	if strings.Contains(out.String(), "55%") || strings.Contains(out.String(), "22 C") ||
		strings.Contains(out.String(), "owner changed") || strings.Contains(out.String(), "service id changed") {
		t.Fatalf("invented a change or used an invalid sensor value: %s", out.String())
	}
}

func TestHumanEventsRefreshContextOnlyOnConnection(t *testing.T) {
	var snapshots, streams atomic.Int32
	installBridge(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/clip/v2/resource":
			name := "Office"
			if snapshots.Add(1) > 1 {
				name = "Study"
			}
			fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":"room","metadata":{"name":%q}},`+
				`{"id":%q,"type":"grouped_light","owner":{"rid":%q,"rtype":"room"}}]}`, roomID, name, testID, roomID)
		case "/eventstream/clip/v2":
			attempt := streams.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "id: %d\ndata: [{\"type\":\"update\",\"data\":[{\"id\":%q,\"type\":\"grouped_light\",\"on\":{\"on\":false}}]}]\n\n", attempt, testID)
			w.(http.Flusher).Flush()
			if attempt > 1 {
				<-r.Context().Done()
			}
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out := &eventOutput{cancel: cancel, lines: 2}
	var stderr bytes.Buffer
	if err := Execute(ctx, []string{"events"}, out, &stderr); err != nil {
		t.Fatal(err)
	}
	if out.String() != "Lights Office: off\nLights Study: off\n" || snapshots.Load() != 2 || streams.Load() != 2 ||
		!strings.Contains(stderr.String(), "reconnecting") {
		t.Fatalf("reconnect context: %q, snapshots=%d, streams=%d, stderr=%q", out.String(), snapshots.Load(), streams.Load(), stderr.String())
	}
}

func TestEventFailuresAndCancellation(t *testing.T) {
	t.Run("context lookup fails visibly", func(t *testing.T) {
		installBridge(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/clip/v2/resource" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		})
		out, _, err := call(t, "events")
		if err == nil || !strings.Contains(err.Error(), "load event names") || out != "" {
			t.Fatalf("lookup failure: %q, %v", out, err)
		}
	})
	for _, target := range []string{"stdout", "stderr"} {
		t.Run(target+" failure stops", func(t *testing.T) {
			installBridge(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: []\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var stdout, stderr io.Writer = io.Discard, io.Discard
			if target == "stdout" {
				stdout = failingWriter{}
			} else {
				stderr = failingWriter{}
			}
			err := Execute(ctx, []string{"agent", "events"}, stdout, stderr)
			if err == nil || ctx.Err() != nil {
				t.Fatalf("writer failure was ignored or retried: %v", err)
			}
		})
	}
	t.Run("cancel before connection", func(t *testing.T) {
		installBridge(t, func(_ http.ResponseWriter, _ *http.Request) { t.Error("cancelled listener made a request") })
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := Execute(ctx, []string{"agent", "events"}, io.Discard, io.Discard); err != nil {
			t.Fatalf("user cancellation is not a failure: %v", err)
		}
	})
	t.Run("reject positional arguments", func(t *testing.T) {
		testHome(t)
		for _, args := range [][]string{{"events", "extra"}, {"agent", "events", "extra"}} {
			out, _, err := call(t, args...)
			if err == nil || out != "" {
				t.Fatalf("accepted extra arguments: %q, %v", out, err)
			}
		}
	})
	t.Run("human names are terminal safe", func(t *testing.T) {
		cache := eventCache{}
		var out bytes.Buffer
		payload := fmt.Sprintf(`[{"type":"add","data":[{"id":%q,"type":"light","metadata":{"name":"K\u00f8kken\n\u001b[31m"},"on":{"on":false}}]}]`, testID)
		if err := cache.write(&out, hue.Event{Data: json.RawMessage(payload)}); err != nil {
			t.Fatal(err)
		}
		if strings.ContainsRune(out.String(), '\x1b') || strings.Count(out.String(), "\n") != 1 || !strings.Contains(out.String(), "K\u00f8kken") {
			t.Fatalf("unsafe or corrupted name: %q", out.String())
		}
	})
}
