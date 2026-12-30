package dongxi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// DefaultSyncInterval is the default minimum seconds between syncs.
const DefaultSyncInterval = 60

// Config holds the dongxi CLI configuration.
type Config struct {
	Email               string `json:"email"`
	Password            string `json:"password"`
	HistoryKey          string `json:"history_key"`
	SyncIntervalSeconds *int   `json:"sync_interval_seconds,omitempty"`
}

// SyncInterval returns the configured sync interval, or the default (60s).
func (c *Config) SyncInterval() int {
	if c.SyncIntervalSeconds != nil {
		return *c.SyncIntervalSeconds
	}
	return DefaultSyncInterval
}

// ConfigDir returns the path to ~/.config/dongxi/.
func ConfigDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return filepath.Join(home, ".config", "dongxi"), nil
}

// ConfigPath returns the path to ~/.config/dongxi/config.json.
func ConfigPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// LoadConfig reads the config from ~/.config/dongxi/config.json.
func LoadConfig() (*Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("not logged in — run 'dongxi login' first")
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return &cfg, nil
}

// SaveConfig writes the config to ~/.config/dongxi/config.json.
func SaveConfig(cfg *Config) error {
	return saveJSON("config.json", "config", "  ", cfg)
}

// saveJSON writes v to a private file in the config directory.
func saveJSON(filename, label, indent string, v any) error {
	dir, err := ConfigDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetIndent("", indent)
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("marshal %s: %w", label, err)
	}
	if err := os.WriteFile(filepath.Join(dir, filename), data.Bytes(), 0600); err != nil {
		return fmt.Errorf("write %s: %w", label, err)
	}
	return nil
}
