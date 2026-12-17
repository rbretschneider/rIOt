package maintenance

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Slice 8 builds the plan library and wires nothing (PATCH-DASH-001 ADD 4, slice
// 8). These tests are the proof: the request and its modes are unchanged, the
// old command check refuses every new command, and no file that existed before
// the slice mentions anything the slice added.

// planLibraryFiles are the files of the slice. Every exported name declared in
// them is part of the library.
var planLibraryFiles = []string{
	"aptplan.go", "aptstate.go", "families.go", "aptindex.go", "planargv.go",
	"aptlock_linux.go", "aptlock_other.go", "reader_linux.go", "reader_other.go",
	"dpkgjournal_linux.go", "dpkgjournal_other.go",
	"aptconfig.go", "pins.go", "section.go", "section_linux.go", "section_other.go",
}

func libraryNames(t *testing.T) map[string]string {
	t.Helper()
	names := map[string]string{}
	fset := token.NewFileSet()
	for _, file := range planLibraryFiles {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name.IsExported() {
					names[d.Name.Name] = file
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if s.Name.IsExported() {
							names[s.Name.Name] = file
						}
					case *ast.ValueSpec:
						for _, n := range s.Names {
							if n.IsExported() {
								names[n.Name] = file
							}
						}
					}
				}
			}
		}
	}
	if len(names) < 60 {
		t.Fatalf("only %d exported names found in the library files; the scan is not reading them", len(names))
	}
	return names
}

func goFilesOf(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == "node_modules" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUnwired_PD_S8_NothingThatExistedBeforeUsesTheLibrary(t *testing.T) {
	lib := libraryNames(t)
	isLibraryFile := map[string]bool{}
	for _, f := range planLibraryFiles {
		isLibraryFile[f] = true
	}
	var offenders []string
	fset := token.NewFileSet()
	// Inside the package: any identifier equal to a library name, except in the
	// library's own files. Outside it: a selector on the package's import.
	for _, path := range goFilesOf(t, ".") {
		if isLibraryFile[filepath.Base(path)] {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		// The Check now record has a field named Refusal, like the library's type.
		// Only the field and reading it are exempt; the bare type name is not.
		field := map[*ast.Ident]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Field:
				for _, name := range x.Names {
					field[name] = name.Name == "Refusal"
				}
			case *ast.SelectorExpr:
				field[x.Sel] = x.Sel.Name == "Refusal"
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && !field[id] {
				if file, used := lib[id.Name]; used {
					offenders = append(offenders, path+" uses "+id.Name+" (from "+file+")")
				}
			}
			return true
		})
	}
	root := filepath.Join("..", "..")
	for _, sub := range []string{"cmd", "internal"} {
		for _, path := range goFilesOf(t, filepath.Join(root, sub)) {
			if rel, _ := filepath.Rel(".", path); !strings.HasPrefix(rel, "..") {
				continue // the package itself, scanned above
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			alias := ""
			for _, imp := range f.Imports {
				if strings.Trim(imp.Path.Value, `"`) == "github.com/DesyncTheThird/rIOt/internal/maintenance" {
					alias = "maintenance"
					if imp.Name != nil {
						alias = imp.Name.Name
					}
				}
			}
			if alias == "" {
				continue
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					if x, ok := sel.X.(*ast.Ident); ok && x.Name == alias {
						if file, used := lib[sel.Sel.Name]; used {
							offenders = append(offenders, path+" uses maintenance."+sel.Sel.Name+" (from "+file+")")
						}
					}
				}
				return true
			})
		}
	}
	sort.Strings(offenders)
	if len(offenders) > 0 {
		t.Errorf("[S8] slice 8 must wire nothing; code that existed before refers to the library:\n%s", strings.Join(offenders, "\n"))
	}
}

