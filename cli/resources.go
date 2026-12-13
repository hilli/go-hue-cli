package cli

import (
	"context"
	"errors"
	"fmt"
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
	{"entertainment-areas", hue.KindEntertainment},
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
		case hue.KindEntertainment:
			parent.Long = "List, inspect or stop existing Hue entertainment_configuration resources (entertainment areas).\nStopping ends an active stream, such as a TV sync box or PC app, whichever application started it.\nThis does not create, edit or start entertainment areas."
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
		case hue.KindEntertainment:
			actions = append(actions, "stop")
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
	// Lights, rooms, zones and groups take several targets for get and set.
	multi := (action == "get" || action == "set") && spec.kind != hue.KindScene && spec.kind != hue.KindMotionArea && spec.kind != hue.KindEntertainment
	cmd.Use += " " + arg
	cmd.Args = cobra.ExactArgs(1)
	if multi {
		cmd.Use += "..."
		cmd.Args = cobra.MinimumNArgs(1)
		cmd.Long = "Accepts one or more targets. Every target is resolved before anything is read or changed."
		if action == "set" {
			cmd.Long += "\nChanges are then sent one target at a time; a failure stops the remaining targets\nand exits non-zero after reporting which targets were accepted."
		}
	}
	cmd.ValidArgsFunction = a.completeResources(spec.kind, agent, multi)
	if action == "set" {
		cmd.Flags().Bool("on", false, "Switch on")
		cmd.Flags().Bool("off", false, "Switch off")
		cmd.Flags().String("brightness", "", "Set brightness from 0 to 100; does not implicitly turn on")
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		var state hue.State
		if action == "set" {
			var err error
			if state, err = parseState(cmd, args); err != nil {
				return err
			}
		}
		if agent {
			for _, ref := range args {
				if !hue.ValidID(ref) {
					return errors.New("provide exact Hue v2 resource UUIDs; list resources to find IDs")
				}
			}
		}
		c, err := a.client()
		if err != nil {
			return err
		}
		defer c.Close()
		ctx := cmd.Context()
		human := !agent && !a.json
		var targets []hue.Named
		if !human && len(args) == 1 && hue.ValidID(args[0]) {
			targets = []hue.Named{{ID: strings.ToLower(args[0])}} // the bridge reports unknown IDs
		} else if targets, err = c.ResolveAll(ctx, spec.kind, args, !agent); err != nil {
			return err
		}
		run := targetRun{a: a, c: c, kind: spec.kind, agent: agent, human: human, many: len(args) > 1}
		switch action {
		case "get":
			return run.get(ctx, targets)
		case "set":
			return run.set(ctx, targets, state)
		}
		target := targets[0]
		switch action {
		case "activate":
			err = c.ActivateScene(ctx, target.ID)
		case "stop":
			err = c.StopEntertainment(ctx, target.ID)
		default:
			err = c.SetMotionArea(ctx, target.ID, action == "enable")
		}
		if err != nil {
			return err
		}
		if human {
			return humanConfirmation(a.out, target, action, state)
		}
		return a.emit(writeResult{Accepted: true, ID: target.ID, Type: spec.kind}, agent)
	}
	return cmd
}

// writeResult is the JSON result of one write. Several targets produce an
// array in argument order; Error is set when a target was not accepted.
type writeResult struct {
	Accepted bool   `json:"accepted"`
	Error    string `json:"error,omitempty"`
	ID       string `json:"id"`
	Type     string `json:"type"`
}

type targetRun struct {
	a                  *app
	c                  *hue.Client
	kind               string
	agent, human, many bool
}

func (r targetRun) label(n hue.Named) string {
	if r.human {
		return humanTarget(n)
	}
	return n.ID
}

func (r targetRun) labels(targets []hue.Named) string {
	var labels []string
	for _, t := range targets {
		labels = append(labels, r.label(t))
	}
	return strings.Join(labels, ", ")
}

