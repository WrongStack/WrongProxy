// Package config provides fixed local paths for WrongProxy.
package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// StateDir returns the directory under the current user's home where
// WrongProxy persists its SQLite database and log file. The location is fixed
// so starting the proxy never depends on a config file or environment value.
func StateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	if home == "" {
		return "", fmt.Errorf("resolve user home directory: empty path")
	}
	return filepath.Join(home, ".wrongproxy"), nil
}
