package app

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDesktopSpikeImportsOnlyApp(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	cmd := exec.Command("go", "list", "-json", "-tags", "mygo", "./cmd/desktop-spike")
	cmd.Dir = root
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list desktop spike: %v", err)
	}
	var pkg struct {
		Imports []string
	}
	if err := json.Unmarshal(output, &pkg); err != nil {
		t.Fatalf("decode go list: %v", err)
	}
	for _, imp := range pkg.Imports {
		if strings.HasPrefix(imp, "localsend-go/internal/") && imp != "localsend-go/internal/app" {
			t.Errorf("desktop UI must use only internal/app, imports %q", imp)
		}
	}
}
