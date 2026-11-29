//go:build mygo

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func isolateDesktopConfigEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	return home
}

func TestDefaultDesktopConfigUsesDownloadDirectory(t *testing.T) {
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
	if _, err := os.Stat(wantDir); err != nil {
		t.Fatalf("default receive directory was not created: %v", err)
	}
}

func TestSaveAndLoadDesktopConfig(t *testing.T) {
	home := isolateDesktopConfigEnv(t)
	want := desktopConfig{
		Alias:           "desktop-test",
		ReceiveDir:      filepath.Join(home, "Downloads", "localsend-go"),
		ReceiveApproval: approvalAuto,
	}
	if err := saveDesktopConfig(want); err != nil {
		t.Fatalf("save config: %v", err)
	}
	path, err := desktopConfigPath()
	if err != nil {
		t.Fatalf("config path: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("saved config does not exist: %v", err)
	}

	got, err := loadDesktopConfig()
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}
	if got.Alias != want.Alias || got.ReceiveDir != want.ReceiveDir || got.ReceiveApproval != want.ReceiveApproval {
		t.Fatalf("loaded config = %+v, want %+v", got, want)
	}
}

func TestApprovalConversions(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		index    int
		approval string
	}{
		{name: "ask", value: approvalAsk, index: 0, approval: approvalAsk},
		{name: "auto", value: approvalAuto, index: 1, approval: approvalAuto},
		{name: "deny", value: approvalDeny, index: 2, approval: approvalDeny},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := approvalIndex(approvalFromString(test.value)); got != test.index {
				t.Fatalf("approvalIndex(%q) = %d, want %d", test.value, got, test.index)
			}
			if got := approvalString(approvalFromIndex(test.index)); got != test.approval {
				t.Fatalf("approvalString(index %d) = %q, want %q", test.index, got, test.approval)
			}
		})
	}
}
