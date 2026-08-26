package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStateDir(t *testing.T) {
	t.Setenv("WRONGPROXY_HOME", t.TempDir()) // Must not override the fixed state path.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("user home directory unavailable: %v", err)
	}

	got, err := StateDir()
	if err != nil {
		t.Fatalf("StateDir: %v", err)
	}
	want := filepath.Join(home, ".wrongproxy")
	if got != want {
		t.Errorf("StateDir() = %q, want %q", got, want)
	}
}

func TestListenAddress(t *testing.T) {
	cases := []struct {
		name      string
		portFlag  int
		portEnv   string
		want      string
		wantError bool
	}{
		{name: "default when nothing set", portFlag: 0, portEnv: "", want: ":8000"},
		{name: "flag wins over env", portFlag: 9090, portEnv: "7000", want: ":9090"},
		{name: "env used when flag unset", portFlag: 0, portEnv: "7000", want: ":7000"},
		{name: "flag boundary low", portFlag: 1, portEnv: "", want: ":1"},
		{name: "flag boundary high", portFlag: 65535, portEnv: "", want: ":65535"},
		{name: "flag zero means unset (falls to env)", portFlag: 0, portEnv: "", want: ":8000"},
		{name: "flag out of range rejected", portFlag: 70000, portEnv: "", wantError: true},
		{name: "flag negative rejected", portFlag: -1, portEnv: "", wantError: true},
		{name: "env non-numeric rejected", portFlag: 0, portEnv: "http", wantError: true},
		{name: "env out of range rejected", portFlag: 0, portEnv: "70000", wantError: true},
		{name: "env zero rejected", portFlag: 0, portEnv: "0", wantError: true},
		{name: "env whitespace rejected", portFlag: 0, portEnv: " 8000", wantError: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PORT", tc.portEnv)
			got, err := ListenAddress(tc.portFlag)
			if tc.wantError {
				if err == nil {
					t.Fatalf("ListenAddress(%d, PORT=%q) = %q, want error", tc.portFlag, tc.portEnv, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ListenAddress(%d, PORT=%q): %v", tc.portFlag, tc.portEnv, err)
			}
			if got != tc.want {
				t.Errorf("ListenAddress(%d, PORT=%q) = %q, want %q", tc.portFlag, tc.portEnv, got, tc.want)
			}
		})
	}
}