// get reads every target before printing. One argument keeps the single
// object shape; several print an array or separate human summaries.
func (r targetRun) get(ctx context.Context, targets []hue.Named) error {
	resources := make([]hue.Resource, len(targets))
	for i, target := range targets {
		item, err := r.c.Get(ctx, r.kind, target.ID)
		if err != nil {
			if r.many {
				return fmt.Errorf("%s: %w", r.label(target), err)
			}
			return err
		}
		resources[i] = item
	}
	if r.human {
		for i, target := range targets {
			if i > 0 {
				if _, err := fmt.Fprintln(r.a.out); err != nil {
					return err
				}
			}
			target.Resource = resources[i]
			if err := humanResources(r.a.out, r.kind, []hue.Named{target}, true); err != nil {
				return err
			}
		}
		return nil
	}
	if !r.many {
		return r.a.emit(resources[0], r.agent)
	}
	return r.a.emit(resources, r.agent)
}

// set prepares every update, including room and zone service lookups, before
// the first write. Writes are sequential and stop at the first failure.
func (r targetRun) set(ctx context.Context, targets []hue.Named, state hue.State) error {
	updates := make([]hue.StateUpdate, len(targets))
	for i, target := range targets {
		var err error
		if updates[i], err = r.c.PrepareState(ctx, r.kind, target.ID, state); err != nil {
			if r.many {
				return fmt.Errorf("%s: %w; nothing was changed", r.label(target), err)
			}
			return err
		}
	}
	results := make([]writeResult, len(targets))
	var failure error
	for i, target := range targets {
		results[i] = writeResult{ID: target.ID, Type: r.kind}
		if err := r.c.ApplyState(ctx, updates[i]); err != nil {
			results[i].Error = err.Error()
			failure = err
			if r.many {
				failure = fmt.Errorf("%s: %w", r.label(target), err)
				if rest := targets[i+1:]; len(rest) != 0 {
					failure = fmt.Errorf("%w; not attempted: %s", failure, r.labels(rest))
				}
				for j := i + 1; j < len(targets); j++ {
					results[j] = writeResult{Error: "not attempted after an earlier failure", ID: targets[j].ID, Type: r.kind}
				}
			}
			break
		}
		results[i].Accepted = true
		if r.human {
			if err := humanConfirmation(r.a.out, target, "set", state); err != nil {
				return err
			}
		}
	}
	if r.human {
		return failure
	}
	if !r.many {
		if failure != nil {
			return failure
		}
		return r.a.emit(results[0], r.agent)
	}
	if err := r.a.emit(results, r.agent); err != nil {
		return err
	}
	return failure
}

func parseState(cmd *cobra.Command, targets []string) (hue.State, error) {
	var state hue.State
	// A former "--on false" parses as --on plus a target named "false".
	for _, target := range targets {
		if target == "true" || target == "false" {
			return state, fmt.Errorf("--on and --off take no value; remove %q and use --on or --off", target)
		}
	}
	flags := cmd.Flags()
	if flags.Changed("on") && flags.Changed("off") {
		return state, errors.New("use either --on or --off, not both")
	}
	if flags.Changed("on") {
		if on, _ := flags.GetBool("on"); !on {
			return state, errors.New("--on takes no value; use --off to switch off")
		}
		on := true
		state.On = &on
	}
	if flags.Changed("off") {
		if off, _ := flags.GetBool("off"); !off {
			return state, errors.New("--off takes no value; use --on to switch on")
		}
		on := false
		state.On = &on
	}
	if flags.Changed("brightness") {
		value, _ := flags.GetString("brightness")
		n, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return state, errors.New("--brightness must be a finite number from 0 to 100")
		}
		state.Brightness = &n
	}
	return state, state.Validate()
}

// completeResources suggests named human targets or stable agent IDs, leaving
// out targets already given. It only reads.
func (a *app) completeResources(kind string, agent, multi bool) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 && !multi {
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
		given := map[string]bool{}
		for _, arg := range args {
			if hue.ValidID(arg) {
				given[strings.ToLower(arg)] = true
			} else if matches := hue.Match(items, arg); len(matches) == 1 {
				given[matches[0].ID] = true
			}
		}
		var rest []hue.Named
		for _, item := range items {
			if !given[item.ID] {
				rest = append(rest, item)
			}
		}
		return completionCandidates(rest, prefix, !agent), cobra.ShellCompDirectiveNoFileComp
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
