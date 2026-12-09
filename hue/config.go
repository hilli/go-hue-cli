package hue

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// Bridge holds a paired bridge's address, application key and certificate pin.
// Never print it: Key is a bridge credential.
type Bridge struct {
	ID          string `json:"id"`
	Address     string `json:"address"`
	Key         string `json:"application_key"`
	Fingerprint string `json:"certificate_sha256"`
}

type Settings struct {
	Bridges []Bridge `json:"bridges"`
}

var bridgeIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ValidBridgeID reports whether id is a lowercase 16-character Hue bridge ID.
func ValidBridgeID(id string) bool { return bridgeIDPattern.MatchString(id) }

// ConfigPath returns ~/.config/hue-cli/config.json, independent of XDG_CONFIG_HOME.
func ConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("cannot locate user home directory")
	}
	return filepath.Join(home, ".config", "hue-cli", "config.json"), nil
}

func privatePath(path string, directory bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() != directory || (!directory && !info.Mode().IsRegular()) {
		return fmt.Errorf("unsafe configuration path: %s", path)
	}
	want := os.FileMode(0600)
	if directory {
		want = 0700
	}
	if info.Mode().Perm() != want {
		return fmt.Errorf("configuration permissions must be %04o: %s", want, path)
	}
	return nil
}

// LoadSettings reads private settings; a missing file yields no bridges.
func LoadSettings(path string) (Settings, error) {
	result := Settings{Bridges: []Bridge{}}
	if err := privatePath(filepath.Dir(path), true); err != nil {
		if os.IsNotExist(err) {
			return result, nil
		}
		return result, err
	}
	if err := privatePath(path, false); err != nil {
		if os.IsNotExist(err) {
			return result, nil
		}
		return result, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return result, errors.New("cannot read configuration file")
	}
	if json.Unmarshal(data, &result) != nil {
		return Settings{}, errors.New("invalid configuration JSON; repair config.json or pair again after moving it aside")
	}
	seen := map[string]bool{}
	for _, b := range result.Bridges {
		if !ValidBridgeID(b.ID) || seen[b.ID] || !ValidAddress(b.Address) || b.Key == "" || !fingerprintPattern.MatchString(b.Fingerprint) {
			return Settings{}, errors.New("invalid bridge configuration; repair config.json or pair again after moving it aside")
		}
		seen[b.ID] = true
	}
	return result, nil
}

// SaveSettings atomically replaces the private settings file.
func SaveSettings(path string, cfg Settings) error {
	if err := PrepareStorage(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return errors.New("cannot encode configuration")
	}
	file, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return errors.New("cannot create private configuration file")
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if _, err = file.Write(append(data, '\n')); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return errors.New("cannot write configuration file")
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return errors.New("cannot replace configuration file")
	}
	return nil
}

// PrepareStorage creates the 0700 directory and rejects unsafe existing paths.
func PrepareStorage(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return errors.New("cannot create configuration directory")
	}
	if err := privatePath(filepath.Dir(path), true); err != nil {
		return err
	}
	if err := privatePath(path, false); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// AddBridge replaces a bridge with the same ID or adds it, keeping IDs sorted.
func (s *Settings) AddBridge(b Bridge) {
	for i := range s.Bridges {
		if s.Bridges[i].ID == b.ID {
			s.Bridges[i] = b
			return
		}
	}
	s.Bridges = append(s.Bridges, b)
	sort.Slice(s.Bridges, func(i, j int) bool { return s.Bridges[i].ID < s.Bridges[j].ID })
}

// Select returns the bridge with id, or the only paired bridge when id is empty.
func (s Settings) Select(id string) (Bridge, error) {
	if id == "" && len(s.Bridges) == 1 {
		return s.Bridges[0], nil
	}
	for _, b := range s.Bridges {
		if b.ID == id {
			return b, nil
		}
	}
	if id == "" && len(s.Bridges) > 1 {
		return Bridge{}, errors.New("multiple bridges paired; select one with --bridge ID")
	}
	return Bridge{}, errors.New("bridge not paired; run 'hue-cli pair --address IP' after pressing its link button")
}
