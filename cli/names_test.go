package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hilli/go-hue-cli/hue"
)

const (
	thirdID       = "33333333-3333-4333-8333-333333333333"
	fourthID      = "44444444-4444-4444-8444-444444444444"
	roomID        = "55555555-5555-4555-8555-555555555555"
	zoneID        = "66666666-6666-4666-8666-666666666666"
	officeID      = "77777777-7777-4777-8777-777777777777"
	deviceID      = "88888888-8888-4888-8888-888888888888"
	otherDeviceID = "99999999-9999-4999-8999-999999999999"
)

// namedBridge serves lights and scenes with duplicate, spaced and non-ASCII
// names, and counts writes.
func namedBridge(t *testing.T, puts *atomic.Int32, paths *[]string) map[string][]hue.Resource {
	t.Helper()
	return namedBridgeWith(t, puts, paths, nil)
}

// namedBridgeWith lets onPut inspect a write and answer it instead, by
// returning true.
func namedBridgeWith(t *testing.T, puts *atomic.Int32, paths *[]string, onPut func(http.ResponseWriter, *http.Request) bool) map[string][]hue.Resource {
	t.Helper()
	fixtures := map[string]string{
		"light": fmt.Sprintf(`[
			{"id":%q,"type":"light","metadata":{"name":"Entre skohylde"},"on":{"on":true},"dimming":{"brightness":49.8}},
			{"id":%q,"type":"light","metadata":{"name":"Bad dør"},"on":{"on":false}},
			{"id":%q,"type":"light","metadata":{"name":"Desk"},"owner":{"rid":%q,"rtype":"device"},"on":{"on":false},"dimming":{"brightness":0}},
			{"id":%q,"type":"light","metadata":{"name":"desk"},"owner":{"rid":%q,"rtype":"device"},"on":{"on":true},"dimming":{"brightness":85}}]`,
			testID, secondID, thirdID, deviceID, fourthID, otherDeviceID),
		"scene": fmt.Sprintf(`[
			{"id":%q,"type":"scene","metadata":{"name":"Relax"},"group":{"rid":%q,"rtype":"room"},"status":{"active":"inactive"},"actions":[{"target":{"rid":%q,"rtype":"light"}}]},
			{"id":%q,"type":"scene","metadata":{"name":"Relax"},"group":{"rid":%q,"rtype":"zone"},"status":{"active":"static"},"actions":[]},
			{"id":%q,"type":"scene","metadata":{"name":"Read"},"group":{"rid":%q,"rtype":"room"},"status":{"active":"dynamic_palette"},"actions":[]}]`,
			testID, roomID, thirdID, secondID, zoneID, thirdID, roomID),
		"room": fmt.Sprintf(`[
			{"id":%q,"type":"room","metadata":{"name":"Stue"},"children":[{"rid":%q,"rtype":"device"}],"services":[{"rid":%q,"rtype":"grouped_light"}]},
			{"id":%q,"type":"room","metadata":{"name":"Office"},"children":[{"rid":%q,"rtype":"device"}],"services":[{"rid":%q,"rtype":"grouped_light"}]}]`,
			roomID, deviceID, testID, officeID, otherDeviceID, secondID),
		"zone": fmt.Sprintf(`[{"id":%q,"type":"zone","metadata":{"name":"Køkken"},"children":[{"rid":%q,"rtype":"device"}],"services":[{"rid":%q,"rtype":"grouped_light"}]}]`,
			zoneID, deviceID, thirdID),
		"grouped_light": fmt.Sprintf(`[
			{"id":%q,"type":"grouped_light","owner":{"rid":%q,"rtype":"room"},"on":{"on":false},"dimming":{"brightness":0}},
			{"id":%q,"type":"grouped_light","owner":{"rid":%q,"rtype":"room"},"on":{"on":true},"dimming":{"brightness":85}},
			{"id":%q,"type":"grouped_light","owner":{"rid":%q,"rtype":"zone"},"on":{"on":true},"dimming":{"brightness":49.8}}]`,
			testID, roomID, secondID, officeID, thirdID, zoneID),
		"motion_area_configuration": fmt.Sprintf(`[{"id":%q,"type":"motion_area_configuration","name":"Hallway","enabled":false,"group":{"rid":%q,"rtype":"room"},"participants":[{"resource":{"rid":%q,"rtype":"device"}}],"health":"healthy"}]`,
			testID, roomID, deviceID),
		"entertainment_configuration": fmt.Sprintf(`[
			{"id":%q,"type":"entertainment_configuration","metadata":{"name":"TV area"},"configuration_type":"screen","status":"active","active_streamer":{"rid":%q,"rtype":"auth_v1"},"light_services":[{"rid":%q,"rtype":"light"},{"rid":%q,"rtype":"light"}],"channels":[{"channel_id":0},{"channel_id":1}]},
			{"id":%q,"type":"entertainment_configuration","metadata":{"name":"Desk"},"configuration_type":"3dspace","status":"inactive","light_services":[],"channels":[]}]`,
			testID, fourthID, testID, secondID, secondID),
	}
	data := make(map[string][]hue.Resource)
	for kind, raw := range fixtures {
		var items []hue.Resource
		if err := json.Unmarshal([]byte(raw), &items); err != nil {
			t.Fatal(err)
		}
		data[kind] = items
	}
	installBridge(t, func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.Method+" "+r.URL.Path)
		parts := strings.Split(r.URL.Path, "/")
		if r.Method == "PUT" {
			puts.Add(1)
			if onPut != nil && onPut(w, r) {
				return
			}
			fmt.Fprintf(w, `{"errors":[],"data":[{"rid":%q,"rtype":%q}]}`, parts[5], parts[4])
			return
		}
		if r.Method != "GET" || len(parts) < 5 || data[parts[4]] == nil {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		items := data[parts[4]]
		if len(parts) == 6 {
			items = []hue.Resource{}
			for _, item := range data[parts[4]] {
				if item.Text("id") == parts[5] {
					items = append(items, item)
				}
			}
		}
		respond(t, w, map[string]any{"errors": []any{}, "data": items})
	})
	return data
}

