package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"sort"
	"strconv"
	"strings"

	"github.com/hilli/go-hue-cli/hue"
	"github.com/spf13/cobra"
)

func (a *app) eventsCommand(agent bool) *cobra.Command {
	return &cobra.Command{
		Use: "events", Short: "Listen for bridge events until Ctrl-C (no polling)",
		Long: "Listen to the Hue SSE stream. Human output names resources and their places.\n" +
			"Agent/--json output is JSONL: one {sse_id,sse_event,data} record per SSE frame,\n" +
			"with the complete Hue event array in data. Connection diagnostics go to stderr.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			defer c.Close()
			var cache eventCache
			err = c.Events(cmd.Context(), func(event hue.Event) error {
				if agent || a.json {
					return a.emit(event, true)
				}
				return cache.write(a.out, event)
			}, func(status hue.EventStatus) error {
				if status.Connected && !agent && !a.json {
					items, err := c.Snapshot(cmd.Context())
					if err != nil {
						return fmt.Errorf("load event names: %w", err)
					}
					cache = make(eventCache, len(items))
					for _, item := range items {
						cache[resourceRef(item)] = item
					}
				}
				_, err := fmt.Fprintln(a.errOut, status.Message)
				return err
			})
			if errors.Is(cmd.Context().Err(), context.Canceled) {
				return nil
			}
			return err
		},
	}
}

type eventCache map[hue.Reference]hue.Resource

func resourceRef(r hue.Resource) hue.Reference {
	return hue.Reference{ID: r.Text("id"), Type: r.Text("type")}
}

func mergeEventResource(base, patch hue.Resource) (hue.Resource, error) {
	result := maps.Clone(base)
	if result == nil {
		result = make(hue.Resource)
	}
	for key, raw := range patch {
		var before, after hue.Resource
		if json.Unmarshal(base[key], &before) == nil && before != nil &&
			json.Unmarshal(raw, &after) == nil && after != nil {
			merged, err := mergeEventResource(before, after)
			if err != nil {
				return nil, err
			}
			raw, err = json.Marshal(merged)
			if err != nil {
				return nil, fmt.Errorf("merge event context: %w", err)
			}
		}
		result[key] = raw
	}
	return result, nil
}

func (cache eventCache) write(out io.Writer, event hue.Event) error {
	var envelopes []hue.Resource
	if err := json.Unmarshal(event.Data, &envelopes); err != nil {
		return errors.New("invalid Hue event JSON")
	}
	for _, envelope := range envelopes {
		action := envelope.Text("type")
		prefix := ""
		if timestamp := envelope.Text("creationtime"); timestamp != "" {
			prefix = hue.Printable(timestamp) + "  "
		}
		var patches []hue.Resource
		if raw := envelope["data"]; raw != nil && json.Unmarshal(raw, &patches) != nil {
			return errors.New("invalid Hue event data; expected resource objects")
		}
		if len(patches) == 0 {
			if _, err := fmt.Fprintf(out, "%sHue %s event.\n", prefix, hue.Printable(strings.ReplaceAll(action, "_", " "))); err != nil {
				return err
			}
			continue
		}
		items := make([]hue.Resource, 0, len(patches))
		for _, patch := range patches {
			ref := resourceRef(patch)
			if ref.ID == "" || ref.Type == "" {
				return errors.New("bridge event resource is missing its ID or type")
			}
			item, err := mergeEventResource(cache[ref], patch)
			if err != nil {
				return err
			}
			items = append(items, item)
			if action == "add" || action == "update" {
				cache[ref] = item
			}
		}
		for i, item := range items {
			changes := eventChanges(patches[i])
			switch action {
			case "delete":
				changes = []string{"removed"}
			case "add":
				changes = append([]string{"added"}, changes...)
			case "update":
				if len(changes) == 0 {
					changes = []string{"updated"}
				}
			default:
				changes = append([]string{strings.ReplaceAll(action, "_", " ") + " event"}, changes...)
			}
			line := fmt.Sprintf("%s%s: %s\n", prefix, cache.label(item), strings.Join(changes, ", "))
			if _, err := io.WriteString(out, hue.Printable(strings.TrimSuffix(line, "\n"))+"\n"); err != nil {
				return err
			}
		}
		if action == "delete" {
			for _, item := range items {
				delete(cache, resourceRef(item))
			}
		}
	}
	return nil
}

