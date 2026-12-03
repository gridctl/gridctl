package state

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const stateImportPath = "github.com/gridctl/gridctl/pkg/state"

// TestStateImportersClearHomeEnv fails when a package that imports
// pkg/state has no TestMain that clears HomeEnv. state.Home prefers
// GRIDCTL_HOME over HOME, so an inherited value bypasses a HOME sandbox
// and tests write the caller's gridctl home. tests/integration is
// skipped: those suites start child binaries with an explicit home.
func TestStateImportersClearHomeEnv(t *testing.T) {
	root := repoRoot(t)
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if skipHomeEnvGuardDir(root, path, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".go") {
			dirs = append(dirs, filepath.Dir(path))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking repo: %v", err)
	}
	dirs = uniqueStrings(dirs)
	sort.Strings(dirs)

	var violations []string
	for _, dir := range dirs {
		rel, relErr := filepath.Rel(root, dir)
		if relErr != nil {
			t.Fatal(relErr)
		}
		rel = filepath.ToSlash(rel)
		imports, cleared, hasTestMain, parseErr := inspectPackageHomeEnv(dir)
		if parseErr != nil {
			t.Fatalf("parsing %s: %v", rel, parseErr)
		}
		if !imports {
			continue
		}
		if !hasTestMain || !cleared {
			violations = append(violations, rel)
		}
	}
	if len(violations) > 0 {
		t.Errorf("packages that import pkg/state must have a TestMain that clears state.HomeEnv:\n  %s",
			strings.Join(violations, "\n  "))
	}
}

// TestHomeEnvClearDetection pins the AST check the package walk uses, so
// a TestMain that sets GRIDCTL_HOME or only sandboxes HOME does not count
// as clearing it.
func TestHomeEnvClearDetection(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want bool
	}{
		{
			name: "unset constant",
			src: `package p
import (
	"os"
	"testing"
	"github.com/gridctl/gridctl/pkg/state"
)
func TestMain(m *testing.M) { os.Unsetenv(state.HomeEnv); os.Exit(m.Run()) }
`,
			want: true,
		},
		{
			name: "unset literal",
			src: `package p
import ("os"; "testing")
func TestMain(m *testing.M) { os.Unsetenv("GRIDCTL_HOME"); os.Exit(m.Run()) }
`,
			want: true,
		},
		{
			name: "set empty constant",
			src: `package p
import (
	"os"
	"testing"
	"github.com/gridctl/gridctl/pkg/state"
)
func TestMain(m *testing.M) { os.Setenv(state.HomeEnv, ""); os.Exit(m.Run()) }
`,
			want: true,
		},
		{
			name: "aliased import",
			src: `package p
import (
	"os"
	"testing"
	st "github.com/gridctl/gridctl/pkg/state"
)
func TestMain(m *testing.M) { os.Unsetenv(st.HomeEnv); os.Exit(m.Run()) }
`,
			want: true,
		},
		{
			name: "sets sandbox path",
			src: `package p
import (
	"os"
	"testing"
	"github.com/gridctl/gridctl/pkg/state"
)
func TestMain(m *testing.M) { os.Setenv(state.HomeEnv, "/tmp/sandbox"); os.Exit(m.Run()) }
`,
			want: false,
		},
		{
			name: "home only",
			src: `package p
import ("os"; "testing")
func TestMain(m *testing.M) { os.Setenv("HOME", "/tmp/sandbox"); os.Exit(m.Run()) }
`,
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, "main_test.go", tt.src, 0)
			if err != nil {
				t.Fatal(err)
			}
			names, dot, _ := stateImportNames(f)
			var cleared bool
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Name.Name != "TestMain" {
					continue
				}
				if testMainClearsHomeEnv(fn, names, dot) {
					cleared = true
				}
			}
			if cleared != tt.want {
				t.Fatalf("clears = %v, want %v", cleared, tt.want)
			}
		})
	}
}

func skipHomeEnvGuardDir(root, path, name string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	if rel == "." {
		return false
	}
	if rel == "plan" || rel == "tests/integration" || strings.HasPrefix(rel, "tests/integration/") {
		return true
	}
	if name == "vendor" || name == "web" || name == "node_modules" {
		return true
	}
	return strings.HasPrefix(name, ".")
}

func inspectPackageHomeEnv(dir string) (imports, cleared, hasTestMain bool, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, false, false, err
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		f, parseErr := parser.ParseFile(fset, filepath.Join(dir, entry.Name()), nil, 0)
		if parseErr != nil {
			return false, false, false, parseErr
		}
		names, dot, fileImports := stateImportNames(f)
		if fileImports {
			imports = true
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "TestMain" || fn.Body == nil {
				continue
			}
			hasTestMain = true
			if testMainClearsHomeEnv(fn, names, dot) {
				cleared = true
			}
		}
	}
	return imports, cleared, hasTestMain, nil
}

func stateImportNames(f *ast.File) (names map[string]bool, dot, imports bool) {
	names = map[string]bool{}
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil || path != stateImportPath {
			continue
		}
		imports = true
		if imp.Name == nil {
			names["state"] = true
			continue
		}
		switch imp.Name.Name {
		case "_":
		case ".":
			dot = true
		default:
			names[imp.Name.Name] = true
		}
	}
	return names, dot, imports
}

func testMainClearsHomeEnv(fn *ast.FuncDecl, stateNames map[string]bool, dot bool) bool {
	if fn == nil || fn.Body == nil {
		return false
	}
	cleared := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || cleared {
			return !cleared
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "os" {
			return true
		}
		switch sel.Sel.Name {
		case "Unsetenv":
			if len(call.Args) == 1 && isHomeEnvExpr(call.Args[0], stateNames, dot) {
				cleared = true
			}
		case "Setenv":
			if len(call.Args) == 2 && isHomeEnvExpr(call.Args[0], stateNames, dot) && isEmptyString(call.Args[1]) {
				cleared = true
			}
		}
		return !cleared
	})
	return cleared
}

func isHomeEnvExpr(expr ast.Expr, stateNames map[string]bool, dot bool) bool {
	if lit, ok := expr.(*ast.BasicLit); ok && lit.Value == `"GRIDCTL_HOME"` {
		return true
	}
	if sel, ok := expr.(*ast.SelectorExpr); ok && sel.Sel.Name == "HomeEnv" {
		if id, ok := sel.X.(*ast.Ident); ok && stateNames[id.Name] {
			return true
		}
	}
	if dot {
		if id, ok := expr.(*ast.Ident); ok && id.Name == "HomeEnv" {
			return true
		}
	}
	return false
}

func isEmptyString(expr ast.Expr) bool {
	lit, ok := expr.(*ast.BasicLit)
	return ok && lit.Value == `""`
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