func TestHumanCommandsResolveNames(t *testing.T) {
	tests := []struct {
		args []string
		put  string
	}{
		{[]string{"lights", "set", "Entre skohylde", "--off"}, "/clip/v2/resource/light/" + testID},
		{[]string{"lights", "set", "bad DØR", "--brightness", "10"}, "/clip/v2/resource/light/" + secondID},
		{[]string{"lights", "set", "desk", "--on"}, "/clip/v2/resource/light/" + fourthID},
		{[]string{"lights", "set", strings.ToUpper(thirdID), "--on"}, "/clip/v2/resource/light/" + thirdID},
		{[]string{"scenes", "activate", "Read"}, "/clip/v2/resource/scene/" + thirdID},
		{[]string{"scenes", "activate", "køkken/relax"}, "/clip/v2/resource/scene/" + secondID},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var puts atomic.Int32
			var paths []string
			namedBridge(t, &puts, &paths)
			out, _, err := call(t, append(tt.args, "--json")...)
			if err != nil || !strings.Contains(out, `"accepted":true`) || puts.Load() != 1 || paths[len(paths)-1] != "PUT "+tt.put {
				t.Fatalf("resolve: %s, %v, %v", out, err, paths)
			}
		})
	}
	t.Run("get", func(t *testing.T) {
		var puts atomic.Int32
		var paths []string
		namedBridge(t, &puts, &paths)
		out, _, err := call(t, "lights", "get", "Entre skohylde")
		if err != nil || !strings.Contains(out, "Entre skohylde") || strings.Contains(out, testID) || puts.Load() != 0 {
			t.Fatalf("get by name: %s, %v", out, err)
		}
	})
}

