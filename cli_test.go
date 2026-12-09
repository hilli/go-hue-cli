package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grandcat/zeroconf"
)

const (
	testBridgeID = "001788fffe123456"
	testID       = "11111111-1111-4111-8111-111111111111"
	secondID     = "22222222-2222-4222-8222-222222222222"
	testKey      = "never-print-this-application-key"
)

func testHome(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "must-not-use"))
	path, err := configPath()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func fakeBridge(t *testing.T, handler http.HandlerFunc) (*httptest.Server, bridge) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	pin := sha256.Sum256(server.Certificate().Raw)
	b := bridge{
		ID: testBridgeID, Address: strings.TrimPrefix(server.URL, "https://"),
		Key: testKey, Fingerprint: hex.EncodeToString(pin[:]),
	}
	return server, b
}

func installBridge(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	path := testHome(t)
	server, b := fakeBridge(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("hue-application-key"); got != testKey {
			t.Errorf("missing application key")
		}
		handler(w, r)
	})
	if err := saveSettings(path, settings{Bridges: []bridge{b}}); err != nil {
		t.Fatal(err)
	}
	return server
}

func call(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var out, stderr bytes.Buffer
	err := run(context.Background(), args, &out, &stderr)
	if strings.Contains(out.String()+stderr.String(), testKey) || (err != nil && strings.Contains(err.Error(), testKey)) {
		t.Fatal("application key leaked")
	}
	return out.String(), stderr.String(), err
}

func respond(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Error(err)
	}
}

func TestResourceListsAndOutputModes(t *testing.T) {
	for name, kind := range resourceKinds {
		t.Run(name, func(t *testing.T) {
			installBridge(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/clip/v2/resource/"+kind {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				fmt.Fprintf(w, `{"errors":[],"data":[
					{"id":%q,"type":%q,"metadata":{"name":"Second"}},
					{"id":%q,"type":%q,"metadata":{"name":"Desk"},"on":{"on":false},"dimming":{"brightness":42},"enabled":false}
				]}`, secondID, kind, testID, kind)
			})
			for _, args := range [][]string{{"--json", name, "list"}, {name, "list", "--json"}} {
				out, stderr, err := call(t, args...)
				if err != nil || stderr != "" {
					t.Fatalf("run: %v, stderr %q", err, stderr)
				}
				var items []resource
				if json.Unmarshal([]byte(out), &items) != nil || len(items) != 2 || items[0].text("id") != testID {
					t.Fatalf("not an ID-sorted array: %s", out)
				}
			}
			out, _, err := call(t, name, "list")
			if err != nil || !strings.Contains(out, "ID") || !strings.Contains(out, "Desk") || !strings.Contains(out, "42") || !strings.Contains(out, "false") || json.Valid([]byte(out)) {
				t.Fatalf("human table missing state: %s (%v)", out, err)
			}
		})
	}
}

func TestEmptyListIsJSONArray(t *testing.T) {
	installBridge(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"errors":[],"data":[]}`) })
	out, _, err := call(t, "--json", "motion-zones", "list")
	if err != nil || out != "[]\n" {
		t.Fatalf("empty list: %q, %v", out, err)
	}
}

func TestCancelledDiscoveryFailsWithoutNetwork(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	if err := run(ctx, []string{"discover", "--json"}, &out, io.Discard); err == nil || out.Len() != 0 {
		t.Fatal("cancelled discovery reported success")
	}
}

func TestMotionZoneReadPreservesOwnershipAndSensors(t *testing.T) {
	installBridge(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/clip/v2/resource/motion_area_configuration/"+testID {
			t.Errorf("unexpected motion-zone request: %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":"motion_area_configuration","enabled":false,"owner":{"rid":%q,"rtype":"room"},"motion_sensors":[{"rid":%q,"rtype":"motion"}]}]}`, testID, secondID, secondID)
	})
	out, _, err := call(t, "--json", "motion-zones", "get", testID)
	if err != nil || !strings.Contains(out, `"enabled":false`) || !strings.Contains(out, `"owner":{"rid":"`+secondID) ||
		!strings.Contains(out, `"motion_sensors":[{"rid":"`+secondID) {
		t.Fatalf("motion-zone state was lost: %s, %v", out, err)
	}
}

