//go:build mygo

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// The UI conventions this file guards live in the machine AGENTS.md. They are
// checked here instead of restated in prose, so a change that breaks one fails
// the build rather than a code review.

const desktopAuthored = "theme.go"

// elementMethod returns the receiver's method name of a call like
// ui.Text(...).FontSize(22), or "" when the call is not a method.
func elementMethod(call *ast.CallExpr) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	return sel.Sel.Name, true
}

// TestTypeScaleStaysInTheTheme fails when a widget sets a font size that is not
// a token from theme.go. Three sizes cover the page; a fourth means the
// hierarchy is being drawn with size instead of weight and color.
func TestTypeScaleStaysInTheTheme(t *testing.T) {
	tokens := map[string]bool{"typeTitle": true, "typeBody": true, "typeMeta": true}
	forEachDesktopFile(t, func(t *testing.T, file string, src ast.Node) {
		if strings.HasSuffix(file, desktopAuthored) {
			return
		}
		ast.Inspect(src, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name, ok := elementMethod(call)
			if !ok || name != "FontSize" || len(call.Args) != 1 {
				return true
			}
			ident, ok := call.Args[0].(*ast.Ident)
			if !ok || !tokens[ident.Name] {
				t.Errorf("%s: FontSize is called with %s; use one of the theme's type tokens",
					position(call), describe(call.Args[0]))
			}
			return true
		})
	})
}

// TestBordersAreHairlines fails on a border width other than hairline, and on a
// literal width where the hairline token belongs.
func TestBordersAreHairlines(t *testing.T) {
	forEachDesktopFile(t, func(t *testing.T, file string, src ast.Node) {
		if strings.HasSuffix(file, desktopAuthored) {
			return
		}
		ast.Inspect(src, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name, ok := elementMethod(call)
			if !ok {
				return true
			}
			switch name {
			case "Border":
				if len(call.Args) == 2 && !isHairline(call.Args[0]) {
					t.Errorf("%s: Border width is %s; the UI draws %s",
						position(call), describe(call.Args[0]), "hairline")
				}
			case "BorderWidth":
				for _, arg := range call.Args {
					if !isHairline(arg) {
						t.Errorf("%s: BorderWidth is %s; the UI draws hairline", position(call), describe(arg))
					}
				}
			}
			return true
		})
	})
}

// TestRadiiComeFromTokens fails on a corner radius that is not one of the four
// layer tokens.
func TestRadiiComeFromTokens(t *testing.T) {
	tokens := map[string]bool{
		"radiusPanel": true, "radiusCard": true, "radiusControl": true, "radiusPill": true,
	}
	forEachDesktopFile(t, func(t *testing.T, file string, src ast.Node) {
		if strings.HasSuffix(file, desktopAuthored) {
			return
		}
		ast.Inspect(src, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name, ok := elementMethod(call)
			if !ok || name != "Radius" || len(call.Args) != 1 {
				return true
			}
			ident, ok := call.Args[0].(*ast.Ident)
			if !ok || !tokens[ident.Name] {
				t.Errorf("%s: Radius is called with %s; nest radii from the four layer tokens",
					position(call), describe(call.Args[0]))
			}
			return true
		})
	})
}

// TestColorsComeFromTheTheme fails on ui.Hex in a view or model file. A color
// belongs to desktopTheme, so a second theme is one edit away and not a
// scatter of literals.
func TestColorsComeFromTheTheme(t *testing.T) {
	forEachDesktopFile(t, func(t *testing.T, file string, src ast.Node) {
		if strings.HasSuffix(file, desktopAuthored) {
			return
		}
		ast.Inspect(src, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if ok && pkg.Name == "ui" && sel.Sel.Name == "Hex" {
				t.Errorf("%s: ui.Hex(%s) outside theme.go; read the color from Context.Theme()",
					position(call), describe(call.Args[0]))
			}
			return true
		})
	})
}

// TestCopyHasNoMiddleDot fails on a middle dot joining two pieces of copy. The
// machine conventions forbid it: use a comma, a line break, or drop one half.
func TestCopyHasNoMiddleDot(t *testing.T) {
	forEachDesktopFile(t, func(t *testing.T, file string, src ast.Node) {
		ast.Inspect(src, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if strings.Contains(value, "·") {
				t.Errorf("%s: copy %q uses a middle dot", position(lit), value)
			}
			return true
		})
	})
}

func isHairline(arg ast.Expr) bool {
	ident, ok := arg.(*ast.Ident)
	return ok && ident.Name == "hairline"
}

func describe(expr ast.Expr) string {
	if lit, ok := expr.(*ast.BasicLit); ok {
		return lit.Value
	}
	if ident, ok := expr.(*ast.Ident); ok {
		return ident.Name
	}
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		return sel.Sel.Name
	}
	if binary, ok := expr.(*ast.BinaryExpr); ok {
		return describe(binary.X) + " " + binary.Op.String() + " " + describe(binary.Y)
	}
	if call, ok := expr.(*ast.CallExpr); ok {
		if name, ok := elementMethod(call); ok {
			return name + "(...)"
		}
	}
	return "a non-token expression"
}

func position(n ast.Node) string {
	return fileSet.Position(n.Pos()).String()
}

var fileSet = token.NewFileSet()

// forEachDesktopFile parses every non-test Go file in cmd/desktop once per
// guard, with a fresh FileSet so positions are stable across subtests.
func forEachDesktopFile(t *testing.T, fn func(t *testing.T, file string, src ast.Node)) {
	t.Helper()
	fileSet = token.NewFileSet()
	paths, err := desktopSources()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		src, err := parser.ParseFile(fileSet, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		fn(t, path, src)
	}
}
