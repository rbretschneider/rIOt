package maintenance

import (
	"errors"
	"io/fs"
	"strings"
	"syscall"
	"testing"
)

func TestRunLimit_PD_AC081_StrictParser(t *testing.T) {
	accepted := map[string]int{
		`{"version":1,"max_runs_per_hour":6}`:                        6,
		`{"version":1,"max_runs_per_hour":12}` + "\n":                12,
		`{"version":1,"max_runs_per_hour":24}`:                       24,
		`{"max_runs_per_hour":8,"version":1}`:                        8,
		" {\n \"version\" : 1 ,\n \"max_runs_per_hour\" : 18\n}\n\n": 18,
	}
	for text, want := range accepted {
		t.Run("[AC-081] accepts "+strings.TrimSpace(text), func(t *testing.T) {
			got, err := ParseRunLimit([]byte(text))
			if err != nil || got != want {
				t.Fatalf("ParseRunLimit(%q) = %d, %v; want %d", text, got, err, want)
			}
		})
	}
	faults := map[string]string{
		"five, below the range":           `{"version":1,"max_runs_per_hour":5}`,
		"twenty-five, above the range":    `{"version":1,"max_runs_per_hour":25}`,
		"zero":                            `{"version":1,"max_runs_per_hour":0}`,
		"minus one":                       `{"version":1,"max_runs_per_hour":-1}`,
		"a decimal point":                 `{"version":1,"max_runs_per_hour":12.0}`,
		"an exponent":                     `{"version":1,"max_runs_per_hour":1e1}`,
		"a string":                        `{"version":1,"max_runs_per_hour":"12"}`,
		"null":                            `{"version":1,"max_runs_per_hour":null}`,
		"a huge number":                   `{"version":1,"max_runs_per_hour":99999999999999999999999}`,
		"a missing limit":                 `{"version":1}`,
		"a missing version":               `{"max_runs_per_hour":12}`,
		"a repeated limit":                `{"version":1,"max_runs_per_hour":12,"max_runs_per_hour":12}`,
		"a repeated version":              `{"version":1,"version":1,"max_runs_per_hour":12}`,
		"an unknown field":                `{"version":1,"max_runs_per_hour":12,"extra":1}`,
		"version 2":                       `{"version":2,"max_runs_per_hour":12}`,
		"version 1.0":                     `{"version":1.0,"max_runs_per_hour":12}`,
		"a null version":                  `{"version":null,"max_runs_per_hour":12}`,
		"trailing data":                   `{"version":1,"max_runs_per_hour":12} {}`,
		"trailing text":                   `{"version":1,"max_runs_per_hour":12} x`,
		"an empty file":                   ``,
		"white space only":                "\n",
		"an array":                        `[1,12]`,
		"a bare number":                   `12`,
		"broken JSON":                     `{"version":1,"max_runs_per_hour":12`,
		"a limit that is an object":       `{"version":1,"max_runs_per_hour":{"a":1}}`,
		"invalid UTF-8":                   "{\"version\":1,\"max_runs_per_hour\":12,\"\xff\":1}",
		"513 bytes":                       `{"version":1,"max_runs_per_hour":12}` + strings.Repeat(" ", 513-len(`{"version":1,"max_runs_per_hour":12}`)),
		"a byte-order mark":               "\xef\xbb\xbf" + `{"version":1,"max_runs_per_hour":12}`,
		"a leading zero":                  `{"version":1,"max_runs_per_hour":012}`,
		"a plus sign":                     `{"version":1,"max_runs_per_hour":+12}`,
		"the key in other letter case":    `{"version":1,"Max_Runs_Per_Hour":12}`,
		"a boolean":                       `{"version":1,"max_runs_per_hour":true}`,
		"an array as the limit":           `{"version":1,"max_runs_per_hour":[12]}`,
		"the limit as a float with a dot": `{"version":1,"max_runs_per_hour":12.5}`,
	}
	for name, text := range faults {
		t.Run("[AC-081] a fault: "+name, func(t *testing.T) {
			if got, err := ParseRunLimit([]byte(text)); err == nil {
				t.Fatalf("ParseRunLimit(%q) = %d, nil; want a fault", text, got)
			}
		})
	}
	t.Run("[AC-081] exactly 512 bytes of a valid object are still accepted", func(t *testing.T) {
		body := `{"version":1,"max_runs_per_hour":12}`
		text := body + strings.Repeat(" ", RunLimitMaxBytes-len(body))
		if got, err := ParseRunLimit([]byte(text)); err != nil || got != 12 {
			t.Fatalf("512-byte file: %d, %v", got, err)
		}
	})
	t.Run("[AC-081] the default file is the documented bytes and parses to the default", func(t *testing.T) {
		if got, want := string(DefaultRunLimitBytes()), `{"version":1,"max_runs_per_hour":12}`+"\n"; got != want {
			t.Fatalf("DefaultRunLimitBytes = %q, want %q", got, want)
		}
		if got, err := ParseRunLimit(DefaultRunLimitBytes()); err != nil || got != RunLimitDefault {
			t.Fatalf("the default file parses to %d, %v", got, err)
		}
	})
	t.Run("[AC-081] the range is 6 to 24, the default 12, a fault 6", func(t *testing.T) {
		if RunLimitMin != 6 || RunLimitMax != 24 || RunLimitDefault != 12 || RunLimitFaultValue != 6 {
			t.Fatalf("min %d max %d default %d fault %d", RunLimitMin, RunLimitMax, RunLimitDefault, RunLimitFaultValue)
		}
		if RunLimitPath != "/etc/riot-maintenance/run-limit.json" {
			t.Fatalf("path = %s", RunLimitPath)
		}
	})
}

