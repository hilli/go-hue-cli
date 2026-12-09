package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var resourceIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

var resourceKinds = map[string]string{
	"lights": "light", "rooms": "room", "zones": "zone", "groups": "grouped_light",
	"scenes": "scene", "motion-zones": "motion_area_configuration",
}

func flags(name string) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	return f
}

func output(w io.Writer, value any) error {
	if err := json.NewEncoder(w).Encode(value); err != nil {
		return errors.New("cannot write JSON output")
	}
	return nil
}

func execute(ctx context.Context, args []string, selected string, emit func(any) error, stderr io.Writer) error {
	if selected != "" && !bridgeIDPattern.MatchString(selected) {
		return errors.New("--bridge must be a lowercase 16-character Hue bridge ID")
	}
	if args[0] == "discover" {
		if len(args) != 1 || selected != "" {
			return errors.New("usage: hue-cli discover")
		}
		result, err := discover(ctx)
		if err != nil {
			return err
		}
		return emit(result)
	}
	path, err := configPath()
	if err != nil {
		return err
	}
	cfg, err := loadSettings(path)
	if err != nil {
		return err
	}
	switch args[0] {
	case "pair":
		f := flags("pair")
		address := f.String("address", "", "bridge IP address")
		if f.Parse(args[1:]) != nil || f.NArg() != 0 || !validAddress(*address) || selected != "" {
			return errors.New("usage: hue-cli pair --address IP[:PORT]")
		}
		// Reject unsafe storage before creating a bridge credential.
		if err := prepareStorage(path); err != nil {
			return err
		}
		fmt.Fprintln(stderr, "Pairing trusts the bridge certificate on first use; use a trusted network and press the bridge link button.")
		b, err := pair(ctx, *address)
		if err != nil {
			return err
		}
		replaced := false
		for i := range cfg.Bridges {
			if cfg.Bridges[i].ID == b.ID {
				cfg.Bridges[i], replaced = b, true
			}
		}
		if !replaced {
			cfg.Bridges = append(cfg.Bridges, b)
		}
		sort.Slice(cfg.Bridges, func(i, j int) bool { return cfg.Bridges[i].ID < cfg.Bridges[j].ID })
		if err := saveSettings(path, cfg); err != nil {
			return fmt.Errorf("paired but could not persist credentials: %w; pair again after fixing storage", err)
		}
		return emit(map[string]any{"id": b.ID, "address": b.Address, "paired": true})
	case "bridges":
		if len(args) != 1 || selected != "" {
			return errors.New("usage: hue-cli bridges")
		}
		result := make([]discoveredBridge, 0, len(cfg.Bridges))
		for _, b := range cfg.Bridges {
			result = append(result, discoveredBridge{ID: b.ID, Address: b.Address})
		}
		sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
		return emit(result)
	}
	kind := resourceKinds[args[0]]
	if kind == "" || len(args) < 2 {
		return errors.New("unknown or incomplete command; use hue-cli --help")
	}
	action := args[1]
	id, method := "", "GET"
	var body any
	if action == "list" {
		if len(args) != 2 {
			return errors.New("list accepts no arguments")
		}
	} else {
		if len(args) < 3 || !resourceIDPattern.MatchString(args[2]) {
			return errors.New("provide an exact Hue v2 resource UUID after the action")
		}
		id = strings.ToLower(args[2])
		switch {
		case action == "get" && len(args) == 3:
		case action == "set" && (kind == "light" || kind == "room" || kind == "zone" || kind == "grouped_light"):
			body, err = parseState(args[3:])
			if err != nil {
				return err
			}
			method = "PUT"
		case action == "activate" && kind == "scene" && len(args) == 3:
			method, body = "PUT", map[string]any{"recall": map[string]string{"action": "active"}}
		case (action == "enable" || action == "disable") && kind == "motion_area_configuration" && len(args) == 3:
			method, body = "PUT", map[string]bool{"enabled": action == "enable"}
		default:
			return errors.New("unsupported action or extra arguments; use hue-cli --help")
		}
	}
	b, err := selectBridge(cfg, selected)
	if err != nil {
		return err
	}
	c := newClient(b, nil)
	defer c.close()
	requestKind, requestID := kind, id
	if method == "PUT" && (kind == "room" || kind == "zone") {
		room, err := getResource(ctx, c, kind, id)
		if err != nil {
			return err
		}
		requestKind = "grouped_light"
		requestID, err = groupedLightID(room)
		if err != nil {
			return err
		}
	}
	if method == "GET" && id != "" {
		result, err := getResource(ctx, c, kind, id)
		if err != nil {
			return err
		}
		if kind == "room" || kind == "zone" {
			serviceID, err := groupedLightID(result)
			if err != nil {
				return err
			}
			state, err := getResource(ctx, c, "grouped_light", serviceID)
			if err != nil {
				return err
			}
			result["grouped_light"], err = json.Marshal(state)
			if err != nil {
				return errors.New("cannot encode group state")
			}
		}
		return emit(result)
	}
	result, err := c.resources(ctx, method, requestKind, requestID, body)
	if err != nil {
		return err
	}
	if method == "PUT" {
		acknowledged := false
		for _, item := range result {
			if item.text("rid") == requestID && item.text("rtype") == requestKind {
				acknowledged = true
			}
		}
		if !acknowledged {
			return errors.New("bridge did not acknowledge the requested resource; read state before retrying")
		}
		return emit(map[string]any{"id": id, "type": kind, "accepted": true})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].text("id") < result[j].text("id") })
	return emit(result)
}

func groupedLightID(group resource) (string, error) {
	var services []struct {
		ID   string `json:"rid"`
		Type string `json:"rtype"`
	}
	if json.Unmarshal(group["services"], &services) != nil {
		return "", errors.New("group has no valid services")
	}
	id := ""
	for _, service := range services {
		if service.Type == "grouped_light" && resourceIDPattern.MatchString(service.ID) {
			if id != "" {
				return "", errors.New("group has multiple grouped_light services; select a groups ID explicitly")
			}
			id = service.ID
		}
	}
	if id == "" {
		return "", errors.New("group has no grouped_light service")
	}
	return id, nil
}

func getResource(ctx context.Context, c *client, kind, id string) (resource, error) {
	result, err := c.resources(ctx, "GET", kind, id, nil)
	if err != nil {
		return nil, err
	}
	if len(result) != 1 || result[0].text("id") != id || result[0].text("type") != kind {
		return nil, errors.New("bridge did not return the requested resource")
	}
	return result[0], nil
}

func parseState(args []string) (map[string]any, error) {
	f := flags("set")
	on := f.String("on", "", "true or false")
	brightness := f.String("brightness", "", "0..100")
	if f.Parse(args) != nil || f.NArg() != 0 {
		return nil, errors.New("invalid set flags; use --on true|false and/or --brightness 0..100")
	}
	body := map[string]any{}
	var parseErr error
	f.Visit(func(item *flag.Flag) {
		switch item.Name {
		case "on":
			if *on != "true" && *on != "false" {
				parseErr = errors.New("--on must be exactly true or false")
				return
			}
			body["on"] = map[string]bool{"on": *on == "true"}
		case "brightness":
			n, err := strconv.ParseFloat(*brightness, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 100 {
				parseErr = errors.New("--brightness must be a finite number from 0 to 100")
				return
			}
			body["dimming"] = map[string]float64{"brightness": n}
		}
	})
	if parseErr != nil {
		return nil, parseErr
	}
	if len(body) == 0 {
		return nil, errors.New("set requires --on and/or --brightness")
	}
	return body, nil
}
