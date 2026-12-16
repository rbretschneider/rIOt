package maintenance

import (
	"fmt"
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
	return targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}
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

// stateForProof is a state in which the queried instance and every name of the
// plan's kept-back block are installed, so that a proof query is about the text
// of the plan and not about a missing package. A bare name in the block is
// installed as the architecture that is asked about.
func stateForProof(t *testing.T, plan *simPlan, name, arch string) *dpkgState {
	t.Helper()
	seen := map[string]bool{}
	var rows strings.Builder
	add := func(n, a string) {
		if key := n + ":" + a; !seen[key] {
			seen[key] = true
			rows.WriteString(n + "\t" + a + "\t1\tinstall\tinstalled\n")
		}
	}
	add(name, arch)
	for _, tok := range sortedKeys(plan.keptBack) {
		n, a := SplitToken(tok)
		if a == "" {
			a = arch
		}
		add(n, a)
	}
	return stateFrom(t, "amd64", rows.String())
}

// noPinsEvidence is the pin oracle of a host without pins: no pin hides a newer
// version of any member. It is what every test used implicitly before the second
// answer of AD-013 existed.
type noPinsEvidence struct{}

func (noPinsEvidence) member(installedPackage) pinVerdict { return pinNone }

// pinsOf answers with a fixed verdict per package name; any other package is
// "not known".
type pinsOf map[string]pinVerdict

func (p pinsOf) member(pkg installedPackage) pinVerdict { return p[pkg.Name] }

// consistentPlan puts a hand-written simulation into the form real apt prints:
// the lines that are no plan lines (summary, kept-back block) first, the plan
// lines after them, and the numbers of upgraded, newly installed and removed
// packages in the summary equal to the plan lines. Tests of the proof care about
// the "not upgraded" count and the block, not about the other three numbers; the
// parser now refuses a summary that contradicts the lines (S8-02).
func consistentPlan(text string) string {
	var head, plan []string
	var up, ins, rem int
	for _, l := range strings.SplitAfter(text, "\n") {
		if l == "" {
			continue
		}
		switch {
		case strings.HasPrefix(l, "Inst "):
			if strings.Contains(l, " [") && strings.Index(l, " [") < strings.Index(l, " (") {
				up++
			} else {
				ins++
			}
			plan = append(plan, l)
		case strings.HasPrefix(l, "Remv "):
			rem++
			plan = append(plan, l)
		case strings.HasPrefix(l, "Conf ") || strings.HasPrefix(l, "Purg "):
			plan = append(plan, l)
		default:
			head = append(head, l)
		}
	}
	for i, l := range head {
		if s, ok := parseSummaryLine(strings.TrimSuffix(l, "\n")); ok {
			head[i] = fmt.Sprintf("%d upgraded, %d newly installed, %d to remove and %d not upgraded.\n", up, ins, rem, s.NotUpgraded)
		}
	}
	return strings.Join(head, "") + strings.Join(plan, "")
}

// resolvedFWithoutRemoval is resolvedF for the recording F_clean with its one
// removal (gone-pkg) taken out and the summary corrected. Since the plan check
// moved into every target (S8-01) a plan that removes anything refuses every
// selection; tests that look at other rules need a plan that does not.
func resolvedFWithoutRemoval(t *testing.T, rel string, state *dpkgState) (*simPlan, []PlanChange) {
	t.Helper()
	text := recorded(t, rel, "F_clean").Stdout
	for _, cut := range []string{"The following packages will be REMOVED:\n  gone-pkg\n", "Remv gone-pkg [1]\n"} {
		if !strings.Contains(text, cut) {
			t.Fatalf("%s: F_clean lacks %q", rel, cut)
		}
		text = strings.Replace(text, cut, "", 1)
	}
	text = strings.Replace(text, "1 to remove", "0 to remove", 1)
	plan, err := parseFullPlan(PlanOutput{Stdout: text})
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	changes, err := plan.Resolve(state, testCompare)
	if err != nil {
		t.Fatalf("%s resolve: %v", rel, err)
	}
	return plan, changes
}