func TestAmbiguousOrUnknownNamesNeverWrite(t *testing.T) {
	tests := []struct {
		args []string
		want []string
	}{
		{[]string{"lights", "set", "DESK", "--on"}, []string{"ambiguous", "nothing was changed", "Stue/Desk", "Office/desk"}},
		{[]string{"scenes", "activate", "relax"}, []string{"ambiguous", "ROOM/NAME", "Stue/Relax", "Køkken/Relax"}},
		{[]string{"lights", "set", "Nope", "--on"}, []string{`no light named "Nope"`}},
		{[]string{"lights", "set", "../secrets", "--on"}, []string{"no light named"}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var puts atomic.Int32
			var paths []string
			namedBridge(t, &puts, &paths)
			out, _, err := call(t, tt.args...)
			if err == nil || out != "" || puts.Load() != 0 {
				t.Fatalf("accepted: %s, %v", out, err)
			}
			if strings.Contains(err.Error(), testID) || strings.Contains(err.Error(), thirdID) {
				t.Fatalf("ambiguity should use the available human context: %v", err)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q lacks %q", err, want)
				}
			}
			for _, path := range paths {
				if strings.Contains(path, "secrets") || strings.Contains(path, "Nope") {
					t.Fatalf("name reached a URL: %s", path)
				}
			}
		})
	}
}

func TestCompletionIsReadOnly(t *testing.T) {
	tests := []struct {
		args    []string
		want    []string
		without []string
	}{
		{[]string{"lights", "get", "entre sk"}, []string{"entre skohylde\tlight"}, []string{"Bad dør"}},
		{[]string{"lights", "get", "Bad d"}, []string{"Bad dør\tlight"}, []string{"Entre"}},
		{[]string{"lights", "set", ""}, []string{"Entre skohylde\tlight", "Bad dør\tlight", "Stue/Desk\tStue", "Office/desk\tOffice"}, []string{"Desk\t", thirdID}},
		{[]string{"lights", "get", "3333"}, []string{thirdID + "\tStue/Desk"}, []string{"Entre"}},
		{[]string{"scenes", "activate", ""}, []string{"Stue/Relax\tStue", "Køkken/Relax\tKøkken", "Read\tStue", "Stue/Read\tStue"}, []string{"Relax\t", testID}},
		{[]string{"scenes", "activate", "stue/re"}, []string{"stue/relax\tStue", "stue/read\tStue"}, nil},
		{[]string{"scenes", "activate", "KØKKEN/"}, []string{"KØKKEN/Relax\tKøkken"}, nil},
		{[]string{"agent", "lights", "get", ""}, []string{testID + "\tEntre skohylde", fourthID + "\tOffice/desk"}, []string{"Entre skohylde\t"}},
		{[]string{"agent", "lights", "get", "Entre"}, nil, []string{"Entre skohylde"}},
		{[]string{"lights", "set", "Entre skohylde", ""}, []string{"Bad dør\tlight", "Stue/Desk\tStue"}, []string{"Entre skohylde\t"}},
		{[]string{"lights", "set", "--on", ""}, []string{"Bad dør\tlight", "Entre skohylde\tlight"}, []string{"true", "false"}},
		{[]string{"lights", "get", "Stue/Desk", "bad dør", "Off"}, []string{"Office/desk\tOffice"}, []string{"Stue/Desk", "Bad dør"}},
		{[]string{"agent", "lights", "set", strings.ToUpper(testID), ""}, []string{secondID + "\tBad dør"}, []string{testID}},
		{[]string{"groups", "set", "Stue", ""}, []string{"Office\troom", "zone/Køkken\tzone"}, []string{"Stue\t", "room/Stue"}},
		{[]string{"scenes", "activate", "Read", ""}, nil, []string{"Stue/", "Read", "Køkken"}},
		{[]string{"motion-zones", "enable", "Hallway", ""}, nil, []string{"Hallway"}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var puts atomic.Int32
			var paths []string
			namedBridge(t, &puts, &paths)
			out, _, err := call(t, append([]string{"__complete"}, tt.args...)...)
			if err != nil || puts.Load() != 0 {
				t.Fatalf("completion: %v", err)
			}
			for _, want := range tt.want {
				if !strings.Contains("\n"+out, "\n"+want+"\n") {
					t.Fatalf("completion %q lacks %q", out, want)
				}
			}
			// Unwanted entries are checked as line prefixes.
			for _, unwanted := range tt.without {
				if strings.Contains("\n"+out, "\n"+unwanted) {
					t.Fatalf("completion %q includes %q", out, unwanted)
				}
			}
		})
	}
	t.Run("bridge-and-scripts", func(t *testing.T) {
		var count atomic.Int32
		installBridge(t, func(http.ResponseWriter, *http.Request) { count.Add(1) })
		out, _, err := call(t, "__complete", "--bridge", "")
		if err != nil || !strings.Contains(out, testBridgeID) {
			t.Fatalf("bridge completion: %q, %v", out, err)
		}
		for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
			out, _, err = call(t, "completion", shell)
			if err != nil || !strings.Contains(out, "hue-cli") {
				t.Fatalf("%s completion missing: %v", shell, err)
			}
		}
		if count.Load() != 0 {
			t.Fatal("bridge or script completion contacted the bridge")
		}
	})
}

