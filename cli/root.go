// Package cli implements the hue-cli Cobra commands.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/hilli/go-hue-cli/hue"
	"github.com/spf13/cobra"
)

type app struct {
	out, errOut io.Writer
	bridge      string
	json        bool
}

// Execute runs hue-cli with args, writing results to out and progress to errOut.
func Execute(ctx context.Context, args []string, out, errOut io.Writer) error {
	root := NewRootCommand(out, errOut)
	root.SetArgs(args)
	return root.ExecuteContext(ctx)
}

// NewRootCommand builds the hue-cli command tree.
func NewRootCommand(out, errOut io.Writer) *cobra.Command {
	a := &app{out: out, errOut: errOut}
	root := &cobra.Command{
		Use:     "hue-cli",
		Version: fmt.Sprintf("%s (commit %s, built %s)", Version, Commit, BuildDate),
		Short:   "Control Philips Hue lights, groups, scenes, motion-aware zones and entertainment areas",
		Long: "Control Hue API v2 resources by name or ID with human-readable output (--json for JSON).\n" +
			"Agents and scripts should use 'hue-cli agent', which takes exact IDs and always prints JSON.\n" +
			"Settings and credentials live in ~/.config/hue-cli (0700 directory, 0600 config.json).",
		SilenceErrors: true, SilenceUsage: true,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			for parent := cmd; parent != nil; parent = parent.Parent() {
				if parent.Name() == "skill" && cmd.Flags().Changed("bridge") {
					return errors.New("--bridge is not valid with skill commands")
				}
			}
			if a.bridge != "" && !hue.ValidBridgeID(a.bridge) {
				return errors.New("--bridge must be a lowercase 16-character Hue bridge ID")
			}
			return nil
		},
	}
	root.SetOut(out)
	root.SetErr(errOut)
	root.PersistentFlags().StringVar(&a.bridge, "bridge", "", "Paired bridge ID (required when multiple are paired)")
	root.PersistentFlags().BoolVar(&a.json, "json", false, "Emit deterministic JSON instead of human-readable output")
	_ = root.RegisterFlagCompletionFunc("bridge", completeBridges)

	root.AddCommand(a.discoverCommand(), a.pairCommand(), a.bridgesCommand(false))
	root.AddCommand(a.resourceCommands(false)...)
	root.AddCommand(a.eventsCommand(false))
	root.AddCommand(a.agentCommand(), newSkillCommand())
	return root
}

func (a *app) agentCommand() *cobra.Command {
	agent := &cobra.Command{
		Use:   "agent",
		Short: "Stable-ID JSON interface for AI agents and scripts",
		Long: "Commands for agents and scripts. Resources are addressed only by exact Hue API v2 IDs\n" +
			"(list them first) and every result is JSON. Pairing and discovery are human setup steps.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	agent.AddCommand(a.bridgesCommand(true))
	agent.AddCommand(a.resourceCommands(true)...)
	agent.AddCommand(a.eventsCommand(true))
	return agent
}

func (a *app) noBridge(cmd *cobra.Command) error {
	if a.bridge != "" {
		return fmt.Errorf("--bridge is not valid with %s", cmd.CommandPath())
	}
	return nil
}

func (a *app) discoverCommand() *cobra.Command {
	return &cobra.Command{
		Use: "discover", Short: "Discover local Hue bridges via mDNS (5 seconds)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.noBridge(cmd); err != nil {
				return err
			}
			result, err := hue.Discover(cmd.Context())
			if err != nil {
				return err
			}
			if !a.json {
				return humanBridges(a.out, result)
			}
			return a.emit(result, false)
		},
	}
}

func (a *app) pairCommand() *cobra.Command {
	var address string
	cmd := &cobra.Command{
		Use: "pair --address IP[:PORT]", Short: "Pair after pressing the physical bridge link button",
		Long: "Pair on a trusted network after pressing the physical link button. Trusts the HTTPS certificate on first use and pins it for later requests. Re-pair explicitly to change an address or certificate.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.noBridge(cmd); err != nil {
				return err
			}
			if !hue.ValidAddress(address) {
				return errors.New("usage: hue-cli pair --address IP[:PORT]")
			}
			path, err := hue.ConfigPath()
			if err != nil {
				return err
			}
			cfg, err := hue.LoadSettings(path)
			if err != nil {
				return err
			}
			// Reject unsafe storage before creating a bridge credential.
			if err := hue.PrepareStorage(path); err != nil {
				return err
			}
			fmt.Fprintln(a.errOut, "Pairing trusts the bridge certificate on first use; use a trusted network and press the bridge link button.")
			b, err := hue.Pair(cmd.Context(), address)
			if err != nil {
				return err
			}
			cfg.AddBridge(b)
			if err := hue.SaveSettings(path, cfg); err != nil {
				return fmt.Errorf("paired but could not persist credentials: %w; pair again after fixing storage", err)
			}
			if !a.json {
				_, err := fmt.Fprintf(a.out, "Paired with Hue Bridge at %s.\n", b.Address)
				return err
			}
			return a.emit(map[string]any{"id": b.ID, "address": b.Address, "paired": true}, false)
		},
	}
	cmd.Flags().StringVar(&address, "address", "", "Bridge IP address, optionally with HTTPS port")
	return cmd
}

func (a *app) bridgesCommand(agent bool) *cobra.Command {
	return &cobra.Command{
		Use: "bridges", Short: "List paired bridges without exposing credentials", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.noBridge(cmd); err != nil {
				return err
			}
			path, err := hue.ConfigPath()
			if err != nil {
				return err
			}
			cfg, err := hue.LoadSettings(path)
			if err != nil {
				return err
			}
			result := make([]hue.DiscoveredBridge, 0, len(cfg.Bridges))
			for _, b := range cfg.Bridges {
				result = append(result, hue.DiscoveredBridge{ID: b.ID, Address: b.Address})
			}
			sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
			if !agent && !a.json {
				return humanBridges(a.out, result)
			}
			return a.emit(result, agent)
		},
	}
}

func (a *app) client() (*hue.Client, error) {
	path, err := hue.ConfigPath()
	if err != nil {
		return nil, err
	}
	cfg, err := hue.LoadSettings(path)
	if err != nil {
		return nil, err
	}
	b, err := cfg.Select(a.bridge)
	if err != nil {
		return nil, err
	}
	return hue.NewClient(b), nil
}

func completeBridges(_ *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	path, err := hue.ConfigPath()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	cfg, err := hue.LoadSettings(path)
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
}
