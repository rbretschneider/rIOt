package scripts

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// PATCH-DASH-001 AD-006: the run limit setting has one reader (runlimit.go) and
// one writer (the installer, once, with the default). These tests keep the two
// from drifting apart.

func TestRunLimit_PD_AC081_InstallerWritesTheDefaultOfTheHelper(t *testing.T) {
	script := readPackagingFile(t, "install.sh")
	t.Run("[AC-081] the installer's literal equals DefaultRunLimitBytes", func(t *testing.T) {
		matches := regexp.MustCompile(`printf '([^']*)' > "\$STAGE/run-limit\.json"`).FindAllStringSubmatch(script, -1)
		if len(matches) != 1 {
			t.Fatalf("install.sh writes run-limit.json from %d printf lines, want exactly 1", len(matches))
		}
		got := strings.ReplaceAll(matches[0][1], `\n`, "\n")
		if got != string(maintenance.DefaultRunLimitBytes()) {
			t.Errorf("installer writes %q, the helper's default is %q", got, maintenance.DefaultRunLimitBytes())
		}
		if _, err := maintenance.ParseRunLimit([]byte(got)); err != nil {
			t.Errorf("the installer's default does not parse: %v", err)
		}
	})
	t.Run("[AC-081] the installer writes the file only through atomic_install, only when it is missing, and never reads it", func(t *testing.T) {
		for _, line := range strings.Split(script, "\n") {
			trim := strings.TrimSpace(line)
			if !strings.Contains(trim, "RUN_LIMIT") || strings.HasPrefix(trim, "#") {
				continue
			}
			for _, forbidden := range []string{"cat \"$RUN_LIMIT\"", "grep", "sed", "awk", "jq", "python", "<\"$RUN_LIMIT\"", "< \"$RUN_LIMIT\"", "chmod", "chown", "rm ", "truncate", ">> "} {
				if strings.Contains(trim, forbidden) {
					t.Errorf("install.sh line %q uses %q on the run limit setting; the installer must not read or alter an existing one", trim, forbidden)
				}
			}
		}
		if !strings.Contains(script, `atomic_install "$STAGE/run-limit.json" "$RUN_LIMIT" 0644`) {
			t.Error("the default file is not installed with atomic_install, root, 0644")
		}
	})
	t.Run("[AC-081] the installer adds no sudo rule for the setting", func(t *testing.T) {
		for _, line := range strings.Split(script, "\n") {
			if strings.Contains(line, "NOPASSWD") && strings.Contains(line, "run-limit") {
				t.Errorf("a sudo rule mentions the setting: %q", line)
			}
		}
	})
}

func TestRunLimit_PD_AC081_OneReaderInTheProgramSources(t *testing.T) {
	root := ".."
	var offenders []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "web", "docs", ".claude":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || filepath.Base(path) == "runlimit.go" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(data)
		if strings.Contains(text, "max_runs_per_hour") || strings.Contains(text, "run-limit.json") {
			offenders = append(offenders, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offenders) != 0 {
		t.Errorf("[AC-081] the file name and the field of the run limit setting appear outside runlimit.go in %v; helper, agent and doctor must use maintenance.ReadRunLimit", offenders)
	}
}
