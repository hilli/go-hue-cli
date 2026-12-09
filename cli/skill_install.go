package cli

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	skillName         = "hue-cli"
	skillFilename     = "SKILL.md"
	skillNotInstalled = "Not installed"
)

func detectSkillDirectories(home string) ([]string, error) {
	directories := []string{filepath.Join(home, ".agents", "skills")}
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	if !filepath.IsAbs(configHome) {
		return nil, errors.New("XDG_CONFIG_HOME must be an absolute path")
	}
	var failures []error
	for _, directory := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".copilot"),
		filepath.Join(home, ".codex"),
		filepath.Join(home, ".cursor"),
		filepath.Join(home, ".gemini"),
		filepath.Join(configHome, "opencode"),
	} {
		exists, err := skillDirectoryExists(directory)
		if err != nil {
			failures = append(failures, fmt.Errorf("inspect agent directory %s: %w", directory, err))
			continue
		}
		if !exists {
			continue
		}
		root, err := openSkillPath(directory, false)
		if err != nil {
			failures = append(failures, fmt.Errorf("detect agent directory %s: %w", directory, err))
			continue
		}
		if root != nil {
			_ = root.Close()
			directories = append(directories, filepath.Join(directory, "skills"))
		}
	}
	return directories, errors.Join(failures...)
}

func skillDirectoryExists(directory string) (bool, error) {
	parent, err := os.OpenRoot(filepath.Dir(directory))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer parent.Close()
	_, err = parent.Lstat(filepath.Base(directory))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func installSkill(directory string) (string, error) {
	root, err := openSkillPath(filepath.Join(directory, skillName), true)
	if err != nil {
		return "", err
	}
	defer root.Close()
	content, err := checkSkillBootstrap(root)
	switch {
	case err != nil:
		return "", err
	case content == skillBootstrap:
		return "Up to date", nil
	case content != "":
		return "Upgraded", upgradeSkillBootstrap(root)
	}
	return "Installed", createSkillBootstrap(root, skillFilename)
}

// updateSkill upgrades an existing managed install and never creates one.
func updateSkill(directory string) (string, error) {
	root, err := openSkillPath(filepath.Join(directory, skillName), false)
	if err != nil || root == nil {
		return skillNotInstalled, err
	}
	defer root.Close()
	content, err := checkSkillBootstrap(root)
	switch {
	case err != nil:
		return "", err
	case content == "":
		return skillNotInstalled, nil
	case content == skillBootstrap:
		return "Up to date", nil
	}
	return "Upgraded", upgradeSkillBootstrap(root)
}

func createSkillBootstrap(root *os.Root, name string) error {
	// Exclusive creation never follows a symlink or overwrites another writer.
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create %s: %w", skillFilename, err)
	}
	_, writeErr := io.WriteString(file, skillBootstrap)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return fmt.Errorf("write %s: %w", skillFilename, errors.Join(err, root.Remove(name)))
	}
	return nil
}

func upgradeSkillBootstrap(root *os.Root) (err error) {
	temporary := ".SKILL.md-" + rand.Text()
	if err := createSkillBootstrap(root, temporary); err != nil {
		return err
	}
	defer func() {
		if cleanupErr := root.Remove(temporary); cleanupErr != nil && !errors.Is(cleanupErr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove staged %s: %w", skillFilename, cleanupErr))
		}
	}()
	// Recheck ownership after staging, then replace the entry without following it.
	content, err := checkSkillBootstrap(root)
	if err != nil || content == skillBootstrap {
		return err
	}
	if content == "" {
		return fmt.Errorf("%s changed during upgrade; retry", skillFilename)
	}
	if err := root.Rename(temporary, skillFilename); err != nil {
		return fmt.Errorf("upgrade %s: %w", skillFilename, err)
	}
	return nil
}

func removeSkill(directory string) (string, error) {
	root, err := openSkillPath(filepath.Join(directory, skillName), false)
	if err != nil || root == nil {
		return skillNotInstalled, err
	}
	defer root.Close()
	content, err := checkSkillBootstrap(root)
	if err != nil || content == "" {
		return skillNotInstalled, err
	}
	if err := root.Remove(skillFilename); err != nil {
		return "", fmt.Errorf("remove %s: %w", skillFilename, err)
	}
	// Remove only an empty directory; never recursively delete neighbors.
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return "", fmt.Errorf("inspect skill directory: %w", err)
	}
	if len(entries) != 0 {
		return "Removed", nil
	}
	// Reopen the parent using the same no-symlink traversal.
	parent, err := openSkillPath(directory, false)
	if err != nil || parent == nil {
		return "Removed", err
	}
	defer parent.Close()
	if err := parent.Remove(skillName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("remove empty skill directory: %w", err)
	}
	return "Removed", nil
}

// checkSkillBootstrap returns the managed content, "" when absent, or an error
// for anything this binary did not write.
func checkSkillBootstrap(root *os.Root) (string, error) {
	info, err := root.Lstat(skillFilename)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect %s: %w", skillFilename, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("refusing non-regular file or symlink: %s", skillFilename)
	}
	known := append([]string{skillBootstrap}, previousSkillBootstraps...)
	foreign := fmt.Errorf("refusing foreign or modified %s; move it aside manually", skillFilename)
	if !slices.ContainsFunc(known, func(s string) bool { return int64(len(s)) == info.Size() }) {
		return "", foreign
	}
	content, err := root.ReadFile(skillFilename)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", skillFilename, err)
	}
	if !slices.Contains(known, string(content)) {
		return "", foreign
	}
	return string(content), nil
}

// openSkillPath walks from the filesystem root with directory handles and
// rejects symlinks in every component, including dangling links. A missing
// path returns nil when create is false.
func openSkillPath(path string, create bool) (*os.Root, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve skills directory: %w", err)
	}
	volume := filepath.VolumeName(absolute) + string(filepath.Separator)
	root, err := os.OpenRoot(volume)
	if err != nil {
		return nil, fmt.Errorf("open filesystem root: %w", err)
	}
	for _, component := range strings.Split(strings.TrimPrefix(absolute, volume), string(filepath.Separator)) {
		if component == "" {
			continue
		}
		next, openErr := openSkillPathComponent(root, component, create)
		_ = root.Close()
		if openErr != nil || next == nil {
			return nil, openErr
		}
		root = next
	}
	return root, nil
}

func openSkillPathComponent(root *os.Root, name string, create bool) (*os.Root, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		if !create {
			return nil, nil
		}
		if err = root.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("create skill directory %s: %w", name, err)
		}
		info, err = root.Lstat(name)
	}
	if err != nil {
		return nil, fmt.Errorf("inspect skill directory %s: %w", name, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing non-directory or symlink in skill path: %s", name)
	}
	next, err := root.OpenRoot(name)
	if err != nil {
		return nil, fmt.Errorf("open skill directory %s: %w", name, err)
	}
	return next, nil
}