func TestGetResourcePreservesState(t *testing.T) {
	installBridge(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/clip/v2/resource/light/"+testID {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":"light","on":{"on":false},"dimming":{"brightness":0}}]}`, testID)
	})
	out, _, err := call(t, "lights", "get", testID, "--json")
	var got struct {
		ID string `json:"id"`
		On struct {
			On bool `json:"on"`
		} `json:"on"`
		Dimming struct {
			Brightness float64 `json:"brightness"`
		} `json:"dimming"`
	}
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.ID != testID || got.On.On || got.Dimming.Brightness != 0 ||
		!strings.Contains(out, `"on":{"on":false}`) || !strings.Contains(out, `"dimming":{"brightness":0}`) {
		t.Fatalf("state: %s, %v", out, err)
	}
}

func TestWritesUseExactHuePayloads(t *testing.T) {
	tests := []struct {
		name string
		args []string
		kind string
		body string
	}{
		{"light-off", []string{"lights", "set", testID, "--on", "false"}, "light", `{"on":{"on":false}}`},
		{"brightness-zero", []string{"lights", "set", testID, "--brightness", "0"}, "light", `{"dimming":{"brightness":0}}`},
		{"brightness-max", []string{"lights", "set", testID, "--brightness", "100"}, "light", `{"dimming":{"brightness":100}}`},
		{"combined", []string{"lights", "set", testID, "--on=true", "--brightness=45.5"}, "light", `{"on":{"on":true},"dimming":{"brightness":45.5}}`},
		{"group", []string{"groups", "set", testID, "--on", "true"}, "grouped_light", `{"on":{"on":true}}`},
		{"scene", []string{"scenes", "activate", testID}, "scene", `{"recall":{"action":"active"}}`},
		{"motion-enable", []string{"motion-zones", "enable", testID}, "motion_area_configuration", `{"enabled":true}`},
		{"motion-disable", []string{"motion-zones", "disable", testID}, "motion_area_configuration", `{"enabled":false}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var count atomic.Int32
			installBridge(t, func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				if r.Method != "PUT" || r.URL.Path != "/clip/v2/resource/"+tt.kind+"/"+testID {
					t.Errorf("wrong endpoint: %s %s", r.Method, r.URL.Path)
				}
				var got, want any
				if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal([]byte(tt.body), &want) != nil {
					t.Error("invalid payload")
				}
				gotJSON, _ := json.Marshal(got)
				wantJSON, _ := json.Marshal(want)
				if string(gotJSON) != string(wantJSON) {
					t.Errorf("payload %s, want %s", gotJSON, wantJSON)
				}
				fmt.Fprintf(w, `{"errors":[],"data":[{"rid":%q,"rtype":%q}]}`, testID, tt.kind)
			})
			out, _, err := call(t, append(tt.args, "--json")...)
			var result struct {
				Accepted bool   `json:"accepted"`
				ID       string `json:"id"`
				Type     string `json:"type"`
			}
			if err != nil || json.Unmarshal([]byte(out), &result) != nil || !result.Accepted || result.ID != testID || result.Type != tt.kind || count.Load() != 1 {
				t.Fatalf("write: %s, %v, requests=%d", out, err, count.Load())
			}
		})
	}
}

func TestRoomAndZoneResolveGroupedLight(t *testing.T) {
	for _, command := range []string{"rooms", "zones"} {
		for _, action := range []string{"get", "set"} {
			t.Run(command+"-"+action, func(t *testing.T) {
				var count atomic.Int32
				kind := resourceKinds[command]
				installBridge(t, func(w http.ResponseWriter, r *http.Request) {
					count.Add(1)
					switch r.URL.Path {
					case "/clip/v2/resource/" + kind + "/" + testID:
						if r.Method != "GET" {
							t.Error("container must not receive PUT")
						}
						fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":%q,"services":[{"rid":%q,"rtype":"grouped_light"}]}]}`, testID, kind, secondID)
					case "/clip/v2/resource/grouped_light/" + secondID:
						if action == "get" {
							if r.Method != "GET" {
								t.Error("get must only read")
							}
							fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":"grouped_light","on":{"on":true}}]}`, secondID)
						} else {
							if r.Method != "PUT" {
								t.Error("set must write grouped light")
							}
							body, _ := io.ReadAll(r.Body)
							if string(body) != `{"on":{"on":false}}` {
								t.Errorf("unexpected group body %s", body)
							}
							fmt.Fprintf(w, `{"errors":[],"data":[{"rid":%q,"rtype":"grouped_light"}]}`, secondID)
						}
					default:
						t.Errorf("unexpected path %s", r.URL.Path)
					}
				})
				args := []string{"--json", command, action, testID}
				if action == "set" {
					args = append(args, "--on", "false")
				}
				out, _, err := call(t, args...)
				if err != nil || count.Load() != 2 {
					t.Fatalf("group %s: %v (%d requests)", action, err, count.Load())
				}
				if action == "get" && !strings.Contains(out, `"grouped_light":{"id"`) {
					t.Fatalf("missing group state: %s", out)
				}
			})
		}
	}
}

