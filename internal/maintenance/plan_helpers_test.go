package maintenance

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Helpers of the plan library tests (PATCH-DASH-001 slice 8). The recordings in
// testdata/apt come from internal/maintenance/testdata/apt/record.sh, run in
// debian:bookworm-slim (apt 2.6.2) and debian:trixie-slim (apt 3.0.4) with no
// network. They are synthetic: no real host, address or package count.

var plainReleases = []string{"bookworm", "trixie"}

// normalised reads a recording. Git on Windows may turn LF into CRLF.
func normalised(t *testing.T, rel, name string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "apt", rel, name))
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatalf("read recording %s/%s: %v", rel, name, err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n"), true
}

func mustRecording(t *testing.T, rel, name string) string {
	t.Helper()
	s, ok := normalised(t, rel, name)
	if !ok {
		t.Fatalf("recording %s/%s is missing", rel, name)
	}
	return s
}

// recorded returns the output of a recorded command: name.stdout, name.stderr
// and name.rc.
func recorded(t *testing.T, rel, name string) PlanOutput {
	t.Helper()
	out := PlanOutput{Stdout: mustRecording(t, rel, name+".stdout")}
	out.Stderr, _ = normalised(t, rel, name+".stderr")
	if rc, ok := normalised(t, rel, name+".rc"); ok {
		n, err := strconv.Atoi(strings.TrimSpace(rc))
		if err != nil {
			t.Fatalf("recording %s/%s.rc: %v", rel, name, err)
		}
		out.ExitCode = n
	}
	return out
}

// stateFrom builds a state from dpkg-query rows.
func stateFrom(t *testing.T, native string, rows string) *dpkgState {
	t.Helper()
	st, err := parseDpkgQuery(PlanOutput{Stdout: rows}, native)
	if err != nil {
		t.Fatalf("state rows: %v\n%s", err, rows)
	}
	return st
}

func recordedState(t *testing.T, rel, name string) *dpkgState {
	t.Helper()
	return stateFrom(t, "amd64", mustRecording(t, rel, name))
}

// testClass is collectors.ClassifyPackage for the names the tests use. The real
// function is pinned to the same answers in package collectors.
func testClass(name string) string {
	switch {
	case strings.HasPrefix(name, "linux-image-"), strings.HasPrefix(name, "linux-headers-"), strings.HasSuffix(name, "-dkms"):
		if strings.HasPrefix(name, "nvidia-") || strings.HasPrefix(name, "amdgpu") {
			return PackageClassGPU
		}
		return PackageClassKernel
	case strings.HasPrefix(name, "nvidia-driver"), strings.HasPrefix(name, "nvidia-kernel"):
		return PackageClassGPU
	}
	return ""
}

// testCompare is dpkg's version order (a port of verrevcmp), so the tests do not
// need collectors.CompareDebVersion, which would be an import cycle.
func testCompare(a, b string) int {
	ea, ra := splitTestEpoch(a)
	eb, rb := splitTestEpoch(b)
	if ea != eb {
		if ea < eb {
			return -1
		}
		return 1
	}
	ua, va := splitTestRevision(ra)
	ub, vb := splitTestRevision(rb)
	if c := verrevcmpTest(ua, ub); c != 0 {
		return c
	}
	return verrevcmpTest(va, vb)
}

func splitTestEpoch(v string) (int, string) {
	if i := strings.IndexByte(v, ':'); i > 0 {
		if n, err := strconv.Atoi(v[:i]); err == nil {
			return n, v[i+1:]
		}
	}
	return 0, v
}

func splitTestRevision(v string) (string, string) {
	if i := strings.LastIndexByte(v, '-'); i >= 0 {
		return v[:i], v[i+1:]
	}
	return v, ""
}

func orderTest(c byte) int {
	switch {
	case c == '~':
		return -1
	case c >= '0' && c <= '9':
		return 0
	case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
		return int(c)
	case c == 0:
		return 0
	}
	return int(c) + 256
}

func verrevcmpTest(a, b string) int {
	at := func(s string, i int) byte {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	isDigit := func(c byte) bool { return c >= '0' && c <= '9' }
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for (i < len(a) && !isDigit(a[i])) || (j < len(b) && !isDigit(b[j])) {
			if d := orderTest(at(a, i)) - orderTest(at(b, j)); d != 0 {
				if d < 0 {
					return -1
				}
				return 1
			}
			i++
			j++
		}
		for i < len(a) && a[i] == '0' {
			i++
		}
		for j < len(b) && b[j] == '0' {
			j++
		}
		first := 0
		for i < len(a) && isDigit(a[i]) && j < len(b) && isDigit(b[j]) {
			if first == 0 {
				first = int(a[i]) - int(b[j])
			}
			i++
			j++
		}
		if i < len(a) && isDigit(a[i]) {
			return 1
		}
		if j < len(b) && isDigit(b[j]) {
			return -1
		}
		if first != 0 {
			if first < 0 {
				return -1
			}
			return 1
		}
	}
	return 0
}

// resolvedF parses and resolves a recorded F against a state.
func resolvedF(t *testing.T, rel, fName string, state *dpkgState) (*simPlan, []PlanChange) {
	t.Helper()
	plan, err := parseFullPlan(recorded(t, rel, fName))
	if err != nil {
		t.Fatalf("%s/%s: %v", rel, fName, err)
	}
	changes, err := plan.Resolve(state, testCompare)
	if err != nil {
		t.Fatalf("%s/%s resolve: %v", rel, fName, err)
	}
	return plan, changes
}

func newTargetInput(plan *simPlan, changes []PlanChange, state *dpkgState) targetInput {
	return targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}
}

func wantRefusal(t *testing.T, err error, code string) *Refusal {
	t.Helper()
	var r *Refusal
	if err == nil {
		t.Fatalf("got no refusal, want %s", code)
	}
	if !asRefusal(err, &r) {
		t.Fatalf("got error %v, want a *Refusal with %s", err, code)
	}
	if r.Code != code {
		t.Fatalf("refusal code = %s (%v), want %s", r.Code, r, code)
	}
	return r
}

func asRefusal(err error, target **Refusal) bool {
	r, ok := err.(*Refusal)
	if ok {
		*target = r
	}
	return ok
}

func names(changes []PlanChange) []string {
	out := make([]string, len(changes))
	for i, c := range changes {
		out[i] = c.Token
	}
	return out
}

func hasString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}


// mustRecordingF is mustRecording for fuzz seeds, which have no *testing.T.
func mustRecordingF(rel, name string) string {
	data, err := os.ReadFile(filepath.Join("testdata", "apt", rel, name))
	if err != nil {
		panic(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}
