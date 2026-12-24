//go:build mygo

package main

import (
	"os"
	"path/filepath"
	"strings"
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
			if err := want.save(); err != nil {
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

func TestRelativeReceiveDirSurvivesChangingWorkingDirectory(t *testing.T) {
	home := isolateDesktopConfigEnv(t)
	t.Chdir(home)
	cfg := desktopConfig{Alias: "desktop", ReceiveDir: "inbox", ReceiveApproval: approvalAsk}
	if err := cfg.save(); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "inbox")
	if cfg.ReceiveDir != want {
		t.Fatalf("saved directory = %q, want %q", cfg.ReceiveDir, want)
	}
	t.Chdir(want)
	got, err := loadDesktopConfig()
	if err != nil || got.ReceiveDir != want {
		t.Fatalf("directory on restart = %q, want %q, err = %v", got.ReceiveDir, want, err)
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
		if err := cfg.save(); err == nil {
			t.Errorf("accepted empty fields in %+v", cfg)
		}
	}
}

func TestAliasValidationKeepsTheOtherSettings(t *testing.T) {
	home := isolateDesktopConfigEnv(t)
	valid := desktopConfig{
		Alias:           strings.Repeat("名", 85) + "a", // 256 bytes
		ReceiveDir:      filepath.Join(home, "chosen"),
		ReceiveApproval: approvalDeny,
	}
	if err := valid.save(); err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{valid.Alias + "b", "name\nline", "bad\xff"} {
		cfg := valid
		cfg.Alias = alias
		if err := cfg.save(); err == nil {
			t.Errorf("accepted invalid alias %q", alias)
		}
		cfg.normalize(desktopConfig{Alias: "local"})
		if cfg.Alias != "local" || cfg.ReceiveDir != valid.ReceiveDir || cfg.ReceiveApproval != valid.ReceiveApproval {
			t.Errorf("wrong fallback for invalid alias: %+v", cfg)
		}
	}
	if got, err := loadDesktopConfig(); err != nil || got != valid {
		t.Errorf("last valid config changed: %+v, %v", got, err)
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
