//go:build mygo

package main

import (
	"os"
	"path/filepath"
	"strings"
)

// desktopSources lists the package's non-test Go files, so the convention
// guards walk what ships instead of a hardcoded list that drifts.
func desktopSources() ([]string, error) {
	entries, err := os.ReadDir(".")
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		paths = append(paths, filepath.Clean(name))
	}
	return paths, nil
}