func TestBadGroupServicesNeverWrite(t *testing.T) {
	for _, services := range []string{`[]`, `null`, `[{"rid":"../light","rtype":"grouped_light"}]`,
		fmt.Sprintf(`[{"rid":%q,"rtype":"grouped_light"},{"rid":%q,"rtype":"grouped_light"}]`, testID, secondID)} {
		t.Run(services, func(t *testing.T) {
			var count atomic.Int32
			installBridge(t, func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				if r.Method != "GET" {
					t.Error("unexpected write")
				}
				fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":"room","services":%s}]}`, testID, services)
			})
			out, _, err := call(t, "--json", "rooms", "set", testID, "--on", "true")
			if err == nil || out != "" || count.Load() != 1 {
				t.Fatalf("invalid group accepted: %s, %v", out, err)
			}
		})
	}
}

func TestInvalidInputNeverCallsBridge(t *testing.T) {
	var count atomic.Int32
	installBridge(t, func(_ http.ResponseWriter, _ *http.Request) { count.Add(1) })
	tests := [][]string{
		{"lights", "set", testID},
		{"lights", "set", testID, "--on", "yes"},
		{"lights", "set", testID, "--on="},
		{"lights", "set", testID, "--on"},
		{"lights", "set", testID, "--brightness", "NaN"},
		{"lights", "set", testID, "--brightness", "+Inf"},
		{"lights", "set", testID, "--brightness", "-1"},
		{"lights", "set", testID, "--brightness", "100.01"},
		{"lights", "set", testID, "--brightness", "garbage"},
		{"lights", "set", testID, "--brightness="},
		{"lights", "set", testID, "--on", "true", "extra"},
		{"lights", "get", "../secrets"},
		{"lights", "get", "Desk"},
		{"lights", "get", testID, "extra"},
		{"lights", "list", "extra"},
		{"lights", "disable", testID},
		{"scenes", "set", testID, "--on", "true"},
		{"motion-zones", "set", testID, "--on", "true"},
		{"motion-zones", "enable", testID, "--on", "true"},
		{"--bridge", "../bridge", "lights", "list"},
		{"pair", "--address", "https://user:secret@example.com"},
		{"pair", "--address", "127.0.0.1:0"},
		{"pair", "--address", "127.0.0.1:65536"},
		{"unknown"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			out, _, err := call(t, args...)
			if err == nil || out != "" {
				t.Fatalf("invalid input accepted: %s, %v", out, err)
			}
		})
	}
	if count.Load() != 0 {
		t.Fatalf("invalid commands made %d requests", count.Load())
	}
}

func TestBridgeFailuresDoNotLeakOrSucceed(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		args   []string
	}{
		{"unauthorized", 403, testKey, nil},
		{"unsupported", 404, testKey, nil},
		{"rate-limit", 429, testKey, nil},
		{"server-error", 500, testKey, nil},
		{"api-error", 200, `{"errors":[{"description":"` + testKey + `"}],"data":[]}`, nil},
		{"invalid-json", 200, testKey, nil},
		{"missing-data", 200, `{"errors":[]}`, nil},
		{"missing-errors", 200, `{"data":[]}`, nil},
		{"missing-id", 200, `{"errors":[],"data":[{"type":"light"}]}`, nil},
		{"wrong-list-type", 200, fmt.Sprintf(`{"errors":[],"data":[{"id":%q,"type":"scene"}]}`, testID), nil},
		{"null", 200, `null`, nil},
		{"missing-get", 200, `{"errors":[],"data":[]}`, []string{"lights", "get", testID}},
		{"mismatched-get", 200, fmt.Sprintf(`{"errors":[],"data":[{"id":%q,"type":"scene"}]}`, testID), []string{"lights", "get", testID}},
		{"empty-write", 200, `{"errors":[],"data":[]}`, []string{"lights", "set", testID, "--on", "true"}},
		{"wrong-write", 200, fmt.Sprintf(`{"errors":[],"data":[{"rid":%q,"rtype":"scene"}]}`, testID), []string{"lights", "set", testID, "--on", "true"}},
		{"too-large", 200, strings.Repeat("x", 4*1024*1024+1), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installBridge(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			})
			args := tt.args
			if args == nil {
				args = []string{"lights", "list"}
			}
			out, _, err := call(t, append(args, "--json")...)
			if err == nil || out != "" {
				t.Fatalf("failure appeared successful: %q, %v", out, err)
			}
		})
	}
}

