package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

type bridge struct {
	ID          string `json:"id"`
	Address     string `json:"address"`
	Key         string `json:"application_key"`
	Fingerprint string `json:"certificate_sha256"`
}

type settings struct {
	Bridges []bridge `json:"bridges"`
}

var bridgeIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

func configPath() (string, error) {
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

func loadSettings(path string) (settings, error) {
	result := settings{Bridges: []bridge{}}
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
		return settings{}, errors.New("invalid configuration JSON; repair config.json or pair again after moving it aside")
	}
	seen := map[string]bool{}
	for _, b := range result.Bridges {
		if !bridgeIDPattern.MatchString(b.ID) || seen[b.ID] || !validAddress(b.Address) || b.Key == "" || !fingerprintPattern.MatchString(b.Fingerprint) {
			return settings{}, errors.New("invalid bridge configuration; repair config.json or pair again after moving it aside")
		}
		seen[b.ID] = true
	}
	return result, nil
}

func saveSettings(path string, cfg settings) error {
	if err := prepareStorage(path); err != nil {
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

func prepareStorage(path string) error {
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

func selectBridge(cfg settings, id string) (bridge, error) {
	if id == "" && len(cfg.Bridges) == 1 {
		return cfg.Bridges[0], nil
	}
	for _, b := range cfg.Bridges {
		if b.ID == id {
			return b, nil
		}
	}
	if id == "" && len(cfg.Bridges) > 1 {
		return bridge{}, errors.New("multiple bridges paired; select one with --bridge ID before the command")
	}
	return bridge{}, errors.New("bridge not paired; run 'hue-cli pair --address IP' after pressing its link button")
}
