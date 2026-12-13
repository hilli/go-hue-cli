package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hilli/go-hue-cli/hue"
)

var uuidOutput = regexp.MustCompile(`(?i)[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}`)

func TestHumanResourceOutput(t *testing.T) {
	tests := []struct {
		args []string
		want []string
	}{
		{[]string{"lights", "list"}, []string{"LIGHT", "ROOM", "STATE", "BRIGHTNESS", "Entre skohylde", "49.8%", "Desk", "Stue", "Office", "0%"}},
		{[]string{"lights", "get", "Bad dør"}, []string{"Bad dør", "off", "BRIGHTNESS  -"}},
		{[]string{"lights", "get", "Stue/Desk"}, []string{"Desk", "Stue (room)", "off", "0%"}},
		{[]string{"rooms", "list"}, []string{"Stue", "Office", "off", "on", "85%"}},
		{[]string{"rooms", "get", "Stue"}, []string{"Stue", "off", "0%", "MEMBERS"}},
		{[]string{"zones", "list"}, []string{"Køkken", "on", "49.8%"}},
		{[]string{"zones", "get", "Køkken"}, []string{"Køkken", "on", "49.8%", "MEMBERS"}},
		{[]string{"scenes", "list"}, []string{"SCENE", "ROOM / ZONE", "STATUS", "Relax", "Stue (room)", "Køkken (zone)", "Read", "inactive", "dynamic"}},
		{[]string{"scenes", "get", "Stue/Relax"}, []string{"Relax", "Stue (room)", "inactive", "LIGHTS", "1"}},
		{[]string{"scenes", "get", "Køkken/Relax"}, []string{"Relax", "Køkken (zone)", "active"}},
		{[]string{"motion-zones", "list"}, []string{"Hallway", "Stue (room)", "disabled", "healthy"}},
		{[]string{"motion-zones", "get", "Hallway"}, []string{"Hallway", "Stue (room)", "disabled", "healthy", "PARTICIPANTS"}},
		{[]string{"entertainment-areas", "list"}, []string{"ENTERTAINMENT AREA", "TYPE", "STATUS", "TV area", "screen", "active", "Desk", "3D space", "inactive"}},
		{[]string{"entertainment-areas", "get", "tv AREA"}, []string{"TV area", "screen", "active", "LIGHTS", "2", "CHANNELS"}},
		{[]string{"groups", "list"}, []string{"GROUP", "TYPE", "Stue", "room", "off", "Køkken", "zone", "49.8%"}},
		{[]string{"groups", "get", "Office"}, []string{"GROUP", "Office", "TYPE", "room", "on", "85%"}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var puts atomic.Int32
			var paths []string
			namedBridge(t, &puts, &paths)
			out, _, err := call(t, tt.args...)
			if err != nil || puts.Load() != 0 {
				t.Fatalf("read: %s, %v", out, err)
			}
			assertHumanOutput(t, out, tt.want...)
			if tt.args[0] == "scenes" && tt.args[1] == "list" {
				for _, line := range strings.Split(out, "\n") {
					if strings.HasPrefix(line, "Relax") && !strings.Contains(line, "(room)") && !strings.Contains(line, "(zone)") {
						t.Fatalf("scene row missing location: %s", line)
					}
				}
			}
		})
	}
}

func TestHumanWriteConfirmations(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"lights", "set", testID, "--off"}, "Accepted: Entre skohylde - off.\n"},
		{[]string{"lights", "set", "Stue/Desk", "--on", "--brightness", "42"}, "Accepted: Desk in Stue - on, brightness 42%.\n"},
		{[]string{"lights", "set", "Entre skohylde", "--brightness", "0"}, "Accepted: Entre skohylde - brightness 0%.\n"},
		{[]string{"rooms", "set", "Stue", "--off"}, "Accepted: Stue - off.\n"},
		{[]string{"zones", "set", "Køkken", "--brightness", "100"}, "Accepted: Køkken - brightness 100%.\n"},
		{[]string{"scenes", "activate", secondID}, "Accepted: Relax in Køkken - activate scene.\n"},
		{[]string{"motion-zones", "enable", "Hallway"}, "Accepted: Hallway in Stue - enable.\n"},
		{[]string{"motion-zones", "disable", "Hallway"}, "Accepted: Hallway in Stue - disable.\n"},
		{[]string{"entertainment-areas", "stop", "TV area"}, "Accepted: TV area - stop streaming.\n"},
		{[]string{"groups", "set", "Stue", "--off"}, "Accepted: Stue (room) - off.\n"},
		{[]string{"groups", "set", thirdID, "--brightness", "20"}, "Accepted: Køkken (zone) - brightness 20%.\n"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var puts atomic.Int32
			var paths []string
			namedBridge(t, &puts, &paths)
			out, _, err := call(t, tt.args...)
			if err != nil || out != tt.want || puts.Load() != 1 {
				t.Fatalf("write: %q, %v (puts %d)", out, err, puts.Load())
			}
			assertHumanOutput(t, out)
			if !strings.HasPrefix(paths[len(paths)-1], "PUT ") {
				t.Fatal("presentation must not fetch names after a successful write")
			}
		})
	}
}

