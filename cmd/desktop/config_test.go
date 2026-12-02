//go:build mygo

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDesktopConfigDefaults(t *testing.T) {
	home := isolateDesktopConfigEnv(t)

	cfg, err := loadDesktopConfig()
	if err != nil {
		t.Fatalf("load default config: %v", err)
	}
	wantDir := filepath.Join(home, "Downloads", "localsend-go")
	if cfg.ReceiveDir != wantDir {
		t.Fatalf("receive dir = %q, want %q", cfg.ReceiveDir, wantDir)
	}
	if cfg.ReceiveApproval != approvalAsk {
		t.Fatalf("approval = %q, want %q", cfg.ReceiveApproval, approvalAsk)
	}
	if cfg.Alias == "" {
		t.Fatal("alias is empty")
	}
	if _, err := os.Stat(wantDir); err != nil {
		t.Fatalf("default receive directory was not created: %v", err)
	}
}

func TestDesktopConfigRoundTrip(t *testing.T) {
	home := isolateDesktopConfigEnv(t)
	for _, approval := range []string{approvalAsk, approvalAuto, approvalDeny} {
		t.Run(approval, func(t *testing.T) {
			want := desktopConfig{
				Alias:           "desktop-test",
				ReceiveDir:      filepath.Join(home, "Downloads", "localsend-go"),
				ReceiveApproval: approval,
			}
			if err := saveDesktopConfig(want); err != nil {
				t.Fatalf("save config: %v", err)
			}
			path, err := desktopConfigPath()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("saved config does not exist: %v", err)
			}
			got, err := loadDesktopConfig()
			if err != nil {
				t.Fatalf("load config: %v", err)
			}
			if got != want {
				t.Fatalf("loaded config = %+v, want %+v", got, want)
			}
		})
	}
}

func TestDesktopConfigNormalizesInvalidValues(t *testing.T) {
	home := isolateDesktopConfigEnv(t)
	path, err := desktopConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw := `{"alias":" ","receiveDir":"","receiveApproval":"bogus"}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := loadDesktopConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Alias == "" {
		t.Error("alias was not normalized")
	}
	if cfg.ReceiveDir != filepath.Join(home, "Downloads", "localsend-go") {
		t.Errorf("receive dir = %q, want default", cfg.ReceiveDir)
	}
	if cfg.ReceiveApproval != approvalAsk {
		t.Errorf("approval = %q, want %q", cfg.ReceiveApproval, approvalAsk)
	}
}

func TestSaveDesktopConfigRejectsEmptyFields(t *testing.T) {
	isolateDesktopConfigEnv(t)
	tests := []desktopConfig{
		{Alias: "", ReceiveDir: "dir", ReceiveApproval: approvalAsk},
		{Alias: "desktop", ReceiveDir: " ", ReceiveApproval: approvalAsk},
	}
	for _, cfg := range tests {
		if err := saveDesktopConfig(cfg); err == nil {
			t.Errorf("saveDesktopConfig(%+v) accepted empty fields", cfg)
		}
	}
}

func isolateDesktopConfigEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	return home
}
