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

// Slice 8 built the plan library and wired nothing; slice 9 wires it into exactly
// one place, the worker package internal/maintenance/planrun (PATCH-DASH-001 ADD 4,
// slices 8 and 9). These tests are the proof that it stays that way: the old
// request and its modes are unchanged, the old command check refuses every new
// command, version 5 and the packages field stay refused until slice 10, and
// nothing but the worker package mentions anything the library added.

// planLibraryFiles are the files of the slice. Every exported name declared in
// them is part of the library.
var planLibraryFiles = []string{
	"aptplan.go", "aptstate.go", "families.go", "aptindex.go", "planargv.go",
	"aptlock_linux.go", "aptlock_other.go", "reader_linux.go", "reader_other.go",
	"dpkgjournal_linux.go", "dpkgjournal_other.go",
	"aptconfig.go", "pins.go", "section.go", "section_linux.go", "section_other.go",
	"plansupport.go",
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

// workerDir is the one directory that may use the library: the worker of the
// installing modes (slice 9). It lies below this package's directory, so the scan
// of the package skips it by name, and only it.
const workerDir = "planrun"

func TestUnwired_PD_S8_NothingThatExistedBeforeUsesTheLibrary(t *testing.T) {
	lib := libraryNames(t)
	isLibraryFile := map[string]bool{}
	for _, f := range planLibraryFiles {
		isLibraryFile[f] = true
	}
	var offenders []string
	fset := token.NewFileSet()
	// Inside the package: any identifier equal to a library name, except in the
	// library's own files and in the worker directory. Outside it: a selector on
	// the package's import.
	for _, path := range goFilesOf(t, ".") {
		if isLibraryFile[filepath.Base(path)] && filepath.Dir(path) == "." {
			continue
		}
		if rel, _ := filepath.Rel(".", path); strings.HasPrefix(filepath.ToSlash(rel), workerDir+"/") {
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
			if strings.Contains(filepath.ToSlash(path), "internal/maintenance/"+workerDir+"/") {
				continue // the one worker that may use the library (slice 9)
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
	if _, err := ParseRequest([]byte(`{"version":4,"command_id":"` + id + `","mode":"security_only"}`)); err == nil {
		t.Error("[S9] the old request parser must refuse version 4: only ParseInbox knows it")
	}
}

// Slice 9 announces version 4 and nothing else: version 5 and the packages field
// belong to slice 10 and stay refused (ADD 12.1, AD-001).
func TestUnwired_PD_S9_VersionFiveAndPackagesStayRefused(t *testing.T) {
	id := uuid.NewString()
	refused := map[string]string{
		"version 5 selected":                 `{"version":5,"command_id":"` + id + `","mode":"selected","packages":["curl"]}`,
		"version 5 selected without names":   `{"version":5,"command_id":"` + id + `","mode":"selected"}`,
		"version 5 security_only":            `{"version":5,"command_id":"` + id + `","mode":"security_only"}`,
		"version 4 selected":                 `{"version":4,"command_id":"` + id + `","mode":"selected"}`,
		"version 4 with packages":            `{"version":4,"command_id":"` + id + `","mode":"security_only","packages":["curl"]}`,
		"version 4 with a reboot flag":       `{"version":4,"command_id":"` + id + `","mode":"security_only","include_reboot_class":false}`,
		"version 4 with another mode":        `{"version":4,"command_id":"` + id + `","mode":"check"}`,
		"version 3 with the new mode":        `{"version":3,"command_id":"` + id + `","mode":"security_only"}`,
		"version 6":                          `{"version":6,"command_id":"` + id + `","mode":"security_only"}`,
		"version 4 without a mode":           `{"version":4,"command_id":"` + id + `"}`,
		"version 4 with a repeated mode key": `{"version":4,"command_id":"` + id + `","mode":"security_only","mode":"security_only"}`,
		"version 4 with trailing data":       `{"version":4,"command_id":"` + id + `","mode":"security_only"}{}`,
	}
	for name, body := range refused {
		if in, err := ParseInbox([]byte(body)); err == nil {
			t.Errorf("[S9] %s was accepted: %+v", name, in)
		}
	}
	in, err := ParseInbox([]byte(`{"version":4,"command_id":"` + id + `","mode":"security_only"}`))
	if err != nil || in.Plan == nil || in.Request != nil || in.Plan.Mode != PlanModeSecurityOnly || in.Plan.Version != 4 {
		t.Errorf("[S9] a version 4 security_only request must parse as a plan request: %+v, %v", in, err)
	}
	if _, ok := planModeVersions["selected"]; ok {
		t.Error("[S9] selected must not be a plan mode before slice 10")
	}
}

// The scan above exempts the worker directory. This test keeps that exemption
// honest: the directory exists, holds the worker, and really uses the library, so
// the exemption is not a hole that something else could hide in.
func TestUnwired_PD_S9_TheWorkerDirectoryIsTheOnlyUser(t *testing.T) {
	entries, err := os.ReadDir(workerDir)
	if err != nil {
		t.Fatalf("[S9] the worker directory %s is missing: %v", workerDir, err)
	}
	var sources []string
	for _, e := range entries {
		if e.IsDir() {
			t.Errorf("[S9] %s/%s: the worker directory has no subdirectory, which the scan could not tell apart", workerDir, e.Name())
		}
		if strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			sources = append(sources, filepath.Join(workerDir, e.Name()))
		}
	}
	if len(sources) == 0 {
		t.Fatalf("[S9] no worker source in %s", workerDir)
	}
	fset := token.NewFileSet()
	used := map[string]bool{}
	lib := libraryNames(t)
	for _, path := range sources {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "maintenance" {
					if _, isLib := lib[sel.Sel.Name]; isLib {
						used[sel.Sel.Name] = true
					}
				}
			}
			return true
		})
	}
	for _, step := range []string{"EarlyCheck", "RefreshLists", "OpenSection", "NewLinuxHost"} {
		if !used[step] {
			t.Errorf("[S9] the worker does not use maintenance.%s", step)
		}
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