func TestRunLimit_PD_AC081_ResolveTable(t *testing.T) {
	valid := []byte(`{"version":1,"max_runs_per_hour":9}`)
	cases := []struct {
		name       string
		data       []byte
		err        error
		privileged bool
		value      int
		origin     RunLimitOrigin
		fault      bool
	}{
		{"a valid file", valid, nil, true, 9, RunLimitFromFile, false},
		{"a valid file read without privilege", valid, nil, false, 9, RunLimitFromFile, false},
		{"no file", nil, syscall.ENOENT, true, 12, RunLimitFromDefault, false},
		{"no directory", nil, &fs.PathError{Op: "openat", Path: "/etc/riot-maintenance", Err: syscall.ENOENT}, true, 12, RunLimitFromDefault, false},
		{"no file, seen without privilege", nil, syscall.ENOENT, false, 12, RunLimitFromDefault, false},
		{"a broken file", []byte(`{`), nil, true, 6, RunLimitFromFault, true},
		{"a value out of range", []byte(`{"version":1,"max_runs_per_hour":30}`), nil, true, 6, RunLimitFromFault, true},
		{"an unsafe file", nil, errors.New("unsafe regular file ownership, mode or links"), true, 6, RunLimitFromFault, true},
		{"a file over 512 bytes", nil, errors.New("file exceeds maintenance size limit"), true, 6, RunLimitFromFault, true},
		{"a link in place of the directory", nil, errors.New("not a directory"), true, 6, RunLimitFromFault, true},
		{"a link in place of the file", nil, errors.New("too many levels of symbolic links"), true, 6, RunLimitFromFault, true},
		{"root refused by permissions", nil, syscall.EACCES, true, 6, RunLimitFromFault, true},
		{"another account refused by permissions", nil, syscall.EACCES, false, 0, RunLimitUnreadable, true},
		{"another account, an unsafe file", nil, errors.New("unsafe regular file ownership, mode or links"), false, 6, RunLimitFromFault, true},
	}
	for _, tc := range cases {
		t.Run("[AC-081] "+tc.name, func(t *testing.T) {
			got := ResolveRunLimit(tc.data, tc.err, tc.privileged)
			if got.Value != tc.value || got.Origin != tc.origin || (got.Fault != nil) != tc.fault {
				t.Fatalf("ResolveRunLimit = %+v; want value %d origin %s fault %v", got, tc.value, tc.origin, tc.fault)
			}
		})
	}
	t.Run("[AC-081] the journal line names the path, the reason and that 6 applies", func(t *testing.T) {
		line := ResolveRunLimit([]byte(`{"version":1,"max_runs_per_hour":99}`), nil, true).FaultLogLine()
		for _, want := range []string{"/etc/riot-maintenance/run-limit.json", "outside 6 to 24", "6 runs per hour apply"} {
			if !strings.Contains(line, want) {
				t.Errorf("journal line %q lacks %q", line, want)
			}
		}
		if strings.ContainsAny(line, "\n\r") {
			t.Errorf("journal line %q has a line break", line)
		}
	})
	t.Run("[AC-081] hostile text from the file is quoted and cut in the journal line", func(t *testing.T) {
		line := ResolveRunLimit([]byte("{\"x\\ny"+strings.Repeat("A", 200)+"\":1,\"version\":1,\"max_runs_per_hour\":12}"), nil, true).FaultLogLine()
		if strings.ContainsAny(line, "\n\r") || len(line) > 250 {
			t.Errorf("journal line is %d bytes or has a line break: %q", len(line), line)
		}
	})
}
