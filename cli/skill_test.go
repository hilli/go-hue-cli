package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func skillDir(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

func skill(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, _, err := call(t, append([]string{"skill"}, args...)...)
	return out, err
}

func assertFile(t *testing.T, path, want string, mode fs.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != mode {
		t.Fatalf("%s: %v, %v", path, info, err)
	}
	if got, _ := os.ReadFile(path); string(got) != want {
		t.Fatalf("%s content = %q", path, got)
	}
}

func TestSkillLifecycle(t *testing.T) {
	root := skillDir(t)
	target := filepath.Join(root, "skills", "hue-cli", "SKILL.md")
	dir := filepath.Join(root, "skills")
	if _, err := skill(t, "update", "--skills-dir", dir); err == nil || !strings.Contains(err.Error(), "skill install") {
		t.Fatalf("update without install: %v", err)
	}
	for range 2 {
		if _, err := skill(t, "install", "--skills-dir", dir); err != nil {
			t.Fatal(err)
		}
		assertFile(t, target, skillBootstrap, 0o600)
	}
	if info, err := os.Stat(filepath.Dir(target)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("skill directory: %v", err)
	}
	if _, err := skill(t, "update", "--skills-dir", dir); err != nil {
		t.Fatal(err)
	}
	assertFile(t, target, skillBootstrap, 0o600)
	for range 2 {
		if _, err := skill(t, "remove", "--skills-dir", dir); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Dir(target)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("empty skill directory left behind: %v", err)
		}
	}
	if _, err := skill(t, "install", "--skills-dir", ""); err == nil {
		t.Fatal("empty --skills-dir accepted")
	}
}

func TestSkillUpgradesOnlyKnownPreviousVersions(t *testing.T) {
	for i, previous := range previousSkillBootstraps {
		for _, action := range []string{"install", "update"} {
			t.Run("v"+strconv.Itoa(i+1)+"-"+action, func(t *testing.T) {
				dir := skillDir(t)
				target := filepath.Join(dir, "hue-cli", "SKILL.md")
				if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte(previous), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := skill(t, action, "--skills-dir", dir); err != nil {
					t.Fatal(err)
				}
				assertFile(t, target, skillBootstrap, 0o600)
				if entries, _ := os.ReadDir(filepath.Dir(target)); len(entries) != 1 {
					t.Fatalf("staging file left behind: %v", entries)
				}
			})
		}
	}
}

func TestSkillRefusesForeignModifiedAndSymlinkedFiles(t *testing.T) {
	setups := map[string]func(t *testing.T, dir string) string{
		"modified": func(t *testing.T, dir string) string {
			target := filepath.Join(dir, "hue-cli", "SKILL.md")
			mustWrite(t, target, skillBootstrap+"user edit\n")
			return target
		},
		"modified-previous": func(t *testing.T, dir string) string {
			target := filepath.Join(dir, "hue-cli", "SKILL.md")
			mustWrite(t, target, skillBootstrapV1+"user edit\n")
			return target
		},
		"same-size-foreign": func(t *testing.T, dir string) string {
			target := filepath.Join(dir, "hue-cli", "SKILL.md")
			mustWrite(t, target, strings.Repeat("x", len(skillBootstrap)))
			return target
		},
		"file-symlink": func(t *testing.T, dir string) string {
			outside := filepath.Join(skillDir(t), "SKILL.md")
			mustWrite(t, outside, skillBootstrap)
			mustSymlink(t, outside, filepath.Join(dir, "hue-cli", "SKILL.md"))
			return outside
		},
		"directory-symlink": func(t *testing.T, dir string) string {
			outside := skillDir(t)
			mustWrite(t, filepath.Join(outside, "SKILL.md"), skillBootstrap)
			mustSymlink(t, outside, filepath.Join(dir, "hue-cli"))
			return filepath.Join(outside, "SKILL.md")
		},
		"dangling-symlink": func(t *testing.T, dir string) string {
			mustSymlink(t, filepath.Join(skillDir(t), "missing"), filepath.Join(dir, "hue-cli"))
			return ""
		},
		"non-regular": func(t *testing.T, dir string) string {
			if err := os.MkdirAll(filepath.Join(dir, "hue-cli", "SKILL.md"), 0o700); err != nil {
				t.Fatal(err)
			}
			return ""
		},
	}
	for name, setup := range setups {
		for _, action := range []string{"install", "update", "remove"} {
			t.Run(name+"-"+action, func(t *testing.T) {
				dir := skillDir(t)
				preserved := setup(t, dir)
				var before []byte
				if preserved != "" {
					before, _ = os.ReadFile(preserved)
				}
				if _, err := skill(t, action, "--skills-dir", dir); err == nil {
					t.Fatal("unsafe skill path accepted")
				}
				if preserved != "" {
					if after, err := os.ReadFile(preserved); err != nil || string(after) != string(before) {
						t.Fatalf("foreign file changed: %v", err)
					}
				}
			})
		}
	}
}

