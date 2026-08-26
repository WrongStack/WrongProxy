// Package config provides fixed local paths for WrongProxy.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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

// DefaultListenPort is used when neither the -port flag nor the PORT
// environment variable is set.
const DefaultListenPort = 8000

// ListenAddress resolves the HTTP listen address. Precedence: a non-zero
// portFlag (from -port) wins over the PORT environment variable, which wins
// over the :8000 default. Ports outside 1-65535 and non-numeric PORT values
// are rejected with an error rather than silently ignored — a fat-fingered
// port must fail loudly at startup, not fall back to a different port.
func ListenAddress(portFlag int) (string, error) {
	if portFlag != 0 {
		if portFlag < 1 || portFlag > 65535 {
			return "", fmt.Errorf("invalid -port %d: must be 1-65535", portFlag)
		}
		return fmt.Sprintf(":%d", portFlag), nil
	}
	if v := os.Getenv("PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return "", fmt.Errorf("invalid PORT %q: must be an integer", v)
		}
		if n < 1 || n > 65535 {
			return "", fmt.Errorf("invalid PORT %q: must be 1-65535", v)
		}
		return fmt.Sprintf(":%d", n), nil
	}
	return fmt.Sprintf(":%d", DefaultListenPort), nil
}
