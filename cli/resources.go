package cli

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hilli/go-hue-cli/hue"
	"github.com/spf13/cobra"
)

type resourceSpec struct{ name, kind string }

var resourceSpecs = []resourceSpec{
	{"lights", hue.KindLight}, {"rooms", hue.KindRoom}, {"zones", hue.KindZone},
	{"groups", hue.KindGroupedLight}, {"scenes", hue.KindScene}, {"motion-zones", hue.KindMotionArea},
}

// resourceCommands builds the resource trees. Human commands accept names or
// IDs; agent commands accept exact IDs only and always print JSON.
func (a *app) resourceCommands(agent bool) []*cobra.Command {
	var commands []*cobra.Command
	for _, spec := range resourceSpecs {
		parent := &cobra.Command{
			Use: spec.name, Short: "Manage " + spec.name, Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
		}
		switch spec.kind {
		case hue.KindMotionArea:
			parent.Long = "List, inspect, enable or disable existing Hue motion_area_configuration resources.\nRequires bridge/firmware support and zones already created in the Hue app.\nThis does not toggle individual motion sensors or create local automation."
		case hue.KindGroupedLight:
			parent.Long = "Hue grouped_light services control every light in a room, zone or the whole home.\nAddress them by their room or zone name (room/NAME or zone/NAME when both share a name), Home, or ID."
			if agent {
				parent.Long = "Hue grouped_light services have no names; address them by ID. Each owner reference is its room, zone or bridge_home."
			}
		case hue.KindScene:
			if !agent {
				parent.Long = "Scenes are named per room or zone; use ROOM/SCENE when a scene name is ambiguous."
			}
		}
		arg := "NAME|ID"
		if agent {
			arg = "ID"
		}
		actions := []string{"list", "get"}
		switch spec.kind {
		case hue.KindScene:
			actions = append(actions, "activate")
		case hue.KindMotionArea:
			actions = append(actions, "enable", "disable")
		default:
			actions = append(actions, "set")
		}
		for _, action := range actions {
			parent.AddCommand(a.actionCommand(spec, action, arg, agent))
		}
		commands = append(commands, parent)
	}
	return commands
}

func (a *app) actionCommand(spec resourceSpec, action, arg string, agent bool) *cobra.Command {
	cmd := &cobra.Command{Use: action, Short: strings.ToUpper(action[:1]) + action[1:] + " " + spec.name, Args: cobra.NoArgs}
	if action == "list" {
		cmd.RunE = func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			defer c.Close()
			items, err := c.List(cmd.Context(), spec.kind)
			if err != nil {
				return err
			}
			if !agent && !a.json {
				named, err := c.Describe(cmd.Context(), spec.kind, items)
				if err != nil {
					return err
				}
				if (spec.kind == hue.KindRoom || spec.kind == hue.KindZone) && len(items) != 0 {
					groups, err := c.List(cmd.Context(), hue.KindGroupedLight)
					if err != nil {
						return err
					}
					for i := range named {
						for _, group := range groups {
							if group.Reference("owner") == (hue.Reference{ID: named[i].ID, Type: spec.kind}) {
								named[i].Resource, err = withGroupState(named[i].Resource, group)
								if err != nil {
									return err
								}
							}
						}
					}
				}
				return humanResources(a.out, spec.kind, named, false)
			}
			return a.emit(items, agent)
		}
		return cmd
	}
	cmd.Use += " " + arg
	cmd.Args = cobra.ExactArgs(1)
	cmd.ValidArgsFunction = a.completeResources(spec.kind, agent)
	if action == "set" {
		cmd.Flags().String("on", "", "Set on/off: true or false (explicit value required)")
		cmd.Flags().String("brightness", "", "Set brightness from 0 to 100; does not implicitly turn on")
		_ = cmd.RegisterFlagCompletionFunc("on", cobra.FixedCompletions([]string{"true", "false"}, cobra.ShellCompDirectiveNoFileComp))
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ref := args[0]
		if agent && !hue.ValidID(ref) {
			return errors.New("provide an exact Hue v2 resource UUID; list resources to find IDs")
		}
		var state hue.State
		if action == "set" {
			var err error
			if state, err = parseState(cmd); err != nil {
				return err
			}
		}
		c, err := a.client()
		if err != nil {
			return err
		}
		defer c.Close()
		ctx := cmd.Context()
		var id string
		var named hue.Named
		if agent || a.json {
			id, err = c.Resolve(ctx, spec.kind, ref)
		} else {
			named, err = c.ResolveNamed(ctx, spec.kind, ref)
			id = named.ID
		}
		if err != nil {
			return err
		}
		switch action {
		case "get":
			item, err := c.Get(ctx, spec.kind, id)
			if err != nil {
				return err
			}
			if !agent && !a.json {
				named.Resource = item
				return humanResources(a.out, spec.kind, []hue.Named{named}, true)
			}
			return a.emit(item, agent)
		case "set":
			err = c.SetState(ctx, spec.kind, id, state)
		case "activate":
			err = c.ActivateScene(ctx, id)
		default:
			err = c.SetMotionArea(ctx, id, action == "enable")
		}
		if err != nil {
			return err
		}
		if !agent && !a.json {
			return humanConfirmation(a.out, named, action, state)
		}
		return a.emit(map[string]any{"id": id, "type": spec.kind, "accepted": true}, agent)
	}
	return cmd
}