func TestPairingPersistsPrivatelyAndOmitsKey(t *testing.T) {
	path := testHome(t)
	var count atomic.Int32
	_, b := fakeBridge(t, func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Header.Get("hue-application-key") != "" {
			t.Error("pairing should not send stored keys")
		}
		switch r.URL.Path {
		case "/api/config":
			fmt.Fprintf(w, `{"bridgeid":%q}`, strings.ToUpper(testBridgeID))
		case "/api":
			if r.Method != "POST" {
				t.Error("pair must POST")
			}
			var got map[string]any
			if json.NewDecoder(r.Body).Decode(&got) != nil || got["devicetype"] != "hue-cli#agent" || len(got) != 1 {
				t.Errorf("unexpected pair request: %#v", got)
			}
			fmt.Fprintf(w, `[{"success":{"username":%q,"clientkey":"unused-key"}}]`, testKey)
		default:
			t.Errorf("unexpected pairing path %s", r.URL.Path)
		}
	})
	out, stderr, err := call(t, "pair", "--address", b.Address, "--json")
	if err != nil || !strings.Contains(out, `"paired":true`) || !strings.Contains(stderr, "first use") || count.Load() != 2 {
		t.Fatalf("pair: %s, %q, %v", out, stderr, err)
	}
	cfg, err := loadSettings(path)
	if err != nil || len(cfg.Bridges) != 1 || cfg.Bridges[0] != b {
		t.Fatalf("saved pairing differs: %v", err)
	}
	for _, tc := range []struct {
		path string
		mode os.FileMode
	}{{filepath.Dir(path), 0700}, {path, 0600}} {
		info, err := os.Stat(tc.path)
		if err != nil || info.Mode().Perm() != tc.mode {
			t.Fatalf("unsafe permissions at %s", tc.path)
		}
	}
	out, _, err = call(t, "bridges", "--json")
	if err != nil || strings.Contains(out, b.Fingerprint) || !strings.Contains(out, b.ID) {
		t.Fatalf("bridge listing: %q, %v", out, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Fatal("temporary credential file left behind")
	}
}

func TestPairFailures(t *testing.T) {
	for _, body := range []string{
		`[{"error":{"type":101,"description":"` + testKey + `"}}]`,
		`[{"error":{"type":7}}]`, `[]`, `[{"success":{}}]`, `[{}]`, `{}`, `invalid`,
	} {
		t.Run(body, func(t *testing.T) {
			path := testHome(t)
			_, b := fakeBridge(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/config" {
					fmt.Fprintf(w, `{"bridgeid":%q}`, testBridgeID)
				} else {
					fmt.Fprint(w, body)
				}
			})
			out, _, err := call(t, "--json", "pair", "--address", b.Address)
			if err == nil || out != "" {
				t.Fatalf("pairing failure accepted: %q, %v", out, err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("failed pairing wrote credentials")
			}
		})
	}
}

func TestCertificatePinAndRedirectProtection(t *testing.T) {
	t.Run("pin", func(t *testing.T) {
		path := testHome(t)
		var count atomic.Int32
		_, b := fakeBridge(t, func(w http.ResponseWriter, _ *http.Request) {
			count.Add(1)
			fmt.Fprint(w, `{"errors":[],"data":[]}`)
		})
		b.Fingerprint = strings.Repeat("0", 64)
		if err := saveSettings(path, settings{Bridges: []bridge{b}}); err != nil {
			t.Fatal(err)
		}
		out, _, err := call(t, "--json", "lights", "list")
		if err == nil || out != "" || count.Load() != 0 {
			t.Fatalf("wrong pin accepted: %q, %v", out, err)
		}
	})
	t.Run("redirect", func(t *testing.T) {
		var received atomic.Int32
		target := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { received.Add(1) }))
		defer target.Close()
		installBridge(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
		})
		out, _, err := call(t, "--json", "lights", "list")
		if err == nil || out != "" || received.Load() != 0 {
			t.Fatalf("redirect followed: %q, %v", out, err)
		}
	})
}