func TestRawOutputDoesNotGainHumanFields(t *testing.T) {
	var puts atomic.Int32
	var paths []string
	namedBridge(t, &puts, &paths)
	for _, args := range [][]string{{"scenes", "list", "--json"}, {"agent", "scenes", "list"}, {"scenes", "get", testID, "--json"}, {"agent", "scenes", "get", testID}} {
		paths = nil
		out, _, err := call(t, args...)
		if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"group":{"rid":"`+roomID+`","rtype":"room"}`) {
			t.Fatalf("raw response: %s, %v", out, err)
		}
		if len(paths) != 1 || strings.Contains(out, "Stue") || strings.Contains(out, "Aliases") {
			t.Fatalf("raw output did human lookups/enrichment: %s, %v", out, paths)
		}
	}
}

func TestHumanContextFailureDoesNotWrite(t *testing.T) {
	var puts atomic.Int32
	installBridge(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "PUT":
			puts.Add(1)
			fmt.Fprintf(w, `{"errors":[],"data":[{"rid":%q,"rtype":"scene"}]}`, testID)
		case r.URL.Path == "/clip/v2/resource/scene":
			fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":"scene","metadata":{"name":"Relax"},"group":{"rid":%q,"rtype":"room"}}]}`, testID, roomID)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	out, _, err := call(t, "scenes", "activate", testID)
	if err == nil || out != "" || puts.Load() != 0 {
		t.Fatalf("context failure caused a write or success: %q, %v", out, err)
	}
	out, _, err = call(t, "agent", "scenes", "activate", testID)
	if err != nil || puts.Load() != 1 || !strings.Contains(out, `"accepted":true`) {
		t.Fatalf("agent operation unnecessarily depends on human context: %q, %v", out, err)
	}
}

func TestEmptyRoomsAndZonesAreReadableNotWritable(t *testing.T) {
	for _, kind := range []string{"room", "zone"} {
		for _, services := range []string{"[]", "null", ""} {
			t.Run(kind+"/"+services, func(t *testing.T) {
				var puts atomic.Int32
				var paths []string
				data := namedBridge(t, &puts, &paths)
				item := data[kind][0]
				if services == "" {
					delete(item, "services")
				} else {
					item["services"] = json.RawMessage(services)
				}
				data[hue.KindGroupedLight] = []hue.Resource{}
				for _, prefix := range [][]string{nil, {"agent"}} {
					out, _, err := call(t, append(prefix, kind+"s", "get", item.Text("id"))...)
					if err != nil {
						t.Fatalf("empty container unreadable: %v", err)
					}
					if len(prefix) == 0 {
						assertHumanOutput(t, out, "no light service")
					} else if strings.Contains(out, `"grouped_light"`) {
						t.Fatalf("invented state: %s", out)
					}
					out, _, err = call(t, append(prefix, kind+"s", "set", item.Text("id"), "--on")...)
					if err == nil || out != "" || puts.Load() != 0 {
						t.Fatalf("empty container writable: %q, %v", out, err)
					}
				}
			})
		}
	}
}

func TestHumanIDsOnlyWhenNeeded(t *testing.T) {
	var puts atomic.Int32
	var paths []string
	data := namedBridge(t, &puts, &paths)
	data["room"][1]["metadata"] = json.RawMessage(`{"name":"Stue"}`)
	out, _, err := call(t, "rooms", "list")
	if err != nil || !strings.Contains(out, roomID) || !strings.Contains(out, officeID) {
		t.Fatalf("identically named rooms need disambiguation: %q, %v", out, err)
	}
}

func assertHumanOutput(t *testing.T, out string, want ...string) {
	t.Helper()
	if uuidOutput.MatchString(out) || strings.ContainsAny(out, "{}") {
		t.Fatalf("human output leaked UUIDs or raw JSON:\n%s", out)
	}
	for _, text := range want {
		if !strings.Contains(out, text) {
			t.Fatalf("human output missing %q:\n%s", text, out)
		}
	}
}
