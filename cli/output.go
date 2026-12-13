package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/hilli/go-hue-cli/hue"
)

func (a *app) emit(value any, agent bool) error {
	if agent || a.json {
		if err := json.NewEncoder(a.out).Encode(value); err != nil {
			return errors.New("cannot write JSON output")
		}
		return nil
	}
	return errors.New("human output requires a resource-specific formatter")
}

func writeTable(out io.Writer, rows [][]string) error {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	for _, row := range rows {
		for i := range row {
			row[i] = hue.Printable(row[i])
		}
		if _, err := fmt.Fprintln(w, strings.Join(row, "\t")); err != nil {
			return fmt.Errorf("write human output: %w", err)
		}
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("write human output: %w", err)
	}
	return nil
}

func displayName(n hue.Named) string {
	if n.Name == "" {
		if n.Resource.Text("type") == hue.KindGroupedLight {
			owner := n.PlaceType
			if owner == "" {
				owner = "owner"
			}
			return "(unknown " + strings.ReplaceAll(owner, "_", " ") + ")"
		}
		return n.ID // genuinely unnamed resources need an ID.
	}
	if len(n.Aliases) == 0 {
		return n.Name + " (" + n.ID + ")"
	}
	return n.Name
}

// groupType names what a grouped light controls: a room, a zone or the home.
func groupType(n hue.Named) string {
	switch n.PlaceType {
	case "":
		return "-"
	case hue.KindBridgeHome:
		return "home"
	}
	return strings.ReplaceAll(n.PlaceType, "_", " ")
}

func place(n hue.Named) string {
	if n.Location == "" {
		return "-"
	}
	return n.Location + " (" + n.PlaceType + ")"
}

func withGroupState(item, state hue.Resource) (hue.Resource, error) {
	item = maps.Clone(item)
	data, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("render group state: %w", err)
	}
	item[hue.KindGroupedLight] = data
	return item, nil
}

func stateResource(r hue.Resource) hue.Resource {
	if r.Text("type") == hue.KindRoom || r.Text("type") == hue.KindZone {
		var state hue.Resource
		_ = json.Unmarshal(r[hue.KindGroupedLight], &state)
		return state
	}
	return r
}

func field(r hue.Resource, keys ...string) string {
	for _, key := range keys[:len(keys)-1] {
		var nested hue.Resource
		_ = json.Unmarshal(r[key], &nested)
		r = nested
	}
	raw := r[keys[len(keys)-1]]
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil && string(number) != "" {
		return string(number)
	}
	return "-"
}

func switchState(raw json.RawMessage, on, off string) string {
	var value *bool
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return "unknown"
	}
	if *value {
		return on
	}
	return off
}

func lightState(r hue.Resource) string {
	state := stateResource(r)
	if state == nil {
		for _, service := range r.References("services") {
			if service.Type == hue.KindGroupedLight {
				return "unknown"
			}
		}
		return "no light service"
	}
	var on hue.Resource
	_ = json.Unmarshal(state["on"], &on)
	return switchState(on["on"], "on", "off")
}

func brightness(r hue.Resource) string {
	value := field(stateResource(r), "dimming", "brightness")
	if value == "-" {
		return value
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return "-"
	}
	return strconv.FormatFloat(number, 'f', -1, 64) + "%"
}

func arrayCount(raw json.RawMessage) string {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return "-"
	}
	return strconv.Itoa(len(items))
}

func sceneStatus(r hue.Resource) string {
	switch value := field(r, "status", "active"); value {
	case "static":
		return "active"
	case "dynamic_palette":
		return "dynamic"
	default:
		return strings.ReplaceAll(value, "_", " ")
	}
}

func entertainmentType(r hue.Resource) string {
	if value := field(r, "configuration_type"); value != "3dspace" {
		return strings.ReplaceAll(value, "_", " ")
	}
	return "3D space"
}