func TestPrivateStorageGuards(t *testing.T) {
	for _, mode := range []string{"file-permissions", "dir-permissions", "file-symlink", "dir-symlink", "corrupt", "invalid-bridge"} {
		t.Run(mode, func(t *testing.T) {
			path := testHome(t)
			_, b := fakeBridge(t, func(_ http.ResponseWriter, _ *http.Request) { t.Error("unsafe storage must fail before network") })
			if err := saveSettings(path, settings{Bridges: []bridge{b}}); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "file-permissions":
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			case "dir-permissions":
				if err := os.Chmod(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
			case "file-symlink":
				target := filepath.Join(t.TempDir(), "secret")
				if err := os.Rename(path, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "dir-symlink":
				target := filepath.Join(t.TempDir(), "config")
				if err := os.Rename(filepath.Dir(path), target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Dir(path)); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				if err := os.WriteFile(path, []byte(testKey), 0600); err != nil {
					t.Fatal(err)
				}
			case "invalid-bridge":
				if err := os.WriteFile(path, []byte(`{"bridges":[{"id":"`+testKey+`"}]}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			out, _, err := call(t, "--json", "lights", "list")
			if err == nil || out != "" {
				t.Fatalf("unsafe storage accepted: %q, %v", out, err)
			}
			_, _, err = call(t, "--json", "pair", "--address", b.Address)
			if err == nil {
				t.Fatal("pair accepted unsafe storage")
			}
		})
	}
}

func TestMultipleBridgesRequireSelection(t *testing.T) {
	path := testHome(t)
	var count atomic.Int32
	_, b := fakeBridge(t, func(w http.ResponseWriter, _ *http.Request) {
		count.Add(1)
		fmt.Fprint(w, `{"errors":[],"data":[]}`)
	})
	other := b
	other.ID = "001788fffe654321"
	if err := saveSettings(path, settings{Bridges: []bridge{b, other}}); err != nil {
		t.Fatal(err)
	}
	out, _, err := call(t, "--json", "lights", "list")
	if err == nil || out != "" || count.Load() != 0 {
		t.Fatal("ambiguous bridge selection accepted")
	}
	out, _, err = call(t, "lights", "list", "--bridge", other.ID, "--json")
	if err != nil || out != "[]\n" || count.Load() != 1 {
		t.Fatalf("explicit bridge: %q, %v", out, err)
	}
}

func TestCompletionIsReadOnlyAndSuggestsStableIDs(t *testing.T) {
	var count atomic.Int32
	installBridge(t, func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != "GET" || r.URL.Path != "/clip/v2/resource/light" {
			t.Errorf("completion must only read resources: %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprintf(w, `{"errors":[],"data":[{"id":%q,"type":"light","metadata":{"name":"Desk"}}]}`, testID)
	})
	out, _, err := call(t, "__complete", "lights", "set", "1111")
	if err != nil || !strings.Contains(out, testID+"\tDesk") || strings.Contains(out, "\nDesk\t") || count.Load() != 1 {
		t.Fatalf("resource completion: %q, %v", out, err)
	}
	out, _, err = call(t, "__complete", "--bridge", "")
	if err != nil || !strings.Contains(out, testBridgeID) || count.Load() != 1 {
		t.Fatalf("bridge completion: %q, %v", out, err)
	}
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		out, _, err = call(t, "completion", shell)
		if err != nil || !strings.Contains(out, "hue-cli") {
			t.Fatalf("%s completion missing: %v", shell, err)
		}
	}
	if count.Load() != 1 {
		t.Fatal("shell script generation contacted bridge")
	}
}

func TestParseDiscovery(t *testing.T) {
	entry := &zeroconf.ServiceEntry{
		Port: 443, Text: []string{"bridgeid=" + strings.ToUpper(testBridgeID)},
		AddrIPv4: []net.IP{net.ParseIP("192.0.2.1")},
	}
	entry.Instance = "Hue Bridge"
	b := parseDiscovery(entry)
	if b.ID != testBridgeID || b.Address != "192.0.2.1" || b.Name != "Hue Bridge" {
		t.Fatalf("unexpected discovery: %#v", b)
	}
	entry.AddrIPv4 = nil
	entry.AddrIPv6 = []net.IP{net.ParseIP("fe80::1"), net.ParseIP("2001:db8::1")}
	entry.Port = 8443
	b = parseDiscovery(entry)
	if b.Address != "[2001:db8::1]:8443" || !validAddress(b.Address) {
		t.Fatalf("IPv6 discovery failed: %#v", b)
	}
	entry.Text = []string{"bridgeid=invalid"}
	if parseDiscovery(entry).ID != "" || parseDiscovery(nil).ID != "" {
		t.Fatal("invalid bridge advertised")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

func TestOutputFailuresAreErrors(t *testing.T) {
	installBridge(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"errors":[],"data":[]}`) })
	for _, args := range [][]string{{"lights", "list"}, {"lights", "list", "--json"}} {
		if err := run(context.Background(), args, failingWriter{}, io.Discard); err == nil {
			t.Fatal("output failure silently accepted")
		}
	}
}