func TestSkillAllowsSelectedBaseAndAncestorSymlinks(t *testing.T) {
	for _, tail := range []string{"", "new/skills"} {
		t.Run(tail, func(t *testing.T) {
			outside := skillDir(t)
			link := filepath.Join(skillDir(t), "selected")
			mustSymlink(t, outside, link)
			base := filepath.Join(link, tail)
			target := filepath.Join(outside, tail, "hue-cli", "SKILL.md")
			for _, action := range []string{"install", "update"} {
				if _, err := skill(t, action, "--skills-dir", base); err != nil {
					t.Fatal(err)
				}
				assertFile(t, target, skillBootstrap, 0o600)
			}
			if _, err := skill(t, "remove", "--skills-dir", base); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("managed skill left behind: %v", err)
			}
		})
	}
}

func TestSkillBridgeFlagIsRejectedBeforeFilesystemWrites(t *testing.T) {
	base := filepath.Join(skillDir(t), "absent")
	for _, action := range []string{"show", "install", "update", "remove"} {
		args := []string{"--bridge", testBridgeID, action}
		if action != "show" {
			args = append(args, "--skills-dir", base)
		}
		out, err := skill(t, args...)
		if err == nil || !strings.Contains(err.Error(), "--bridge") || out != "" {
			t.Fatalf("ignored --bridge: %q, %v", out, err)
		}
	}
	if _, err := os.Lstat(base); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("invalid flag created skill directories")
	}
}

func TestSkillRemovePreservesNeighbours(t *testing.T) {
	dir := skillDir(t)
	if _, err := skill(t, "install", "--skills-dir", dir); err != nil {
		t.Fatal(err)
	}
	neighbour := filepath.Join(dir, "hue-cli", "notes.md")
	mustWrite(t, neighbour, "mine")
	if _, err := skill(t, "remove", "--skills-dir", dir); err != nil {
		t.Fatal(err)
	}
	assertFile(t, neighbour, "mine", 0o600)
	if _, err := os.Lstat(filepath.Join(dir, "hue-cli", "SKILL.md")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("managed skill not removed")
	}
}

func TestSkillDetectsExistingAgentsOnly(t *testing.T) {
	home := skillDir(t)
	config := skillDir(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", config)
	for _, agent := range []string{".claude", ".copilot"} {
		if err := os.Mkdir(filepath.Join(home, agent), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(config, "opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A foreign skill in one root fails the command without blocking the others.
	mustWrite(t, filepath.Join(home, ".claude", "skills", "hue-cli", "SKILL.md"), "foreign")
	out, err := skill(t, "install", "-v")
	if err == nil || !strings.Contains(err.Error(), ".claude") {
		t.Fatalf("conflict not reported: %v", err)
	}
	for _, root := range []string{filepath.Join(home, ".agents", "skills"), filepath.Join(home, ".copilot", "skills"), filepath.Join(config, "opencode", "skills")} {
		target := filepath.Join(root, "hue-cli", "SKILL.md")
		assertFile(t, target, skillBootstrap, 0o600)
		if !strings.Contains(out, "Installed: "+target+"\n") {
			t.Fatalf("verbose output lacks %s: %q", target, out)
		}
	}
	for _, absent := range []string{".codex", ".cursor", ".gemini"} {
		if _, err := os.Lstat(filepath.Join(home, absent)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("created configuration for absent agent %s", absent)
		}
	}
	out, err = skill(t, "update", "-v")
	if err == nil || !strings.Contains(out, "Up to date: "+filepath.Join(home, ".agents", "skills", "hue-cli", "SKILL.md")) {
		t.Fatalf("update: %q, %v", out, err)
	}
	t.Setenv("XDG_CONFIG_HOME", "relative")
	if _, err := skill(t, "install"); err == nil {
		t.Fatal("relative XDG_CONFIG_HOME accepted")
	}
}

func TestSkillShowTeachesAgentCommands(t *testing.T) {
	out, err := skill(t, "show")
	if err != nil || out != skillGuide || !strings.Contains(out, "hue-cli agent lights set ID") ||
		!strings.Contains(out, "hue-cli agent events") || !strings.Contains(out, `"sse_id"`) {
		t.Fatalf("show: %v", err)
	}
	if !strings.Contains(skillBootstrap, "name: hue-cli\n") || !strings.Contains(skillBootstrap, "hue-cli skill show") ||
		!strings.Contains(skillBootstrap, "hue-cli agent events") {
		t.Fatal("bootstrap does not point at the bundled guide")
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