func humanResources(out io.Writer, kind string, items []hue.Named, detail bool) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(out, "No resources found.")
		return err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		aName, bName := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if aName != bName {
			return aName < bName
		}
		return strings.ToLower(a.Location) < strings.ToLower(b.Location)
	})
	var headers []string
	switch kind {
	case hue.KindScene:
		headers = []string{"SCENE", "ROOM / ZONE", "STATUS"}
	case hue.KindMotionArea:
		headers = []string{"MOTION ZONE", "ROOM / ZONE", "STATE", "HEALTH"}
	case hue.KindEntertainment:
		headers = []string{"ENTERTAINMENT AREA", "TYPE", "STATUS"}
	case hue.KindLight:
		headers = []string{"LIGHT", "ROOM", "STATE", "BRIGHTNESS"}
	case hue.KindRoom, hue.KindZone:
		headers = []string{strings.ToUpper(kind), "STATE", "BRIGHTNESS"}
	case hue.KindGroupedLight:
		headers = []string{"GROUP", "TYPE", "STATE", "BRIGHTNESS"}
	default:
		return fmt.Errorf("unsupported human resource type %q", kind)
	}
	rows := [][]string{headers}
	for _, n := range items {
		r := n.Resource
		row := []string{displayName(n)}
		switch kind {
		case hue.KindScene:
			row = append(row, place(n), sceneStatus(r))
		case hue.KindMotionArea:
			row = append(row, place(n), switchState(r["enabled"], "enabled", "disabled"), strings.ReplaceAll(field(r, "health"), "_", " "))
		case hue.KindEntertainment:
			row = append(row, entertainmentType(r), strings.ReplaceAll(field(r, "status"), "_", " "))
		case hue.KindLight:
			row = append(row, place(n), lightState(r), brightness(r))
		case hue.KindGroupedLight:
			row = append(row, groupType(n), lightState(r), brightness(r))
		default:
			row = append(row, lightState(r), brightness(r))
		}
		if !detail {
			rows = append(rows, row)
			continue
		}
		rows = nil
		for i, header := range headers {
			rows = append(rows, []string{header, row[i]})
		}
		switch kind {
		case hue.KindScene:
			rows = append(rows, []string{"LIGHTS", arrayCount(r["actions"])},
				[]string{"LAST RECALLED", field(r, "status", "last_recall")})
		case hue.KindMotionArea:
			rows = append(rows, []string{"PARTICIPANTS", arrayCount(r["participants"])})
		case hue.KindEntertainment:
			rows = append(rows, []string{"LIGHTS", arrayCount(r["light_services"])},
				[]string{"CHANNELS", arrayCount(r["channels"])})
		case hue.KindRoom, hue.KindZone:
			rows = append(rows, []string{"MEMBERS", arrayCount(r["children"])})
		}
	}
	return writeTable(out, rows)
}

// humanTarget names a resource for confirmations and per-target errors.
func humanTarget(n hue.Named) string {
	name := displayName(n)
	if n.Location != "" {
		name += " in " + n.Location
	}
	if n.Resource.Text("type") == hue.KindGroupedLight && n.Name != "" && (n.PlaceType == hue.KindRoom || n.PlaceType == hue.KindZone) {
		name += " (" + n.PlaceType + ")"
	}
	return hue.Printable(name)
}

func humanConfirmation(out io.Writer, n hue.Named, action string, state hue.State) error {
	var changes []string
	switch action {
	case "activate":
		changes = append(changes, "activate scene")
	case "enable", "disable":
		changes = append(changes, action)
	case "stop":
		changes = append(changes, "stop streaming")
	default:
		if state.On != nil {
			value := "off"
			if *state.On {
				value = "on"
			}
			changes = append(changes, value)
		}
		if state.Brightness != nil {
			changes = append(changes, fmt.Sprintf("brightness %g%%", *state.Brightness))
		}
	}
	_, err := fmt.Fprintf(out, "Accepted: %s - %s.\n", humanTarget(n), strings.Join(changes, ", "))
	return err
}

func humanBridges(out io.Writer, bridges []hue.DiscoveredBridge) error {
	if len(bridges) == 0 {
		_, err := fmt.Fprintln(out, "No bridges found.")
		return err
	}
	rows := [][]string{{"BRIDGE", "ADDRESS"}}
	multiple := len(bridges) > 1
	if multiple {
		rows[0] = append(rows[0], "BRIDGE ID")
	}
	for _, b := range bridges {
		name := b.Name
		if name == "" {
			name = "Hue Bridge"
		}
		row := []string{name, b.Address}
		if multiple {
			row = append(row, b.ID)
		}
		rows = append(rows, row)
	}
	return writeTable(out, rows)
}
