package hue

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// Hue API v2 resource types supported by this CLI.
const (
	KindLight         = "light"
	KindRoom          = "room"
	KindZone          = "zone"
	KindGroupedLight  = "grouped_light"
	KindScene         = "scene"
	KindMotionArea    = "motion_area_configuration"
	KindEntertainment = "entertainment_configuration"
)

// KindBridgeHome owns the grouped light that controls every light.
const KindBridgeHome = "bridge_home"

var idPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

var errNoGroupedLight = errors.New("group has no grouped_light service")

// ValidID reports whether id is a Hue API v2 resource UUID.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// List returns all resources of kind, sorted by ID.
func (c *Client) List(ctx context.Context, kind string) ([]Resource, error) {
	items, err := c.resources(ctx, http.MethodGet, kind, "", nil)
	if err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Text("id") < items[j].Text("id") })
	return items, nil
}

// Snapshot reads all resource types once, for event-stream name and owner context.
func (c *Client) Snapshot(ctx context.Context) ([]Resource, error) {
	return c.resources(ctx, http.MethodGet, "", "", nil)
}

// Get returns one resource. Rooms and zones include their grouped_light state.
func (c *Client) Get(ctx context.Context, kind, id string) (Resource, error) {
	result, err := c.get(ctx, kind, id)
	if err != nil || (kind != KindRoom && kind != KindZone) {
		return result, err
	}
	serviceID, err := groupedLightID(result)
	if errors.Is(err, errNoGroupedLight) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	state, err := c.get(ctx, KindGroupedLight, serviceID)
	if err != nil {
		return nil, err
	}
	result[KindGroupedLight], err = json.Marshal(state)
	if err != nil {
		return nil, errors.New("cannot encode group state")
	}
	return result, nil
}

func (c *Client) get(ctx context.Context, kind, id string) (Resource, error) {
	if !ValidID(id) {
		return nil, errors.New("invalid Hue resource ID")
	}
	id = strings.ToLower(id)
	result, err := c.resources(ctx, http.MethodGet, kind, id, nil)
	if err != nil {
		return nil, err
	}
	if len(result) != 1 || result[0].Text("id") != id || result[0].Text("type") != kind {
		return nil, errors.New("bridge did not return the requested resource")
	}
	return result[0], nil
}

// State is a light or group update. Nil fields are left unchanged.
type State struct {
	On         *bool
	Brightness *float64
}

// Validate rejects empty updates and brightness outside 0..100.
func (s State) Validate() error {
	if s.On == nil && s.Brightness == nil {
		return errors.New("set requires --on, --off and/or --brightness")
	}
	if b := s.Brightness; b != nil && (math.IsNaN(*b) || math.IsInf(*b, 0) || *b < 0 || *b > 100) {
		return errors.New("--brightness must be a finite number from 0 to 100")
	}
	return nil
}

// StateUpdate is a validated state write to a light or grouped_light.
type StateUpdate struct {
	kind, id string
	body     map[string]any
}

// SetState updates a light or grouped_light. Rooms and zones update their
// single grouped_light service; the container itself is never written.
func (c *Client) SetState(ctx context.Context, kind, id string, s State) error {
	update, err := c.PrepareState(ctx, kind, id, s)
	if err != nil {
		return err
	}
	return c.ApplyState(ctx, update)
}

// PrepareState validates a state change and finds the resource that receives
// it, reading a room or zone to find its grouped_light. It never writes.
func (c *Client) PrepareState(ctx context.Context, kind, id string, s State) (StateUpdate, error) {
	if err := s.Validate(); err != nil {
		return StateUpdate{}, err
	}
	body := map[string]any{}
	if s.On != nil {
		body["on"] = map[string]bool{"on": *s.On}
	}
	if s.Brightness != nil {
		body["dimming"] = map[string]float64{"brightness": *s.Brightness}
	}
	switch kind {
	case KindLight, KindGroupedLight:
	case KindRoom, KindZone:
		group, err := c.get(ctx, kind, id)
		if err != nil {
			return StateUpdate{}, err
		}
		if id, err = groupedLightID(group); err != nil {
			return StateUpdate{}, err
		}
		kind = KindGroupedLight
	default:
		return StateUpdate{}, errors.New("only lights, rooms, zones and groups support on/off and brightness")
	}
	return StateUpdate{kind: kind, id: id, body: body}, nil
}

// ApplyState sends a prepared state update.
func (c *Client) ApplyState(ctx context.Context, u StateUpdate) error {
	return c.update(ctx, u.kind, u.id, u.body)
}

// ActivateScene recalls a scene with recall.action=active.
func (c *Client) ActivateScene(ctx context.Context, id string) error {
	return c.update(ctx, KindScene, id, map[string]any{"recall": map[string]string{"action": "active"}})
}

// SetMotionArea enables or disables an existing motion_area_configuration.
func (c *Client) SetMotionArea(ctx context.Context, id string, enabled bool) error {
	return c.update(ctx, KindMotionArea, id, map[string]bool{"enabled": enabled})
}

// StopEntertainment stops streaming to an active entertainment_configuration,
// whichever application started it.
func (c *Client) StopEntertainment(ctx context.Context, id string) error {
	return c.update(ctx, KindEntertainment, id, map[string]string{"action": "stop"})
}

func (c *Client) update(ctx context.Context, kind, id string, body any) error {
	if !ValidID(id) {
		return errors.New("invalid Hue resource ID")
	}
	id = strings.ToLower(id)
	result, err := c.resources(ctx, http.MethodPut, kind, id, body)
	if err != nil {
		return err
	}
	for _, item := range result {
		if item.Text("rid") == id && item.Text("rtype") == kind {
			return nil
		}
	}
	return errors.New("bridge did not acknowledge the requested resource; read state before retrying")
}

func groupedLightID(group Resource) (string, error) {
	var services []struct {
		ID   string `json:"rid"`
		Type string `json:"rtype"`
	}
	if len(group["services"]) != 0 && json.Unmarshal(group["services"], &services) != nil {
		return "", errors.New("group has no valid services")
	}
	id := ""
	for _, service := range services {
		if service.Type == KindGroupedLight {
			if !ValidID(service.ID) {
				return "", errors.New("group has an invalid grouped_light service")
			}
			if id != "" {
				return "", errors.New("group has multiple grouped_light services; select a groups ID explicitly")
			}
			id = strings.ToLower(service.ID)
		}
	}
	if id == "" {
		return "", errNoGroupedLight
	}
	return id, nil
}
