package launcher

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
)

// EmbeddedVersion reads the version out of the bytes of a Go program without
// running it: the one `-X main.version=x.y.z` in its recorded -ldflags
// (AD-004, SEC-010). Zero, several or another form is an error. A parser panic
// is an error too.
func EmbeddedVersion(data []byte) (version string, err error) {
	defer func() {
		if r := recover(); r != nil {
			version, err = "", fmt.Errorf("the build information could not be read: %v", r)
		}
	}()
	info, err := buildinfo.Read(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("no build information: %w", err)
	}
	for _, s := range info.Settings {
		if s.Key == "-ldflags" {
			return versionFromLdflags(s.Value)
		}
	}
	return "", errors.New("the build records no -ldflags")
}

// versionFromLdflags finds exactly one main.version assignment.
func versionFromLdflags(flags string) (string, error) {
	var values []string
	toks := splitFlags(flags)
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch {
		case t == "-X" && i+1 < len(toks):
			i++
			t = toks[i]
		case strings.HasPrefix(t, "-X="):
			t = strings.TrimPrefix(t, "-X=")
		default:
			continue
		}
		if v, ok := strings.CutPrefix(t, "main.version="); ok {
			values = append(values, v)
		}
	}
	if len(values) != 1 {
		return "", fmt.Errorf("found %d main.version values, expected exactly one", len(values))
	}
	if !launchproto.ValidVersion(values[0]) {
		return "", fmt.Errorf("version %q is not of the form x.y.z", values[0])
	}
	return values[0], nil
}

// splitFlags splits on spaces and honours single and double quotes.
func splitFlags(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	has := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, has = r, true
		case r == ' ' || r == '\t':
			if has || cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if has || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// compareVersions compares two x.y.z strings: -1, 0 or 1.
func compareVersions(a, b string) (int, error) {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	if len(pa) != 3 || len(pb) != 3 {
		return 0, errors.New("not x.y.z")
	}
	for i := range pa {
		x, e1 := strconv.Atoi(pa[i])
		y, e2 := strconv.Atoi(pb[i])
		if e1 != nil || e2 != nil {
			return 0, errors.New("not numeric")
		}
		if x != y {
			if x < y {
				return -1, nil
			}
			return 1, nil
		}
	}
	return 0, nil
}
