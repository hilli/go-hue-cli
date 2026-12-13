package cli

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

// Exact bytes, not a user-editable marker or self-reported hash, establish
// ownership. Keep the bootstrap stable; when it changes, append the previous
// exact content to previousSkillBootstraps so installs can be upgraded safely.
//
//go:embed skillassets/SKILL.md
var skillBootstrap string

//go:embed skillassets/SKILL.v1.md
var skillBootstrapV1 string

//go:embed skillassets/SKILL.v2.md
var skillBootstrapV2 string

var previousSkillBootstraps = []string{skillBootstrapV1, skillBootstrapV2}

//go:embed skillassets/guide.md
var skillGuide string

func newSkillCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "skill",
		Short: "Install, update, remove or display the embedded agent skill (offline)",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	command.AddCommand(&cobra.Command{
		Use:   "show",
		Short: "Print the agent guide bundled with this binary",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := io.WriteString(cmd.OutOrStdout(), skillGuide)
			return err
		},
	})
	for _, action := range []struct{ name, short string }{
		{"install", "Install the hue-cli skill, or upgrade an unmodified earlier version"},
		{"update", "Upgrade existing unmodified hue-cli skill installs only"},
		{"remove", "Remove unmodified hue-cli skill installs"},
	} {
		child := &cobra.Command{
			Use: action.name, Short: action.short, Args: cobra.NoArgs,
			Long: action.short + ".\n\nManages ~/.agents/skills and the skills directories of detected agents:\n" +
				"Claude, Copilot, Codex (legacy), Cursor, Gemini and OpenCode. Only agents whose\n" +
				"configuration directory exists are selected. --skills-dir overrides detection;\n" +
				"hue-cli/SKILL.md is appended. Symlinks in that managed tail and modified or foreign\n" +
				"files are refused; the selected base may have symlinked ancestors. Do not edit\n" +
				"managed files concurrently with install, update or remove.",
			RunE: func(cmd *cobra.Command, _ []string) error { return runSkillAction(cmd, action.name) },
		}
		child.Flags().String("skills-dir", "", "Use only this skills root instead of automatic detection")
		child.Flags().BoolP("verbose", "v", false, "Report each skill path and its outcome")
		command.AddCommand(child)
	}
	return command
}

func runSkillAction(cmd *cobra.Command, action string) error {
	directories, err := skillDirectories(cmd)
	var failures []error
	if err != nil {
		failures = append(failures, err)
	}
	verbose, _ := cmd.Flags().GetBool("verbose")
	managed := false
	for _, directory := range directories {
		target := filepath.Join(directory, skillName, skillFilename)
		var outcome string
		switch action {
		case "install":
			outcome, err = installSkill(directory)
		case "update":
			outcome, err = updateSkill(directory)
		default:
			outcome, err = removeSkill(directory)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("skill %s %s: %w", action, directory, err))
			continue
		}
		managed = managed || outcome != skillNotInstalled
		if verbose {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", outcome, target); err != nil {
				return errors.Join(append(failures, err)...)
			}
		}
	}
	if action == "update" && !managed && len(failures) == 0 {
		failures = append(failures, errors.New("no installed hue-cli skill found; run 'hue-cli skill install'"))
	}
	return errors.Join(failures...)
}

func skillDirectories(cmd *cobra.Command) ([]string, error) {
	directory, err := cmd.Flags().GetString("skills-dir")
	if err != nil {
		return nil, err
	}
	if cmd.Flags().Changed("skills-dir") {
		if directory == "" {
			return nil, errors.New("--skills-dir must not be empty")
		}
		return []string{directory}, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("locate home directory: %w", err)
	}
	return detectSkillDirectories(home)
}