func parseState(cmd *cobra.Command) (hue.State, error) {
	var state hue.State
	if cmd.Flags().Changed("on") {
		value, _ := cmd.Flags().GetString("on")
		if value != "true" && value != "false" {
			return state, errors.New("--on must be exactly true or false")
		}
		on := value == "true"
		state.On = &on
	}
	if cmd.Flags().Changed("brightness") {
		value, _ := cmd.Flags().GetString("brightness")
		n, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return state, errors.New("--brightness must be a finite number from 0 to 100")
		}
		state.Brightness = &n
	}
	return state, state.Validate()
}

// completeResources suggests named human targets or stable agent IDs. It only reads.
func (a *app) completeResources(kind string, agent bool) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		c, err := a.client()
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		defer c.Close()
		ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Second)
		defer cancel()
		items, err := c.Named(ctx, kind)
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		return completionCandidates(items, prefix, !agent), cobra.ShellCompDirectiveNoFileComp
	}
}

func completionCandidates(items []hue.Named, prefix string, names bool) []string {
	var values []string
	for _, item := range items {
		if names {
			for _, alias := range item.Aliases {
				if candidate, ok := completionPrefix(alias, prefix); ok {
					description := item.Location
					if item.Resource.Text("type") == hue.KindGroupedLight {
						description = groupType(item)
					}
					if description == "" {
						description = item.Resource.Text("type")
					}
					values = append(values, candidate+"\t"+hue.Printable(description))
				}
			}
		}
		if (!names || prefix != "" || len(item.Aliases) == 0) && strings.HasPrefix(item.ID, prefix) {
			description := item.Qualified
			if description == "" {
				description = item.Name
			}
			if description == "" && item.Resource.Text("type") == hue.KindGroupedLight {
				description = displayName(item)
			}
			if description = hue.Printable(description); description != "" {
				values = append(values, item.ID+"\t"+description)
			} else {
				values = append(values, item.ID)
			}
		}
	}
	sort.Strings(values)
	return values
}

// Keep the typed prefix's case: shells may filter candidates case-sensitively
// even though Hue name resolution is case-insensitive.
func completionPrefix(name, prefix string) (string, bool) {
	n, p := []rune(name), []rune(prefix)
	if len(p) > len(n) || !strings.EqualFold(string(n[:len(p)]), prefix) {
		return "", false
	}
	return prefix + string(n[len(p):]), true
}
