// Package repo holds repository-wide guards: the package dependency graph,
// the direct-dependency allowlist, and documentation link/language checks.
// These tests replace prose rules that could drift from the code.
package repo

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"unicode"
)

func moduleRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

type listedPackage struct {
	ImportPath string
	Imports    []string
	Dir        string
}

func listPackages(t *testing.T) map[string]listedPackage {
	t.Helper()
	root := moduleRoot(t)
	cmd := exec.Command("go", "list", "-json", "-tags", "mygo", "./...")
	cmd.Dir = root
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	packages := make(map[string]listedPackage)
	for decoder.More() {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err != nil {
			t.Fatalf("decode go list: %v", err)
		}
		packages[pkg.ImportPath] = pkg
	}
	return packages
}

// The dependency graph in docs/architecture.md, enforced instead of described.
func TestPackageDependencyGraph(t *testing.T) {
	tags := map[string]bool{
		"cmd/cli":              true,
		"cmd/desktop":          true,
		"internal/app":         true,
		"internal/discovery":   true,
		"internal/httpserver":  true,
		"internal/protocol/v2": true,
		"internal/security":    true,
		"internal/transfer":    true,
		"internal/repo":        true,
	}
	allowed := map[string]map[string]bool{
		"localsend-go/internal/protocol/v2": {},
		"localsend-go/internal/security":    {},
		"localsend-go/internal/httpserver": {
			"golang.org/x/net/netutil": true,
		},
		"localsend-go/internal/discovery": {
			"localsend-go/internal/protocol/v2": true,
			"localsend-go/internal/security":    true,
			"golang.org/x/net/ipv4":             true,
			"golang.org/x/sys/unix":             true,
		},
		"localsend-go/internal/transfer": {
			"localsend-go/internal/protocol/v2": true,
			"localsend-go/internal/security":    true,
		},
		"localsend-go/internal/app": {
			"localsend-go/internal/discovery":   true,
			"localsend-go/internal/httpserver":  true,
			"localsend-go/internal/protocol/v2": true,
			"localsend-go/internal/security":    true,
			"localsend-go/internal/transfer":    true,
		},
		"localsend-go/cmd/cli": {
			"localsend-go/internal/app":         true,
			"localsend-go/internal/protocol/v2": true,
		},
		"localsend-go/cmd/desktop": {
			"localsend-go/internal/app": true,
			"github.com/egoist/mygo":    true,
			"github.com/egoist/mygo/ui": true,
		},
	}
	packages := listPackages(t)
	for name := range tags {
		importPath := "localsend-go/" + name
		pkg, ok := packages[importPath]
		if !ok {
			t.Fatalf("go list did not return %s", importPath)
		}
		for _, imp := range pkg.Imports {
			if !strings.HasPrefix(imp, "localsend-go/") && !strings.Contains(imp, ".") {
				continue // standard library
			}
			if !allowed[importPath][imp] {
				t.Errorf("%s imports %q; dependency graph allows %v", name, imp, sortedKeys(allowed[importPath]))
			}
		}
	}
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// The dependency budget: adding a direct module requires editing this list.
func TestDirectDependencyAllowlist(t *testing.T) {
	root := moduleRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"github.com/egoist/mygo",
		"golang.org/x/net",
		"golang.org/x/sys",
	}
	var got []string
	inDirect := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "require (":
			inDirect = true
		case inDirect && line == ")":
			inDirect = false
		case inDirect && line != "":
			fields := strings.Fields(line)
			if len(fields) >= 2 && !strings.HasPrefix(fields[0], "//") && !strings.Contains(line, "// indirect") {
				got = append(got, strings.Trim(fields[0], `"`))
			}
		}
	}
	sort.Strings(want)
	sort.Strings(got)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("direct dependencies = %v, want %v; ask before adding or removing a module", got, want)
	}
}

func TestGoDirectiveMatchesDocs(t *testing.T) {
	root := moduleRoot(t)
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	version := ""
	for _, line := range strings.Split(string(gomod), "\n") {
		if strings.HasPrefix(line, "go ") {
			version = strings.TrimSpace(strings.TrimPrefix(line, "go "))
			break
		}
	}
	if version == "" {
		t.Fatal("go.mod has no go directive")
	}
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), version) {
		t.Fatalf("README.md does not state the go.mod version %s", version)
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "verification.md")); err != nil {
		t.Fatalf("docs/verification.md: %v", err)
	}
}

var markdownLink = regexp.MustCompile(`\]\(([^)\s]+)\)`)

func TestMarkdownLinksResolve(t *testing.T) {
	root := moduleRoot(t)
	files := markdownFiles(t, root)
	if len(files) < 10 {
		t.Fatalf("found %d markdown files; walk is broken", len(files))
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range markdownLink.FindAllStringSubmatch(string(content), -1) {
			target := match[1]
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") ||
				strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "/") {
				continue
			}
			if i := strings.IndexByte(target, '#'); i >= 0 {
				target = target[:i]
			}
			if target == "" {
				continue
			}
			resolved := filepath.Join(filepath.Dir(file), filepath.FromSlash(target))
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("%s: broken link %q: %v", rel(root, file), match[1], err)
			}
		}
	}
}

// Every doc must be reachable from the entry points; no orphan files.
func TestDocsReachable(t *testing.T) {
	root := moduleRoot(t)
	files := markdownFiles(t, root)
	graph := make(map[string][]string, len(files))
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range markdownLink.FindAllStringSubmatch(string(content), -1) {
			target := match[1]
			if strings.Contains(target, "://") || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			if i := strings.IndexByte(target, '#'); i >= 0 {
				target = target[:i]
			}
			if target == "" || strings.HasPrefix(target, "/") {
				continue
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(file), filepath.FromSlash(target)))
			if _, err := os.Stat(resolved); err == nil {
				graph[file] = append(graph[file], resolved)
			}
		}
	}
	reachable := map[string]bool{}
	queue := []string{filepath.Join(root, "README.md"), filepath.Join(root, "AGENTS.md")}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if reachable[current] {
			continue
		}
		reachable[current] = true
		queue = append(queue, graph[current]...)
	}
	for _, file := range files {
		if filepath.Ext(file) != ".md" {
			continue
		}
		if strings.Contains(file, string(filepath.Separator)+".alma-snapshots"+string(filepath.Separator)) {
			continue
		}
		if !reachable[file] {
			t.Errorf("%s is not reachable from README.md or AGENTS.md", rel(root, file))
		}
	}
}

// Documentation is Chinese; identifiers, commands, and paths stay English.
func TestDocsAreChinese(t *testing.T) {
	root := moduleRoot(t)
	for _, file := range markdownFiles(t, root) {
		if strings.HasSuffix(file, "AGENTS.md") {
			continue
		}
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		han := 0
		for _, r := range string(content) {
			if unicode.Is(unicode.Han, r) {
				han++
			}
		}
		if han < 20 {
			t.Errorf("%s has %d Han characters; project documentation is written in Chinese", rel(root, file), han)
		}
	}
}

// Test counts belong to test output and CI, not to documents that drift.
func TestNoTestCountsInDocs(t *testing.T) {
	root := moduleRoot(t)
	countClaim := regexp.MustCompile(`\b\d+ (?:passed|tests? passed)\b`)
	for _, file := range markdownFiles(t, root) {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if match := countClaim.FindString(string(content)); match != "" {
			t.Errorf("%s claims %q; read it from test or CI output instead", rel(root, file), match)
		}
	}
}

func markdownFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", ".alma", ".alma-snapshots", ".me", ".agents", "bin", "dist", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	return files
}

func rel(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}
