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
		{[]string{"lights", "set", "Entre skohylde", "--on", "false"}, "/clip/v2/resource/light/" + testID},
		{[]string{"lights", "set", "bad DØR", "--brightness", "10"}, "/clip/v2/resource/light/" + secondID},
		{[]string{"lights", "set", "desk", "--on", "true"}, "/clip/v2/resource/light/" + fourthID},
		{[]string{"lights", "set", strings.ToUpper(thirdID), "--on", "true"}, "/clip/v2/resource/light/" + thirdID},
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
		{[]string{"lights", "set", "DESK", "--on", "true"}, []string{"ambiguous", "nothing was changed", "Stue/Desk", "Office/desk"}},
		{[]string{"scenes", "activate", "relax"}, []string{"ambiguous", "ROOM/NAME", "Stue/Relax", "Køkken/Relax"}},
		{[]string{"lights", "set", "Nope", "--on", "true"}, []string{`no light named "Nope"`}},
		{[]string{"lights", "set", "../secrets", "--on", "true"}, []string{"no light named"}},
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
			out, _, err := call(t, "groups", "set", tt.ref, "--on", "true")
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
			out, _, err := call(t, "groups", "set", tt.ref, "--on", "true")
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
		out, _, err := call(t, "groups", "set", "zone/stue", "--on", "false", "--json")
		if err != nil || out != fmt.Sprintf(`{"accepted":true,"id":%q,"type":"grouped_light"}`+"\n", stueZoneGrp) ||
			(*paths)[len(*paths)-1] != "PUT /clip/v2/resource/grouped_light/"+stueZoneGrp {
			t.Fatalf("json write: %q, %v", out, err)
		}
	})
}