func TestUnwired_PD_S8_RequestVersionsAndModesAreUnchanged(t *testing.T) {
	if ProtocolVersion != 1 || RequestVersionExtra != 2 {
		t.Fatalf("[S8] versions are %d and %d, want 1 and 2", ProtocolVersion, RequestVersionExtra)
	}
	id := uuid.NewString()
	for _, version := range []int{0, 3, 4, 5, 6, -1} {
		if err := ValidateRequest(Request{Version: version, CommandID: id, Mode: "full"}); err == nil {
			t.Errorf("[S8] request version %d must still be refused", version)
		}
	}
	for _, mode := range []string{"check", "security_only", "selected", "refresh", "patch_selected", "", "FULL"} {
		for _, version := range []int{1, 2} {
			r := Request{Version: version, CommandID: id, Mode: mode}
			if version == 2 {
				r.ExtraUpdaters = []string{"dietpi"}
			}
			if err := ValidateRequest(r); err == nil {
				t.Errorf("[S8] mode %q (version %d) must still be refused", mode, version)
			}
		}
	}
	for _, mode := range []string{"full", "security", "repair"} {
		if err := ValidateRequest(Request{Version: 1, CommandID: id, Mode: mode}); err != nil {
			t.Errorf("[S8] mode %q of version 1 must still be accepted: %v", mode, err)
		}
	}
	if _, err := ParseRequest([]byte(`{"version":3,"command_id":"` + id + `","mode":"check","include_reboot_class":false}`)); err == nil {
		t.Error("[S8] a version 3 check request must be refused")
	}
}

// libraryDeclared returns every name declared at the top level of the given
// files: functions (not methods), types, constants and variables, exported or not.
func libraryDeclared(t *testing.T, files []string) map[string]string {
	t.Helper()
	names := map[string]string{}
	fset := token.NewFileSet()
	for _, file := range files {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name.Name != "init" && d.Name.Name != "_" {
					names[d.Name.Name] = file
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						names[s.Name.Name] = file
					case *ast.ValueSpec:
						for _, n := range s.Names {
							if n.Name != "_" {
								names[n.Name] = file
							}
						}
					}
				}
			}
		}
	}
	return names
}

// The exported-name scan above cannot see code that existed before using one of
// the library's private helpers by name. This scan can: a name that only the
// library declares (no other file of the package declares it) must not appear as
// a reference to a package-level name in any other file. A name that a local
// declaration of the file resolves is not a reference; a selector's field name
// and the key of a composite literal are not either.
func TestUnwired_PD_S8_NothingThatExistedBeforeUsesAPrivateLibraryName(t *testing.T) {
	lib := libraryDeclared(t, planLibraryFiles)
	var others []string
	isLibraryFile := map[string]bool{}
	for _, f := range planLibraryFiles {
		isLibraryFile[f] = true
	}
	for _, path := range goFilesOf(t, ".") {
		if !isLibraryFile[filepath.Base(path)] && filepath.Dir(path) == "." {
			others = append(others, path)
		}
	}
	elsewhere := libraryDeclared(t, others)
	unique := map[string]string{}
	for name, file := range lib {
		if _, clash := elsewhere[name]; !clash {
			unique[name] = file
		}
	}
	if len(unique) < 100 {
		t.Fatalf("only %d names are declared by the library alone; the scan is not reading them", len(unique))
	}
	fset := token.NewFileSet()
	var offenders []string
	for _, path := range others {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		skip := map[*ast.Ident]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.SelectorExpr:
				skip[v.Sel] = true
			case *ast.KeyValueExpr:
				if id, ok := v.Key.(*ast.Ident); ok {
					skip[id] = true
				}
			case *ast.Field:
				for _, id := range v.Names {
					skip[id] = true
				}
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || skip[id] || id.Obj != nil {
				return true
			}
			if file, used := unique[id.Name]; used {
				offenders = append(offenders, path+" uses "+id.Name+" (from "+file+")")
			}
			return true
		})
	}
	sort.Strings(offenders)
	if len(offenders) > 0 {
		t.Errorf("[S8] slice 8 must wire nothing; code that existed before refers to the library:\n%s", strings.Join(offenders, "\n"))
	}
}