// TestGroupOwnerNames covers grouped lights named after their owners, a room
// and zone sharing a name, the bridge-wide group and an unresolved owner.
func TestGroupOwnerNames(t *testing.T) {
	const (
		stueZoneID  = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		stueZoneGrp = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		homeGrp     = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
		orphanGrp   = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
		missingRoom = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	)
	setup := func(t *testing.T) (*atomic.Int32, *[]string) {
		var puts atomic.Int32
		var paths []string
		data := namedBridge(t, &puts, &paths)
		extra := map[string]string{
			"zone":          fmt.Sprintf(`{"id":%q,"type":"zone","metadata":{"name":"Stue"},"children":[],"services":[{"rid":%q,"rtype":"grouped_light"}]}`, stueZoneID, stueZoneGrp),
			"grouped_light": fmt.Sprintf(`{"id":%q,"type":"grouped_light","owner":{"rid":%q,"rtype":"zone"},"on":{"on":true},"dimming":{"brightness":10}}`, stueZoneGrp, stueZoneID),
		}
		for kind, raw := range extra {
			var item hue.Resource
			if err := json.Unmarshal([]byte(raw), &item); err != nil {
				t.Fatal(err)
			}
			data[kind] = append(data[kind], item)
		}
		for _, raw := range []string{
			fmt.Sprintf(`{"id":%q,"type":"grouped_light","owner":{"rid":%q,"rtype":"bridge_home"},"on":{"on":true},"dimming":{"brightness":60}}`, homeGrp, roomID),
			fmt.Sprintf(`{"id":%q,"type":"grouped_light","owner":{"rid":%q,"rtype":"room"},"on":{"on":false}}`, orphanGrp, missingRoom),
		} {
			var item hue.Resource
			if err := json.Unmarshal([]byte(raw), &item); err != nil {
				t.Fatal(err)
			}
			data[hue.KindGroupedLight] = append(data[hue.KindGroupedLight], item)
		}
		return &puts, &paths
	}

	t.Run("human list and get", func(t *testing.T) {
		puts, _ := setup(t)
		out, _, err := call(t, "groups", "list")
		if err != nil || puts.Load() != 0 {
			t.Fatalf("list: %q, %v", out, err)
		}
		assertHumanOutput(t, out, "Home", "home", "(unknown room)")
		for _, row := range [][]string{{"Stue", "room", "off"}, {"Stue", "zone", "on", "10%"}, {"Home", "home", "on", "60%"}} {
			found := false
			for _, line := range strings.Split(out, "\n") {
				fields := strings.Fields(line)
				found = found || strings.Join(fields[:min(len(fields), len(row))], " ") == strings.Join(row, " ")
			}
			if !found {
				t.Fatalf("list lacks row %v:\n%s", row, out)
			}
		}
		out, _, err = call(t, "groups", "get", orphanGrp)
		if err != nil {
			t.Fatal(err)
		}
		assertHumanOutput(t, out, "(unknown room)", "off")
	})

	t.Run("resolve", func(t *testing.T) {
		for _, tt := range []struct{ ref, id, want string }{
			{"room/stue", testID, "Accepted: Stue (room) - on.\n"},
			{"ZONE/Stue", stueZoneGrp, "Accepted: Stue (zone) - on.\n"},
			{"home", homeGrp, "Accepted: Home - on.\n"},
			{orphanGrp, orphanGrp, "Accepted: (unknown room) - on.\n"},
		} {
			puts, paths := setup(t)
			out, _, err := call(t, "groups", "set", tt.ref, "--on")
			if err != nil || out != tt.want || puts.Load() != 1 || (*paths)[len(*paths)-1] != "PUT /clip/v2/resource/grouped_light/"+tt.id {
				t.Fatalf("%s: %q, %v, %v", tt.ref, out, err, *paths)
			}
		}
	})

	t.Run("ambiguous and unresolved names never write", func(t *testing.T) {
		for _, tt := range []struct {
			ref  string
			want []string
		}{
			{"stue", []string{"ambiguous", "nothing was changed", "room/NAME or zone/NAME", `"room/Stue"`, `"zone/Stue"`}},
			{"(unknown room)", []string{`no grouped light named`}},
		} {
			puts, _ := setup(t)
			out, _, err := call(t, "groups", "set", tt.ref, "--on")
			if err == nil || out != "" || puts.Load() != 0 || uuidOutput.MatchString(err.Error()) {
				t.Fatalf("%s: %q, %v", tt.ref, out, err)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q lacks %q", err, want)
				}
			}
		}
	})

	t.Run("completion", func(t *testing.T) {
		puts, _ := setup(t)
		out, _, err := call(t, "__complete", "groups", "set", "")
		if err != nil || puts.Load() != 0 {
			t.Fatal(err)
		}
		for _, want := range []string{"Home\thome", "Office\troom", "room/Stue\troom", "zone/Stue\tzone", "Køkken\tzone", orphanGrp + "\t(unknown room)"} {
			if !strings.Contains("\n"+out, "\n"+want+"\n") {
				t.Fatalf("completion %q lacks %q", out, want)
			}
		}
		if strings.Contains("\n"+out, "\nStue\t") || strings.Contains(out, testID) {
			t.Fatalf("completion offered an ambiguous name or needless ID: %q", out)
		}
		out, _, _ = call(t, "__complete", "groups", "set", "zone/st")
		if !strings.Contains(out, "zone/stue\tzone\n") {
			t.Fatalf("qualified completion: %q", out)
		}
	})

	t.Run("agent and JSON stay raw", func(t *testing.T) {
		for _, args := range [][]string{{"agent", "groups", "list"}, {"groups", "list", "--json"}, {"agent", "groups", "get", homeGrp}, {"groups", "get", homeGrp, "--json"}} {
			_, paths := setup(t)
			out, _, err := call(t, args...)
			if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"owner":{"rid":`) {
				t.Fatalf("%v: %s, %v", args, out, err)
			}
			if len(*paths) != 1 || strings.Contains(out, "Stue") || strings.Contains(out, "Home") || strings.Contains(out, "Aliases") {
				t.Fatalf("%v did human lookups/enrichment: %s, %v", args, out, *paths)
			}
		}
		_, paths := setup(t)
		out, _, err := call(t, "groups", "set", "zone/stue", "--off", "--json")
		if err != nil || out != fmt.Sprintf(`{"accepted":true,"id":%q,"type":"grouped_light"}`+"\n", stueZoneGrp) ||
			(*paths)[len(*paths)-1] != "PUT /clip/v2/resource/grouped_light/"+stueZoneGrp {
			t.Fatalf("json write: %q, %v", out, err)
		}
	})
}

func TestMultipleTargetsResolveBeforeWriting(t *testing.T) {
	const (
		haveID      = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		haveGroupID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		loftID      = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
		unknownID   = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	)
	// A second zone, and a room that has no grouped_light and so cannot be set.
	bridge := func(t *testing.T, puts *atomic.Int32, paths *[]string, onPut func(http.ResponseWriter, *http.Request) bool) {
		data := namedBridgeWith(t, puts, paths, onPut)
		for kind, raw := range map[string]string{
			"zone":          fmt.Sprintf(`{"id":%q,"type":"zone","metadata":{"name":"Have"},"children":[],"services":[{"rid":%q,"rtype":"grouped_light"}]}`, haveID, haveGroupID),
			"room":          fmt.Sprintf(`{"id":%q,"type":"room","metadata":{"name":"Loft"},"children":[],"services":[]}`, loftID),
			"grouped_light": fmt.Sprintf(`{"id":%q,"type":"grouped_light","owner":{"rid":%q,"rtype":"zone"},"on":{"on":true}}`, haveGroupID, haveID),
		} {
			var item hue.Resource
			if err := json.Unmarshal([]byte(raw), &item); err != nil {
				t.Fatal(err)
			}
			data[kind] = append(data[kind], item)
		}
	}
	writePaths := func(paths []string) (puts []string, readAfterWrite bool) {
		for _, p := range paths {
			if strings.HasPrefix(p, "PUT ") {
				puts = append(puts, strings.TrimPrefix(p, "PUT /clip/v2/resource/"))
			} else if len(puts) != 0 {
				readAfterWrite = true
			}
		}
		return puts, readAfterWrite
	}

	sets := []struct {
		args   []string
		ids    []string
		writes []string
	}{
		{[]string{"lights", "set", "Entre skohylde", "Bad dør", "--off"}, nil, []string{"light/" + testID, "light/" + secondID}},
		{[]string{"rooms", "set", "Office", "Stue", "--off"}, nil, []string{"grouped_light/" + secondID, "grouped_light/" + testID}},
		{[]string{"zones", "set", "Køkken", "Have", "--off"}, nil, []string{"grouped_light/" + thirdID, "grouped_light/" + haveGroupID}},
		{[]string{"groups", "set", "Stue", "zone/Køkken", "--off"}, nil, []string{"grouped_light/" + testID, "grouped_light/" + thirdID}},
		{[]string{"agent", "lights", "set", testID, secondID, "--off"}, []string{testID, secondID}, []string{"light/" + testID, "light/" + secondID}},
		{[]string{"agent", "rooms", "set", officeID, roomID, "--off"}, []string{officeID, roomID}, []string{"grouped_light/" + secondID, "grouped_light/" + testID}},
		{[]string{"agent", "zones", "set", zoneID, haveID, "--off"}, []string{zoneID, haveID}, []string{"grouped_light/" + thirdID, "grouped_light/" + haveGroupID}},
		{[]string{"agent", "groups", "set", testID, thirdID, "--off"}, []string{testID, thirdID}, []string{"grouped_light/" + testID, "grouped_light/" + thirdID}},
	}
	for _, tt := range sets {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var puts atomic.Int32
			var paths []string
			bridge(t, &puts, &paths, func(_ http.ResponseWriter, r *http.Request) bool {
				var body any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if got, _ := json.Marshal(body); string(got) != `{"on":{"on":false}}` {
					t.Errorf("--off sent %s", got)
				}
				return false
			})
			out, _, err := call(t, tt.args...)
			writes, readAfterWrite := writePaths(paths)
			if err != nil || strings.Join(writes, " ") != strings.Join(tt.writes, " ") || readAfterWrite {
				t.Fatalf("set: %v, writes %v, paths %v", err, writes, paths)
			}
			if tt.ids == nil {
				if strings.Count(out, "Accepted: ") != 2 || strings.Count(out, " - off.\n") != 2 || uuidOutput.MatchString(out) {
					t.Fatalf("human output: %q", out)
				}
				return
			}
			var results []writeResult
			if json.Unmarshal([]byte(out), &results) != nil || len(results) != 2 {
				t.Fatalf("agent output: %s", out)
			}
			for i, result := range results {
				if !result.Accepted || result.ID != tt.ids[i] || result.Type != kindOf(tt.args[1]) || result.Error != "" {
					t.Fatalf("agent result %d: %s", i, out)
				}
			}
		})
	}

	gets := []struct {
		args, want []string
	}{
		{[]string{"lights", "get", "Bad dør", "Entre skohylde"}, []string{"Bad dør", "Entre skohylde"}},
		{[]string{"rooms", "get", "Office", "Stue", "Loft"}, []string{"Office", "Stue", "Loft"}},
		{[]string{"zones", "get", "Have", "Køkken"}, []string{"Have", "Køkken"}},
		{[]string{"groups", "get", "Office", "zone/Køkken"}, []string{"Office", "Køkken"}},
		{[]string{"agent", "lights", "get", secondID, testID}, []string{secondID, testID}},
		{[]string{"agent", "rooms", "get", officeID, loftID}, []string{officeID, loftID}},
		{[]string{"agent", "zones", "get", haveID, zoneID}, []string{haveID, zoneID}},
		{[]string{"agent", "groups", "get", secondID, thirdID}, []string{secondID, thirdID}},
		{[]string{"lights", "get", "Bad dør", testID, "--json"}, []string{secondID, testID}},
	}
	for _, tt := range gets {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var puts atomic.Int32
			var paths []string
			bridge(t, &puts, &paths, nil)
			out, _, err := call(t, tt.args...)
			if err != nil || puts.Load() != 0 {
				t.Fatalf("get: %v", err)
			}
			if tt.args[0] != "agent" && !strings.Contains(strings.Join(tt.args, " "), "--json") {
				blocks := strings.Split(strings.TrimSpace(out), "\n\n")
				if len(blocks) != len(tt.want) || uuidOutput.MatchString(out) {
					t.Fatalf("human get: %q", out)
				}
				for i, want := range tt.want {
					if !strings.Contains(blocks[i], want) {
						t.Fatalf("block %d lacks %q: %q", i, want, out)
					}
				}
				return
			}
			var items []hue.Resource
			if json.Unmarshal([]byte(out), &items) != nil || len(items) != len(tt.want) {
				t.Fatalf("JSON get: %s", out)
			}
			for i, want := range tt.want {
				if items[i].Text("id") != want || !strings.Contains(strings.Join(paths, " "), "GET /clip/v2/resource/"+items[i].Text("type")+"/"+want) {
					t.Fatalf("item %d is not %s: %s (%v)", i, want, out, paths)
				}
			}
		})
	}

	failures := []struct {
		args, want []string
	}{
		{[]string{"lights", "set", "Entre skohylde", "DESK", "--off"}, []string{`"DESK" is ambiguous`, "1 of 2", "nothing was changed"}},
		{[]string{"lights", "set", "Entre skohylde", "Nope", "--off", "--json"}, []string{`no light named "Nope"`, "nothing was changed"}},
		{[]string{"lights", "set", "Nope", "DESK", "--on"}, []string{"2 of 2", `"Nope"`, `"DESK"`}},
		{[]string{"lights", "set", testID, unknownID, "--off", "--json"}, []string{unknownID + " not found"}},
		{[]string{"agent", "lights", "set", testID, unknownID, "--off"}, []string{unknownID + " not found", "nothing was changed"}},
		{[]string{"rooms", "set", "Stue", "Loft", "--off"}, []string{"Loft: ", "nothing was changed"}},
		{[]string{"agent", "rooms", "set", roomID, loftID, "--brightness", "5"}, []string{loftID + ": ", "nothing was changed"}},
		{[]string{"groups", "set", "Stue", "Nope", "--off"}, []string{`"Nope"`, "nothing was changed"}},
	}
	for _, tt := range failures {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var puts atomic.Int32
			var paths []string
			bridge(t, &puts, &paths, nil)
			out, _, err := call(t, tt.args...)
			if err == nil || out != "" || puts.Load() != 0 {
				t.Fatalf("preflight failure wrote or printed: %q, %v, puts=%d", out, err, puts.Load())
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q lacks %q", err, want)
				}
			}
		})
	}

	t.Run("aliases-write-once", func(t *testing.T) {
		var puts atomic.Int32
		var paths []string
		bridge(t, &puts, &paths, nil)
		out, _, err := call(t, "lights", "set", "Entre skohylde", "entre SKOHYLDE", testID, "--off", "--json")
		var results []writeResult
		if err != nil || puts.Load() != 1 || json.Unmarshal([]byte(out), &results) != nil || len(results) != 1 || results[0].ID != testID {
			t.Fatalf("dedup: %s, %v, puts=%d", out, err, puts.Load())
		}
	})

	failSecond := func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/"+secondID) {
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}
		return false
	}
	t.Run("partial-failure-human", func(t *testing.T) {
		var puts atomic.Int32
		var paths []string
		bridge(t, &puts, &paths, failSecond)
		out, _, err := call(t, "lights", "set", "Entre skohylde", "Bad dør", "Stue/Desk", "--off")
		if err == nil || out != "Accepted: Entre skohylde - off.\n" || puts.Load() != 2 {
			t.Fatalf("partial failure: %q, %v, puts=%d", out, err, puts.Load())
		}
		for _, want := range []string{"Bad dør: ", "HTTP 500", "not attempted: Desk in Stue"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q lacks %q", err, want)
			}
		}
	})
	t.Run("partial-failure-json", func(t *testing.T) {
		var puts atomic.Int32
		var paths []string
		bridge(t, &puts, &paths, failSecond)
		out, _, err := call(t, "agent", "lights", "set", testID, secondID, thirdID, "--off")
		var results []writeResult
		if err == nil || puts.Load() != 2 || json.Unmarshal([]byte(out), &results) != nil || len(results) != 3 {
			t.Fatalf("partial failure: %s, %v, puts=%d", out, err, puts.Load())
		}
		if !results[0].Accepted || results[0].Error != "" ||
			results[1].Accepted || !strings.Contains(results[1].Error, "HTTP 500") || results[1].ID != secondID ||
			results[2].Accepted || results[2].Error != "not attempted after an earlier failure" || results[2].ID != thirdID {
			t.Fatalf("partial failure results: %s", out)
		}
	})
}

func TestOnOffFlags(t *testing.T) {
	var count atomic.Int32
	installBridge(t, func(http.ResponseWriter, *http.Request) { count.Add(1) })
	for _, tt := range []struct {
		args string
		want string
	}{
		{"lights set " + testID + " --on --off", "use either --on or --off, not both"},
		{"lights set " + testID + " --off --on=false", "use either --on or --off, not both"},
		{"lights set " + testID + " --on=false", "--on takes no value; use --off to switch off"},
		{"lights set " + testID + " --off=false", "--off takes no value; use --on to switch on"},
		{"lights set Desk --on false", `--on and --off take no value; remove "false" and use --on or --off`},
		{"rooms set Stue Office --on true --brightness 40", `--on and --off take no value; remove "true" and use --on or --off`},
		{"agent lights set " + testID + " --off true", `--on and --off take no value; remove "true" and use --on or --off`},
	} {
		t.Run(tt.args, func(t *testing.T) {
			_, _, err := call(t, strings.Fields(tt.args)...)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("error %v, want %q", err, tt.want)
			}
		})
	}
	if count.Load() != 0 {
		t.Fatalf("rejected flags made %d requests", count.Load())
	}
}
