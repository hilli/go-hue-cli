package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/spf13/cobra"
)

func run(ctx context.Context, args []string, out, stderr io.Writer) error {
	root := newCommand(out, stderr)
	root.SetArgs(args)
	return root.ExecuteContext(ctx)
}

func newCommand(out, stderr io.Writer) *cobra.Command {
	var selected string
	var jsonMode bool
	root := &cobra.Command{
		Use: "hue-cli", Short: "Control Philips Hue lights, groups, scenes and motion-aware zones",
		Long:          "Control Hue API v2 resources by stable ID. Human-readable by default; use --json for agents.\nSettings and credentials live in ~/.config/hue-cli (0700 directory, 0600 config.json).",
		SilenceErrors: true, SilenceUsage: true,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	root.SetOut(out)
	root.SetErr(stderr)
	root.PersistentFlags().StringVar(&selected, "bridge", "", "Paired bridge ID (required when multiple are paired)")
	root.PersistentFlags().BoolVar(&jsonMode, "json", false, "Emit deterministic JSON instead of human-readable output")
	_ = root.RegisterFlagCompletionFunc("bridge", func(_ *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
		path, err := configPath()
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		cfg, err := loadSettings(path)
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		var values []string
		for _, b := range cfg.Bridges {
			if strings.HasPrefix(b.ID, prefix) {
				values = append(values, b.ID+"\t"+b.Address)
			}
		}
		sort.Strings(values)
		return values, cobra.ShellCompDirectiveNoFileComp
	})
	invoke := func(cmd *cobra.Command, args []string) error {
		return execute(cmd.Context(), args, selected, func(value any) error {
			if jsonMode {
				return output(out, value)
			}
			return humanOutput(out, value)
		}, stderr)
	}
	for _, name := range []string{"discover", "bridges"} {
		cmd := &cobra.Command{Use: name, Args: cobra.NoArgs}
		if name == "discover" {
			cmd.Short = "Discover local Hue bridges via mDNS (5 seconds)"
		} else {
			cmd.Short = "List paired bridges without exposing credentials"
		}
		cmd.RunE = func(cmd *cobra.Command, _ []string) error { return invoke(cmd, []string{cmd.Name()}) }
		root.AddCommand(cmd)
	}
	var address string
	pairCmd := &cobra.Command{
		Use: "pair --address IP[:PORT]", Short: "Pair after pressing the physical bridge link button",
		Long: "Pair on a trusted network after pressing the physical link button. Trusts the HTTPS certificate on first use and pins it for later requests. Re-pair explicitly to change an address or certificate.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return invoke(cmd, []string{"pair", "--address", address})
		},
	}
	pairCmd.Flags().StringVar(&address, "address", "", "Bridge IP address, optionally with HTTPS port")
	root.AddCommand(pairCmd)
	for _, name := range []string{"lights", "rooms", "zones", "groups", "scenes", "motion-zones"} {
		parent := &cobra.Command{
			Use: name, Short: "Manage " + name, Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
		}
		if name == "motion-zones" {
			parent.Long = "List, inspect, enable or disable existing Hue motion_area_configuration resources.\nRequires bridge/firmware support and zones already created in the Hue app.\nThis does not toggle individual motion sensors or create local automation."
		}
		actions := []string{"list", "get"}
		switch name {
		case "scenes":
			actions = append(actions, "activate")
		case "motion-zones":
			actions = append(actions, "enable", "disable")
		default:
			actions = append(actions, "set")
		}
		for _, action := range actions {
			cmd := &cobra.Command{Use: action, Short: strings.ToUpper(action[:1]) + action[1:] + " " + name, Args: cobra.NoArgs}
			if action != "list" {
				cmd.Use += " ID"
				cmd.Args = cobra.ExactArgs(1)
				cmd.ValidArgsFunction = resourceCompletion(resourceKinds[name], &selected)
			}
			if action == "set" {
				cmd.Flags().String("on", "", "Set on/off: true or false (explicit value required)")
				cmd.Flags().String("brightness", "", "Set brightness from 0 to 100; does not implicitly turn on")
				_ = cmd.RegisterFlagCompletionFunc("on", cobra.FixedCompletions([]string{"true", "false"}, cobra.ShellCompDirectiveNoFileComp))
			}
			cmd.RunE = func(cmd *cobra.Command, args []string) error {
				call := append([]string{cmd.Parent().Name(), cmd.Name()}, args...)
				if cmd.Name() == "set" {
					for _, flag := range []string{"on", "brightness"} {
						if cmd.Flags().Changed(flag) {
							value, _ := cmd.Flags().GetString(flag)
							call = append(call, "--"+flag+"="+value)
						}
					}
				}
				return invoke(cmd, call)
			}
			parent.AddCommand(cmd)
		}
		root.AddCommand(parent)
	}
	return root
}

func resourceCompletion(kind string, selected *string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		path, err := configPath()
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		cfg, err := loadSettings(path)
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		b, err := selectBridge(cfg, *selected)
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Second)
		defer cancel()
		c := newClient(b, nil)
		defer c.close()
		items, err := c.resources(ctx, "GET", kind, "", nil)
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		var values []string
		for _, item := range items {
			id := item.text("id")
			name := resourceName(item)
			if resourceIDPattern.MatchString(id) && strings.HasPrefix(id, prefix) {
				values = append(values, id+"\t"+printable(name))
			}
		}
		sort.Strings(values)
		return values, cobra.ShellCompDirectiveNoFileComp
	}
}

func resourceName(item resource) string {
	var metadata struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(item["metadata"], &metadata)
	return metadata.Name
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func humanOutput(out io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return errors.New("cannot render result")
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	if len(data) > 0 && data[0] == '[' {
		var items []resource
		if json.Unmarshal(data, &items) != nil {
			return errors.New("cannot render resource list")
		}
		if len(items) == 0 {
			_, err = fmt.Fprintln(w, "No resources found.")
		} else {
			_, err = fmt.Fprintln(w, "ID\tNAME\tTYPE\tON\tBRIGHTNESS\tENABLED\tOWNER\tADDRESS")
			for _, item := range items {
				if err != nil {
					break
				}
				_, err = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					printable(item.text("id")), printable(resourceName(item)), printable(item.text("type")),
					nestedValue(item["on"], "on"), nestedValue(item["dimming"], "brightness"),
					scalarValue(item["enabled"]), nestedValue(item["owner"], "rid"), printable(item.text("address")))
			}
		}
	} else {
		var item resource
		if json.Unmarshal(data, &item) != nil {
			return errors.New("cannot render resource")
		}
		keys := make([]string, 0, len(item))
		for key := range item {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if _, err = fmt.Fprintf(w, "%s\t%s\n", printable(key), scalarValue(item[key])); err != nil {
				break
			}
		}
	}
	if err != nil {
		return errors.New("cannot write human-readable output")
	}
	if err := w.Flush(); err != nil {
		return errors.New("cannot write human-readable output")
	}
	return nil
}

func nestedValue(raw json.RawMessage, key string) string {
	var obj resource
	_ = json.Unmarshal(raw, &obj)
	return scalarValue(obj[key])
}

func scalarValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "-"
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return printable(s)
	}
	return printable(string(raw))
}