func (cache eventCache) label(item hue.Resource) string {
	kind := item.Text("type")
	labels := map[string]string{
		hue.KindLight: "Light", hue.KindGroupedLight: "Lights", hue.KindRoom: "Room", hue.KindZone: "Zone",
		hue.KindScene: "Scene", hue.KindMotionArea: "Motion zone", hue.KindEntertainment: "Entertainment area", "smart_scene": "Smart scene",
		"motion": "Motion sensor", "convenience_area_motion": "Area motion", "grouped_motion": "Grouped motion",
		"temperature": "Temperature sensor", "button": "Button", "device": "Device",
		"zigbee_connectivity": "Connection", "device_power": "Battery", "bridge_home": "Home",
	}
	label := labels[kind]
	if label == "" {
		label = strings.ReplaceAll(kind, "_", " ")
	}
	name, location := item.Name(), ""
	nameFromPlace := kind == hue.KindRoom || kind == hue.KindZone || kind == "bridge_home"
	related := make(map[hue.Reference]bool)
	for current := item; current != nil && !related[resourceRef(current)]; current = cache[current.Reference("owner")] {
		related[resourceRef(current)] = true
		currentKind, currentName := current.Text("type"), current.Name()
		if currentKind == "bridge_home" && currentName == "" {
			currentName = "Home"
		}
		if name == "" {
			name = currentName
			nameFromPlace = currentKind == hue.KindRoom || currentKind == hue.KindZone || currentKind == "bridge_home"
		}
		if group := cache[current.Reference("group")]; group.Name() != "" {
			location = group.Name()
		}
		if currentKind == hue.KindRoom || currentKind == hue.KindZone || currentKind == "bridge_home" {
			location = currentName
			break
		}
	}
	if location == "" && kind != hue.KindRoom && kind != hue.KindZone && kind != hue.KindGroupedLight {
		rooms, zones := map[string]bool{}, map[string]bool{}
		for _, group := range cache {
			groupKind := group.Text("type")
			if groupKind != hue.KindRoom && groupKind != hue.KindZone || group.Name() == "" {
				continue
			}
			for _, member := range append(group.References("children"), group.References("services")...) {
				if related[member] {
					if groupKind == hue.KindRoom {
						rooms[group.Name()] = true
					} else {
						zones[group.Name()] = true
					}
				}
			}
		}
		if len(rooms) == 0 {
			rooms = zones
		}
		var places []string
		for name := range rooms {
			places = append(places, name)
		}
		sort.Strings(places)
		location = strings.Join(places, ", ")
	}
	if name == "" {
		name = "(unnamed)"
	}
	if nameFromPlace && name == location {
		location = ""
	}
	if kind != "bridge_home" || name != "Home" {
		label += " " + name
	}
	if kind == "button" {
		if id := field(item, "metadata", "control_id"); id != "-" {
			label += " #" + id
		}
	}
	if location != "" {
		label += " in " + location
	}
	return label
}

func eventField(r hue.Resource, keys ...string) json.RawMessage {
	for _, key := range keys[:len(keys)-1] {
		var nested hue.Resource
		_ = json.Unmarshal(r[key], &nested)
		r = nested
	}
	return r[keys[len(keys)-1]]
}

func eventChanges(r hue.Resource) []string {
	var changes []string
	handled := map[string]bool{"id": true, "type": true, "id_v1": true, "owner": true, "service_id": true}
	add := func(value string, keys ...string) {
		if eventField(r, keys...) != nil {
			changes = append(changes, value)
			handled[keys[0]] = true
		}
	}
	add(switchState(eventField(r, "on", "on"), "on", "off"), "on", "on")
	add("brightness "+brightness(r), "dimming", "brightness")
	add(switchState(r["enabled"], "enabled", "disabled"), "enabled")
	if value := field(r, "color_temperature", "mirek"); value != "-" {
		if mirek, err := strconv.ParseFloat(value, 64); err == nil && mirek > 0 {
			add(fmt.Sprintf("color temperature %.0f K", 1_000_000/mirek), "color_temperature", "mirek")
		}
	}
	add("color x="+field(r, "color", "xy", "x")+" y="+field(r, "color", "xy", "y"), "color", "xy")
	add("name "+strconv.Quote(r.Name()), "metadata", "name")
	add("name "+strconv.Quote(r.Name()), "name")
	add("scene "+sceneStatus(r), "status", "active")
	if !handled["status"] && field(r, "status") != "-" {
		add("status "+strings.ReplaceAll(field(r, "status"), "_", " "), "status")
	}
	add("state "+strings.ReplaceAll(field(r, "state"), "_", " "), "state")
	add("health "+strings.ReplaceAll(field(r, "health"), "_", " "), "health")
	motionPath := []string{"motion", "motion"}
	if eventField(r, "motion", "motion_report", "motion") != nil {
		motionPath = []string{"motion", "motion_report", "motion"}
	}
	if string(eventField(r, "motion", "motion_valid")) == "false" {
		add("motion unavailable", "motion", "motion_valid")
	} else {
		add(switchState(eventField(r, motionPath...), "motion detected", "no motion"), motionPath...)
	}
	temperaturePath := []string{"temperature", "temperature"}
	if eventField(r, "temperature", "temperature_report", "temperature") != nil {
		temperaturePath = []string{"temperature", "temperature_report", "temperature"}
	}
	if string(eventField(r, "temperature", "temperature_valid")) == "false" {
		add("temperature unavailable", "temperature", "temperature_valid")
	} else {
		add("temperature "+field(r, temperaturePath...)+" C", temperaturePath...)
	}
	if eventField(r, "button", "button_report", "event") != nil {
		add(strings.ReplaceAll(field(r, "button", "button_report", "event"), "_", " "), "button", "button_report", "event")
	} else {
		add(strings.ReplaceAll(field(r, "button", "last_event"), "_", " "), "button", "last_event")
	}
	add(field(r, "power_state", "battery_level")+"% remaining", "power_state", "battery_level")
	var other []string
	for key := range r {
		if !handled[key] {
			other = append(other, key)
		}
	}
	sort.Strings(other)
	for _, key := range other {
		changes = append(changes, strings.ReplaceAll(key, "_", " ")+" changed")
	}
	return changes
}
