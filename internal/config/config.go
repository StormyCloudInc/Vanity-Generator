package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

const (
	appDirName = "i2p-vanitygen"
	configFile = "config.json"
)

// Config holds persistent user preferences.
type Config struct {
	SkippedVersion string `json:"skipped_version,omitempty"`
	GPUEnabled     *bool  `json:"gpu_enabled,omitempty"`
	Network        string `json:"network,omitempty"`
	Match          string `json:"match,omitempty"` // what to match: the prefix, suffix or any part
	Cores          int    `json:"cores,omitempty"` // CPU cores to search with; 0 means all of them
	Endless        bool   `json:"endless,omitempty"`
	Sound          *bool  `json:"sound,omitempty"`
	AutoSave       bool   `json:"auto_save,omitempty"`     // save keys as soon as they are found
	KeysDir        string `json:"keys_dir,omitempty"`      // folder keys are saved in; "" means the default one
	WindowWidth    int    `json:"window_width,omitempty"`  // in dp
	WindowHeight   int    `json:"window_height,omitempty"` // in dp

	// Speeds holds the last measured keys/sec per search setup, used for time estimates.
	Speeds map[string]float64 `json:"speeds,omitempty"`
}

// Load reads the config from disk. If the file does not exist,
// it returns a zero-value Config.
func Load() *Config {
	p, err := path()
	if err != nil {
		return &Config{}
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Config{}
		}
		return &Config{}
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return &Config{}
	}
	return &cfg
}

// Save writes the config to disk, creating the directory if needed.
func Save(cfg *Config) error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0600)
}

func path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, appDirName, configFile), nil
}
