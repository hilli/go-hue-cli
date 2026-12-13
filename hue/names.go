package hue

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// Named identifies a resource for name resolution and completion.
type Named struct {
	ID   string
	Name string
	// Qualified includes the containing room or zone, when known.
	Qualified string
	Location  string
	PlaceType string
	// Aliases contains only unambiguous, terminal-safe names.
	Aliases  []string
	Resource Resource
}

func (n Named) names() []string {
	var names []string
	for _, name := range []string{n.Name, n.Qualified} {
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

var nouns = map[string]string{
	KindLight: "light", KindRoom: "room", KindZone: "zone", KindGroupedLight: "grouped light",
	KindScene: "scene", KindMotionArea: "motion-aware zone", KindEntertainment: "entertainment area",
}

// Named lists resources of kind with their names and unambiguous labels.
// Scenes are also qualified by their room or zone name.
func (c *Client) Named(ctx context.Context, kind string) ([]Named, error) {
	items, err := c.List(ctx, kind)
	if err != nil {
		return nil, err
	}
	return c.Describe(ctx, kind, items)
}

// Describe resolves human context without adding fields to the raw resources.
// Grouped lights take their owner's name: a room or zone name, qualified as
// room/NAME or zone/NAME, or "Home" for the bridge-wide group.
func (c *Client) Describe(ctx context.Context, kind string, items []Resource) ([]Named, error) {
	var groups []Resource
	needsPlaces := false
	for _, item := range items {
		needsPlaces = needsPlaces || item.Reference("group").ID != "" ||
			((kind == KindLight || kind == KindGroupedLight) && item.Reference("owner").ID != "")
	}
	if needsPlaces && (kind == KindScene || kind == KindMotionArea || kind == KindLight || kind == KindGroupedLight) {
		kinds := []string{KindRoom}
		if kind != KindLight {
			kinds = append(kinds, KindZone)
		}
		for _, groupKind := range kinds {
			list, err := c.List(ctx, groupKind)
			if err != nil {
				return nil, fmt.Errorf("resolve %s names: %w", groupKind, err)
			}
			groups = append(groups, list...)
		}
	}
	result := make([]Named, 0, len(items))
	for _, item := range items {
		n := Named{ID: item.Text("id"), Name: item.Name(), Resource: item}
		if kind == KindGroupedLight {
			result = append(result, groupOwner(n, groups))
			continue
		}
		var places []string
		for _, group := range groups {
			ref := item.Reference("group")
			member := ref.ID == group.Text("id") && ref.Type == group.Text("type")
			if kind == KindLight {
				for _, child := range group.References("children") {
					member = member || child == item.Reference("owner") ||
						(child.ID == n.ID && child.Type == KindLight)
				}
			}
			if member && group.Name() != "" {
				places = append(places, group.Name())
				n.PlaceType = group.Text("type")
			}
		}
		sort.Strings(places)
		n.Location = strings.Join(places, ", ")
		if n.Location != "" && n.Name != "" {
			n.Qualified = n.Location + "/" + n.Name
		}
		result = append(result, n)
	}
	for i := range result {
		for _, name := range result[i].names() {
			// Check case-folded uniqueness, including collisions with qualified names.
			matches := 0
			for _, other := range result {
				for _, alias := range other.names() {
					if strings.EqualFold(name, alias) {
						matches++
						break
					}
				}
			}
			if matches == 1 && !ValidID(name) && Printable(name) == name {
				result[i].Aliases = append(result[i].Aliases, name)
			}
		}
	}
	return result, nil
}

// groupOwner names a grouped light after its owner. An unresolved owner leaves
// Name empty so it can only be addressed by ID.
func groupOwner(n Named, places []Resource) Named {
	owner := n.Resource.Reference("owner")
	n.PlaceType = owner.Type
	if owner.Type == KindBridgeHome {
		n.Name = "Home"
		return n
	}
	for _, place := range places {
		if place.Text("id") == owner.ID && place.Text("type") == owner.Type && place.Name() != "" {
			n.Name = place.Name()
			n.Qualified = owner.Type + "/" + n.Name
		}
	}
	return n
}

// Match returns resources whose name or qualified name equals ref exactly,
// or, when none do, case-insensitively.
func Match(items []Named, ref string) []Named {
	for _, equal := range []func(string, string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
		var matches []Named
		for _, item := range items {
			for _, name := range item.names() {
				if equal(name, ref) {
					matches = append(matches, item)
					break
				}
			}
		}
		if len(matches) > 0 {
			return matches
		}
	}
	return nil
}

// Resolve returns the resource ID for an ID or a unique name. It never writes,
// and reports every candidate ID when a name is ambiguous.
func (c *Client) Resolve(ctx context.Context, kind, ref string) (string, error) {
	if ValidID(ref) {
		return strings.ToLower(ref), nil
	}
	named, err := c.ResolveNamed(ctx, kind, ref)
	return named.ID, err
}

// ResolveNamed also resolves IDs to names for human confirmations before writing.
func (c *Client) ResolveNamed(ctx context.Context, kind, ref string) (Named, error) {
	targets, err := c.ResolveAll(ctx, kind, []string{ref}, true)
	if err != nil {
		return Named{}, err
	}
	return targets[0], nil
}

// ResolveAll resolves every ref from a single listing before anything can be
// written, so an unknown or ambiguous ref fails the whole command. IDs must
// exist. Refs that resolve to the same resource are returned once, in order.
// Without names, only IDs match and no room/zone context is read.
func (c *Client) ResolveAll(ctx context.Context, kind string, refs []string, names bool) ([]Named, error) {
	for _, ref := range refs {
		if strings.TrimSpace(ref) == "" {
			return nil, fmt.Errorf("%s name must not be empty", nouns[kind])
		}
	}
	var items []Named
	if names {
		var err error
		if items, err = c.Named(ctx, kind); err != nil {
			return nil, err
		}
	} else {
		listed, err := c.List(ctx, kind)
		if err != nil {
			return nil, err
		}
		for _, item := range listed {
			items = append(items, Named{ID: item.Text("id"), Resource: item})
		}
	}
	var targets []Named
	var errs []error
	seen := map[string]bool{}
	for _, ref := range refs {
		n, err := resolveIn(items, kind, ref)
		if err != nil {
			errs = append(errs, err)
		} else if !seen[n.ID] {
			seen[n.ID] = true
			targets = append(targets, n)
		}
	}
	if len(refs) > 1 && len(errs) > 0 {
		errs = append([]error{fmt.Errorf("%d of %d %s targets could not be resolved; nothing was changed", len(errs), len(refs), nouns[kind])}, errs...)
	}
	return targets, errors.Join(errs...)
}

func resolveIn(items []Named, kind, ref string) (Named, error) {
	if ValidID(ref) {
		for _, item := range items {
			if strings.EqualFold(item.ID, ref) {
				return item, nil
			}
		}
		return Named{}, fmt.Errorf("%s ID %s not found; list resources to find current IDs", nouns[kind], strings.ToLower(ref))
	}
	matches := Match(items, ref)
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return Named{}, fmt.Errorf("no %s named %q (names match exactly, then case-insensitively)", nouns[kind], ref)
	}
	label := func(n Named) string {
		if n.Qualified != "" {
			return n.Qualified
		}
		return n.Name
	}
	sort.Slice(matches, func(i, j int) bool {
		if label(matches[i]) != label(matches[j]) {
			return label(matches[i]) < label(matches[j])
		}
		return matches[i].ID < matches[j].ID
	})
	qualified := "ROOM/NAME"
	if kind == KindGroupedLight {
		qualified = "room/NAME or zone/NAME"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s name %q is ambiguous (%d matches); nothing was changed. Use a qualified name (%s) or an ID:", nouns[kind], ref, len(matches), qualified)
	for _, m := range matches {
		if len(m.Aliases) != 0 {
			fmt.Fprintf(&b, "\n  %q", m.Aliases[len(m.Aliases)-1])
		} else {
			fmt.Fprintf(&b, "\n  %s  %s", m.ID, Printable(label(m)))
		}
	}
	return Named{}, errors.New(b.String())
}

// Printable replaces control characters, so bridge-supplied names cannot
// alter terminal output or completion records.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}
