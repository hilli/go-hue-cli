package cli

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	thirdID  = "33333333-3333-4333-8333-333333333333"
	fourthID = "44444444-4444-4444-8444-444444444444"
	roomID   = "55555555-5555-4555-8555-555555555555"
	zoneID   = "66666666-6666-4666-8666-666666666666"
)

// namedBridge serves lights and scenes with duplicate, spaced and non-ASCII
// names, and counts writes.
func namedBridge(t *testing.T, puts *atomic.Int32, paths *[]string) {
	t.Helper()
	installBridge(t, func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.Method+" "+r.URL.Path)
		if r.Method == "PUT" {
			puts.Add(1)
			parts := strings.Split(r.URL.Path, "/")
			fmt.Fprintf(w, `{"errors":[],"data":[{"rid":%q,"rtype":%q}]}`, parts[5], parts[4])
			return
		}
		switch r.URL.Path {
		case "/clip/v2/resource/light":
			fmt.Fprintf(w, `{"errors":[],"data":[
				{"id":%q,"type":"light","metadata":{"name":"Entre skohylde"}},
				{"id":%q,"type":"light","metadata":{"name":"Bad dør"}},
				{"id":%q,"type":"light","metadata":{"name":"Desk"}},
				{"id":%q,"type":"light","metadata":{"name":"desk"}}]}`, testID, secondID, thirdID, fourthID)
		case "/clip/v2/resource/light/" + testID:
			fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":"light","metadata":{"name":"Entre skohylde"}}]}`, testID)
		case "/clip/v2/resource/scene":
			fmt.Fprintf(w, `{"errors":[],"data":[
				{"id":%q,"type":"scene","metadata":{"name":"Relax"},"group":{"rid":%q,"rtype":"room"}},
				{"id":%q,"type":"scene","metadata":{"name":"Relax"},"group":{"rid":%q,"rtype":"zone"}},
				{"id":%q,"type":"scene","metadata":{"name":"Read"},"group":{"rid":%q,"rtype":"room"}}]}`, testID, roomID, secondID, zoneID, thirdID, roomID)
		case "/clip/v2/resource/room":
			fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":"room","metadata":{"name":"Stue"}}]}`, roomID)
		case "/clip/v2/resource/zone":
			fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":"zone","metadata":{"name":"Køkken"}}]}`, zoneID)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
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
		if err != nil || !strings.Contains(out, testID) || puts.Load() != 0 {
			t.Fatalf("get by name: %s, %v", out, err)
		}
	})
}

func TestAmbiguousOrUnknownNamesNeverWrite(t *testing.T) {
	tests := []struct {
		args []string
		want []string
	}{
		{[]string{"lights", "set", "DESK", "--on", "true"}, []string{"ambiguous", "nothing was changed", thirdID + "  Desk", fourthID + "  desk"}},
		{[]string{"scenes", "activate", "relax"}, []string{"ambiguous", "ROOM/SCENE", testID + "  Stue/Relax", secondID + "  Køkken/Relax"}},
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
		{[]string{"lights", "get", "entre sk"}, []string{"Entre skohylde\t" + testID}, []string{"Bad dør"}},
		{[]string{"lights", "get", "Bad d"}, []string{"Bad dør\t" + secondID}, []string{"Entre"}},
		// Duplicate names fall back to IDs, described by name.
		{[]string{"lights", "set", ""}, []string{"Entre skohylde\t" + testID, "Bad dør\t" + secondID, thirdID + "\tDesk", fourthID + "\tdesk"}, []string{"Desk\t"}},
		{[]string{"lights", "get", "3333"}, []string{thirdID + "\tDesk"}, []string{"Entre"}},
		{[]string{"scenes", "activate", ""}, []string{"Stue/Relax\t" + testID, "Køkken/Relax\t" + secondID, "Read\t" + thirdID}, []string{"Relax\t"}},
		{[]string{"agent", "lights", "get", ""}, []string{testID + "\tEntre skohylde", fourthID + "\tdesk"}, []string{"Entre skohylde\t"}},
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
