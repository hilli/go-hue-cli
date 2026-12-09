package hue

import (
	"context"
	"encoding/json"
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
	// Qualified is "ROOM/SCENE" for scenes whose room or zone is known.
	Qualified string
	// Label is the first of Name and Qualified that is unique
	// (case-insensitively) among resources of the same kind, or "".
	Label string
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
	KindScene: "scene", KindMotionArea: "motion-aware zone",
}

// Named lists resources of kind with their names and unambiguous labels.
// Scenes are also qualified by their room or zone name.
func (c *Client) Named(ctx context.Context, kind string) ([]Named, error) {
	items, err := c.List(ctx, kind)
	if err != nil {
		return nil, err
	}
	groups := map[string]string{}
	if kind == KindScene {
		for _, groupKind := range []string{KindRoom, KindZone} {
			list, err := c.List(ctx, groupKind)
			if err != nil {
				return nil, err
			}
			for _, group := range list {
				groups[group.Text("id")] = group.Name()
			}
		}
	}
	result := make([]Named, 0, len(items))
	counts := map[string]int{}
	for _, item := range items {
		n := Named{ID: item.Text("id"), Name: item.Name()}
		var group struct {
			ID string `json:"rid"`
		}
		_ = json.Unmarshal(item["group"], &group)
		if name := groups[strings.ToLower(group.ID)]; kind == KindScene && name != "" && n.Name != "" {
			n.Qualified = name + "/" + n.Name
		}
		for _, name := range n.names() {
			counts[strings.ToLower(name)]++
		}
		result = append(result, n)
	}
	for i := range result {
		for _, name := range result[i].names() {
			// A label must resolve back to this resource exactly as inserted.
			if counts[strings.ToLower(name)] == 1 && !ValidID(name) && Printable(name) == name {
				result[i].Label = name
				break
			}
		}
	}
	return result, nil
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
	if strings.TrimSpace(ref) == "" {
		return "", fmt.Errorf("%s name must not be empty", nouns[kind])
	}
	if kind == KindGroupedLight {
		return "", errors.New("grouped_light services have no names; use a groups ID, or a rooms or zones name")
	}
	items, err := c.Named(ctx, kind)
	if err != nil {
		return "", err
	}
	matches := Match(items, ref)
	switch len(matches) {
	case 1:
		return matches[0].ID, nil
	case 0:
		return "", fmt.Errorf("no %s named %q (names match exactly, then case-insensitively)", nouns[kind], ref)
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
	var b strings.Builder
	fmt.Fprintf(&b, "%s name %q is ambiguous (%d matches); nothing was changed. Use an ID", nouns[kind], ref, len(matches))
	if kind == KindScene {
		b.WriteString(" or a unique ROOM/SCENE name")
	}
	b.WriteString(":")
	for _, m := range matches {
		fmt.Fprintf(&b, "\n  %s  %s", m.ID, Printable(label(m)))
	}
	return "", errors.New(b.String())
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
