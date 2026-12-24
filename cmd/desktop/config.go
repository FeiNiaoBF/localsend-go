//go:build mygo

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"localsend-go/internal/app"
)

const (
	approvalAsk  = "ask"
	approvalAuto = "auto"
	approvalDeny = "deny"
)

type desktopConfig struct {
	Alias           string `json:"alias"`
	ReceiveDir      string `json:"receiveDir"`
	ReceiveApproval string `json:"receiveApproval"`
}

func defaultDesktopConfig() (desktopConfig, error) {
	alias, err := os.Hostname()
	if err != nil || strings.TrimSpace(alias) == "" {
		alias = "localsend-go"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return desktopConfig{}, fmt.Errorf("resolve home directory: %w", err)
	}
	return desktopConfig{
		Alias:           alias,
		ReceiveDir:      filepath.Join(home, "Downloads", "localsend-go"),
		ReceiveApproval: approvalAsk,
	}, nil
}

func desktopConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(dir, "localsend-go", "desktop.json"), nil
}

func loadDesktopConfig() (desktopConfig, error) {
	defaults, err := defaultDesktopConfig()
	if err != nil {
		return desktopConfig{}, err
	}
	path, err := desktopConfigPath()
	if err != nil {
		return defaults, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := defaults.ensureReceiveDir(); err != nil {
			return defaults, err
		}
		return defaults, nil
	}
	if err != nil {
		return defaults, fmt.Errorf("read desktop config: %w", err)
	}
	var cfg desktopConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return defaults, fmt.Errorf("decode desktop config: %w", err)
	}
	cfg.normalize(defaults)
	if err := cfg.ensureReceiveDir(); err != nil {
		return defaults, err
	}
	return cfg, nil
}

func (c *desktopConfig) normalize(defaults desktopConfig) {
	c.Alias = strings.TrimSpace(c.Alias)
	if validateAlias(c.Alias) != nil {
		c.Alias = defaults.Alias
	}
	c.ReceiveDir = strings.TrimSpace(c.ReceiveDir)
	if c.ReceiveDir == "" {
		c.ReceiveDir = defaults.ReceiveDir
	}
	switch c.ReceiveApproval {
	case approvalAsk, approvalAuto, approvalDeny:
	default:
		c.ReceiveApproval = approvalAsk
	}
}

// Match the discovery alias limits before persisting a value that would
// keep the desktop from starting. The limit is in UTF-8 bytes.
func validateAlias(alias string) error {
	switch {
	case strings.TrimSpace(alias) == "":
		return errors.New("设备别名不能为空")
	case len(alias) > 256:
		return errors.New("设备别名不能超过 256 个 UTF-8 字节")
	case !utf8.ValidString(alias) || strings.ContainsFunc(alias, unicode.IsControl):
		return errors.New("设备别名包含无效字符或控制字符")
	}
	return nil
}

func (cfg *desktopConfig) save() error {
	if err := validateAlias(cfg.Alias); err != nil {
		return err
	}
	if err := cfg.ensureReceiveDir(); err != nil {
		return err
	}
	path, err := desktopConfigPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode desktop config: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write desktop config: %w", err)
	}
	return nil
}

// Resolve a typed relative path once, so the saved directory and the one in
// the offer dialog stay the same when the app starts from another folder.
func (cfg *desktopConfig) ensureReceiveDir() error {
	if strings.TrimSpace(cfg.ReceiveDir) == "" {
		return errors.New("接收保存目录不能为空")
	}
	dir, err := filepath.Abs(cfg.ReceiveDir)
	if err != nil {
		return fmt.Errorf("resolve receive directory: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create receive directory %q: %w", dir, err)
	}
	cfg.ReceiveDir = dir
	return nil
}

func approvalFromString(value string) app.ReceiveApproval {
	switch value {
	case approvalAuto:
		return app.ReceiveApprovalAuto
	case approvalDeny:
		return app.ReceiveApprovalDeny
	default:
		return app.ReceiveApprovalAsk
	}
}

func approvalString(value app.ReceiveApproval) string {
	switch value {
	case app.ReceiveApprovalAuto:
		return approvalAuto
	case app.ReceiveApprovalDeny:
		return approvalDeny
	default:
		return approvalAsk
	}
}

func approvalIndex(value app.ReceiveApproval) int {
	switch value {
	case app.ReceiveApprovalAuto:
		return 1
	case app.ReceiveApprovalDeny:
		return 2
	default:
		return 0
	}
}

func approvalFromIndex(index int) app.ReceiveApproval {
	switch index {
	case 1:
		return app.ReceiveApprovalAuto
	case 2:
		return app.ReceiveApprovalDeny
	default:
		return app.ReceiveApprovalAsk
	}
}
