package maintenance

import (
	"context"
	"errors"
	"io"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Tests of the section interface (PATCH-DASH-001 AD-004, S8-01, C28). A scripted
// Host lets them run through the real parsers and rules on every system.

type fakeLocks struct {
	t      *testing.T
	closed bool
	dups   int
	short  bool // gives two descriptors instead of three
}

func (l *fakeLocks) ChildFiles() ([]*os.File, error) {
	var out []*os.File
	n := 3
	if l.short {
		n = 2
	}
	for i := 0; i < n; i++ {
		f, err := os.CreateTemp(l.t.TempDir(), "lock")
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	l.dups++
	return out, nil
}

func (l *fakeLocks) Close() error { l.closed = true; return nil }

// scriptHost answers each command from a table keyed by the command line.
type scriptHost struct {
	t            *testing.T
	now          time.Time
	locks        *fakeLocks
	takeErr      error
	replies      map[string]PlanOutput
	fallback     func(key string) (PlanOutput, bool)
	ran          []string
	filesSeen    []int
	journal      bool
	lockBusy     bool
	advance      bool // each command takes as long as its time limit
	ranAtFirstFP int  // commands that had run when the fingerprint was first taken
	texts        map[HostFile]string
	pins         PinFacts
	fingerprint  string
	fingerprint2 string // after the first Download or Install, when set
	fpCalls      int
}

func newScriptHost(t *testing.T) *scriptHost {
	t.Helper()
	return &scriptHost{
		t:           t,
		now:         time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC),
		locks:       &fakeLocks{t: t},
		replies:     map[string]PlanOutput{},
		texts:       map[HostFile]string{HostOSRelease: "ID=debian\nVERSION_CODENAME=trixie\n", HostExtendedStates: ""},
		pins:        PinFacts{Known: true},
		fingerprint: "fp1",
	}
}

func (h *scriptHost) TakeLocks(context.Context) (HostLocks, error) {
	if h.takeErr != nil {
		return nil, h.takeErr
	}
	return h.locks, nil
}

func (h *scriptHost) Run(_ context.Context, cmd HostCommand) (PlanOutput, error) {
	_ = closeFiles(cmd.Files())
	if !cmd.Sealed() {
		h.t.Errorf("a command that no section built reached the host")
	}
	key := cmd.Path() + " " + strings.Join(cmd.Args(), " ")
	h.ran = append(h.ran, key)
	if h.advance {
		h.now = h.now.Add(cmd.Limits().Timeout)
	}
	h.filesSeen = append(h.filesSeen, len(cmd.Files()))
	if out, ok := h.replies[key]; ok {
		if sink := cmd.Sink(); sink != nil {
			_, _ = io.WriteString(sink, out.Stdout)
			out.Stdout = ""
		}
		return out, nil
	}
	if h.fallback != nil {
		if out, ok := h.fallback(key); ok {
			return out, nil
		}
	}
	return PlanOutput{}, errors.New("no scripted reply for " + key)
}

func (h *scriptHost) ReadText(f HostFile) (string, error) { return h.texts[f], nil }
func (h *scriptHost) DpkgJournalNonEmpty() (bool, error)  { return h.journal, nil }
func (h *scriptHost) PinFacts() (PinFacts, error)         { return h.pins, nil }
func (h *scriptHost) PackageLockBusy() (bool, error)      { return h.lockBusy, nil }
func (h *scriptHost) Now() time.Time                      { return h.now }
func (h *scriptHost) ConfigFingerprint() (string, error) {
	h.fpCalls++
	if h.fpCalls == 1 {
		h.ranAtFirstFP = len(h.ran)
	}
	if h.fingerprint2 != "" && h.fpCalls > 1 {
		return h.fingerprint2, nil
	}
	return h.fingerprint, nil
}

func (h *scriptHost) did(c planCommand) bool {
	want := c.Path + " " + strings.Join(c.Args, " ")
	for _, r := range h.ran {
		if r == want {
			return true
		}
	}
	return false
}

func (h *scriptHost) set(c planCommand, out PlanOutput) {
	h.replies[c.Path+" "+strings.Join(c.Args, " ")] = out
}

const secFOne = "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" +
	"Inst foo [1] (2 Debian:stable [amd64])\nConf foo (2 Debian:stable [amd64])\n"

// secWorld scripts a host with one installed package foo at version 1, which F
// upgrades to 2. After the install command ran, dpkg-query answers with version 2.
func secWorld(t *testing.T) (*scriptHost, SectionConfig) {
	t.Helper()
	h := newScriptHost(t)
	before := "foo\tamd64\t1\tinstall\tinstalled\n"
	after := "foo\tamd64\t2\tinstall\tinstalled\n"
	installed := false
	h.set(aptConfigCommand(), PlanOutput{Stdout: mustRecording(t, "trixie", "aptconfig_image.stdout")})
	h.set(nativeArchCommand(), PlanOutput{Stdout: "amd64\n"})
	h.set(auditCommand(), PlanOutput{})
	h.set(fullPlanCommand(), PlanOutput{Stdout: secFOne})
	proof, _ := proofCommand([]string{"foo"})
	h.set(proof, PlanOutput{Stdout: secFOne})
	dl, _ := downloadCommand([]string{"foo"})
	h.set(dl, PlanOutput{})
	inst, _ := installCommand([]string{"foo"})
	h.set(checkCommand(), PlanOutput{})
	h.fallback = func(key string) (PlanOutput, bool) {
		switch key {
		case stateQueryCommand().Path + " " + strings.Join(stateQueryCommand().Args, " "):
			if installed {
				return PlanOutput{Stdout: after}, true
			}
			return PlanOutput{Stdout: before}, true
		case inst.Path + " " + strings.Join(inst.Args, " "):
			installed = true
			return PlanOutput{}, true
		}
		return PlanOutput{}, false
	}
	cfg := SectionConfig{
		PackageLimit: 110, End: h.now.Add(30 * time.Minute),
		SavePlan: func(PlanView) error { return nil }, Classify: testClass, Compare: testCompare,
	}
	return h, cfg
}

// runToTarget opens the section and goes up to a selected target.
func runToTarget(t *testing.T, h *scriptHost, cfg SectionConfig) (*Section, *Target) {
	t.Helper()
	s, err := OpenSection(context.Background(), h, cfg)
	if err != nil {
		t.Fatalf("OpenSection: %v", err)
	}
	cs, err := s.ReadState(context.Background())
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	fp, err := s.PlanFull(context.Background(), cs)
	if err != nil {
		t.Fatalf("PlanFull: %v", err)
	}
	tg, err := s.TargetSelected(context.Background(), fp, []string{"foo"})
	if err != nil {
		t.Fatalf("TargetSelected: %v", err)
	}
	return s, tg
}

// Covers AC-080
func TestSection_PD_AC080_RunThroughAllSteps(t *testing.T) {
	h, cfg := secWorld(t)
	ctx := context.Background()
	if err := EarlyCheck(ctx, h, cfg, []string{"foo"}); err != nil {
		t.Fatalf("[AC-080] EarlyCheck: %v", err)
	}
	if len(h.ran) == 0 || h.filesSeen[0] != 0 {
		t.Errorf("[AC-080] the early check ran %v with %v lock descriptors, want read-only commands without locks", h.ran, h.filesSeen)
	}
	h.ran, h.filesSeen = nil, nil
	s, tg := runToTarget(t, h, cfg)
	if !equalStrings(tg.Tokens(), []string{"foo"}) || tg.Empty() {
		t.Fatalf("[AC-080] T = %v", tg.Tokens())
	}
	c, err := s.Prove(ctx, tg)
	if err != nil {
		t.Fatalf("[AC-080] Prove: %v", err)
	}
	d, err := s.Download(ctx, c)
	if err != nil {
		t.Fatalf("[AC-080] Download: %v", err)
	}
	a, err := s.Install(ctx, d)
	if err != nil || !a.Started {
		t.Fatalf("[AC-080] Install: %+v, %v", a, err)
	}
	if _, err := s.Verify(ctx, a); err != nil {
		t.Fatalf("[AC-080] Verify: %v", err)
	}
	if left, err := s.RestoreMarks(ctx, a); err != nil || len(left) != 0 {
		t.Fatalf("[AC-080] RestoreMarks: %v, %v", left, err)
	}
	for i, n := range h.filesSeen {
		if n != 3 {
			t.Errorf("[AC-080] command %d (%s) got %d lock descriptors, want 3", i, h.ran[i], n)
		}
	}
	if h.locks.closed {
		t.Errorf("[AC-080] the locks were closed before Close")
	}
	if err := s.Close(); err != nil || !h.locks.closed {
		t.Errorf("[AC-080] Close: %v, closed %v", err, h.locks.closed)
	}
	if err := s.Close(); err != nil {
		t.Errorf("[AC-080] a second Close: %v", err)
	}
	// Order: the directory rule first, then the plan, proof, download, install.
	index := func(c planCommand) int {
		for i, r := range h.ran {
			if r == argvJoin(c) {
				return i
			}
		}
		return -1
	}
	proof, _ := proofCommand([]string{"foo"})
	chain := []planCommand{aptConfigCommand(), stateQueryCommand(), auditCommand(), fullPlanCommand(), proof, downloadOf(t, "foo"), installOf(t, "foo"), checkCommand()}
	last := -1
	for _, c := range chain {
		if i := index(c); i <= last {
			t.Errorf("[AC-080] %s ran at %d, after the step before it at %d", argvJoin(c), i, last)
		} else {
			last = i
		}
	}
}

// Covers AC-080
func TestSection_PD_AC080_NoExportedWayToAnInstall(t *testing.T) {
	// No exported function or method may take package names as a list of strings,
	// except the two that only compare names with the state (EarlyCheck,
	// TargetSelected). A host implementation sees a HostCommand, which it cannot
	// build.
	fset := token.NewFileSet()
	var takers []string
	for _, path := range planLibraryFiles {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || !fd.Name.IsExported() {
				continue
			}
			if fd.Recv != nil && !exportedReceiver(fd.Recv) {
				continue
			}
			for _, p := range fd.Type.Params.List {
				if isStringList(p.Type) {
					takers = append(takers, fd.Name.Name)
				}
			}
		}
	}
	sort.Strings(takers)
	allowed := []string{"EarlyCheck", "TargetSelected"}
	for _, name := range takers {
		if !hasString(allowed, name) && name != "" {
			t.Errorf("[AC-080] exported %s takes a list of strings; only %v may", name, allowed)
		}
	}
	for _, name := range allowed {
		if !hasString(takers, name) {
			t.Errorf("[AC-080] %s no longer takes the names; the scan is out of date", name)
		}
	}
}

func exportedReceiver(r *ast.FieldList) bool {
	if len(r.List) == 0 {
		return false
	}
	t := r.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	id, ok := t.(*ast.Ident)
	return ok && id.IsExported()
}

func isStringList(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.ArrayType:
		id, ok := v.Elt.(*ast.Ident)
		return ok && id.Name == "string"
	case *ast.Ellipsis:
		id, ok := v.Elt.(*ast.Ident)
		return ok && id.Name == "string"
	}
	return false
}

// Covers AC-080
func TestSection_PD_AC080_LinuxHostIsTheOnlyHost(t *testing.T) {
	fset := token.NewFileSet()
	owners := map[string]bool{}
	for _, path := range goFilesOf(t, ".") {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || fd.Name.Name != "TakeLocks" {
				continue
			}
			t := fd.Recv.List[0].Type
			if star, ok := t.(*ast.StarExpr); ok {
				t = star.X
			}
			if id, ok := t.(*ast.Ident); ok {
				owners[id.Name] = true
			}
		}
	}
	if len(owners) != 1 || !owners["LinuxHost"] {
		t.Errorf("[AC-080] types with TakeLocks outside tests: %v, want only LinuxHost", owners)
	}
}

// Covers AC-080
func TestSection_PD_AC080_ConfigurationHasNoSilentDefaults(t *testing.T) {
	h, good := secWorld(t)
	cases := map[string]func(c *SectionConfig){
		"no package limit":       func(c *SectionConfig) { c.PackageLimit = 0 },
		"limit above the tokens": func(c *SectionConfig) { c.PackageLimit = MaxPlanTokens + 1 },
		"no end":                 func(c *SectionConfig) { c.End = time.Time{} },
		"end in the past":        func(c *SectionConfig) { c.End = h.now.Add(-time.Minute) },
		"no callback":            func(c *SectionConfig) { c.SavePlan = nil },
		"no classifier":          func(c *SectionConfig) { c.Classify = nil },
		"no comparison":          func(c *SectionConfig) { c.Compare = nil },
	}
	for name, mutate := range cases {
		cfg := good
		mutate(&cfg)
		s, err := OpenSection(context.Background(), h, cfg)
		if RefusalCode(err) != PlanRefusePlanUnverified || s != nil {
			t.Errorf("[AC-080] %s: section %v, err %v, want R16", name, s, err)
		}
		if err := EarlyCheck(context.Background(), h, cfg, nil); RefusalCode(err) != PlanRefusePlanUnverified {
			t.Errorf("[AC-080] %s: early check err %v, want R16", name, err)
		}
	}
	if len(h.ran) != 0 || h.locks.dups != 0 {
		t.Errorf("[AC-080] a refused configuration ran %v", h.ran)
	}
	if _, err := OpenSection(context.Background(), nil, good); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-080] no host: %v", err)
	}
	h.takeErr = refuse(PlanRefuseBusy, "busy")
	if s, err := OpenSection(context.Background(), h, good); RefusalCode(err) != PlanRefuseBusy || s != nil {
		t.Errorf("[AC-080] busy locks: %v %v, want R6", s, err)
	}
}

// Covers AC-080, AC-076, AC-047
func TestSection_PD_AC080_RemovalAndUnfinishedStopBothTargets(t *testing.T) {
	ctx := context.Background()
	// A removal in F: PlanFull refuses, so no FullPlan exists and neither target step runs.
	h, cfg := secWorld(t)
	h.set(fullPlanCommand(), PlanOutput{Stdout: "1 upgraded, 0 newly installed, 1 to remove and 0 not upgraded.\nRemv bar [1]\n" + strings.SplitN(secFOne, "\n", 2)[1]})
	h.fallback = nil
	h.set(stateQueryCommand(), PlanOutput{Stdout: "foo\tamd64\t1\tinstall\tinstalled\nbar\tamd64\t1\tinstall\tinstalled\n"})
	s, err := OpenSection(ctx, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := s.ReadState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := s.PlanFull(ctx, cs)
	if RefusalCode(err) != PlanRefuseRemovalDowngrade || fp != nil {
		t.Fatalf("[AC-047] PlanFull = %v, %v, want R12 and no plan", fp, err)
	}
	if _, err := s.TargetSelected(ctx, fp, []string{"foo"}); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-080] TargetSelected without a plan: %v, want R16", err)
	}
	if _, err := s.ReadSecurityLists(ctx, fp); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-080] ReadSecurityLists without a plan: %v, want R16", err)
	}
	if _, err := s.TargetSecurity(ctx, nil); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-080] TargetSecurity without lists: %v, want R16", err)
	}
	_ = s.Close()

	// An unfinished package: ReadState refuses with R14.
	h, cfg = secWorld(t)
	h.fallback = nil
	h.set(stateQueryCommand(), PlanOutput{Stdout: "foo\tamd64\t1\tinstall\thalf-configured\n"})
	s, err = OpenSection(ctx, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cs, err := s.ReadState(ctx); RefusalCode(err) != PlanRefuseStateBroken || cs != nil {
		t.Errorf("[AC-076] ReadState = %v, %v, want R14", cs, err)
	}
	_ = s.Close()

	// A journal that is not empty: R14 as well, before any package command.
	h, cfg = secWorld(t)
	h.journal = true
	s, err = OpenSection(ctx, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadState(ctx); RefusalCode(err) != PlanRefuseStateBroken {
		t.Errorf("[AC-076] journal: %v, want R14", err)
	}
	if h.did(stateQueryCommand()) {
		t.Errorf("[AC-076] dpkg-query ran after the journal refused")
	}
	_ = s.Close()

	// A moved apt directory: R16 before anything else is read.
	h, cfg = secWorld(t)
	dump := strings.Replace(mustRecording(t, "trixie", "aptconfig_image.stdout"), `Dir::State::lists "lists/";`, `Dir::State::lists "/srv/lists";`, 1)
	h.set(aptConfigCommand(), PlanOutput{Stdout: dump})
	s, err = OpenSection(ctx, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadState(ctx); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-061] moved lists: %v, want R16", err)
	}
	if h.did(stateQueryCommand()) || h.did(nativeArchCommand()) {
		t.Errorf("[AC-061] state was read after the directory rule refused: %v", h.ran)
	}
	_ = s.Close()
}

// Covers AC-080
func TestSection_PD_AC080_ForeignOrEmptyStepIsRefused(t *testing.T) {
	ctx := context.Background()
	h, cfg := secWorld(t)
	s, tg := runToTarget(t, h, cfg)
	h2, cfg2 := secWorld(t)
	other, otherTarget := runToTarget(t, h2, cfg2)
	ranBefore := len(h.ran)

	checks := map[string]func() error{
		"Prove nil":               func() error { _, err := s.Prove(ctx, nil); return err },
		"Prove empty":             func() error { _, err := s.Prove(ctx, &Target{}); return err },
		"Prove foreign":           func() error { _, err := s.Prove(ctx, otherTarget); return err },
		"Download nil":            func() error { _, err := s.Download(ctx, nil); return err },
		"Download empty":          func() error { _, err := s.Download(ctx, &ConfirmedTarget{}); return err },
		"Install nil":             func() error { _, err := s.Install(ctx, nil); return err },
		"Install empty":           func() error { _, err := s.Install(ctx, &DownloadedTarget{}); return err },
		"Verify nil":              func() error { _, err := s.Verify(ctx, nil); return err },
		"Verify empty":            func() error { _, err := s.Verify(ctx, &InstallAttempt{}); return err },
		"RestoreMarks nil":        func() error { _, err := s.RestoreMarks(ctx, nil); return err },
		"RestoreMarks empty":      func() error { _, err := s.RestoreMarks(ctx, &InstallAttempt{}); return err },
		"PlanFull nil":            func() error { _, err := s.PlanFull(ctx, nil); return err },
		"PlanFull empty":          func() error { _, err := s.PlanFull(ctx, &CheckedState{}); return err },
		"TargetSelected nil":      func() error { _, err := s.TargetSelected(ctx, nil, []string{"foo"}); return err },
		"TargetSelected empty":    func() error { _, err := s.TargetSelected(ctx, &FullPlan{}, []string{"foo"}); return err },
		"TargetSecurity empty":    func() error { _, err := s.TargetSecurity(ctx, &SecurityLists{}); return err },
		"ReadSecurityLists empty": func() error { _, err := s.ReadSecurityLists(ctx, &FullPlan{}); return err },
		"Download of a Target": func() error {
			_, err := s.Download(ctx, &ConfirmedTarget{sec: s, target: tg})
			return err
		},
		"Install of an unconfirmed target": func() error {
			_, err := s.Install(ctx, &DownloadedTarget{sec: s, target: tg})
			return err
		},
	}
	for name, run := range checks {
		if err := run(); RefusalCode(err) != PlanRefusePlanUnverified {
			t.Errorf("[AC-080] %s: err = %v, want R16", name, err)
		}
	}
	if len(h.ran) != ranBefore {
		t.Errorf("[AC-080] a refused step ran %v", h.ran[ranBefore:])
	}
	if h.did(downloadOf(t, "foo")) || h.did(installOf(t, "foo")) {
		t.Errorf("[AC-080] a download or an install ran for an unconfirmed target")
	}
	_ = other.Close()

	// A closed section refuses every step and runs nothing.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	ranClosed := len(h.ran)
	if _, err := s.Prove(ctx, tg); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-080] Prove on a closed section: %v", err)
	}
	if _, err := s.ReadState(ctx); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-080] ReadState on a closed section: %v", err)
	}
	if len(h.ran) != ranClosed {
		t.Errorf("[AC-080] a closed section ran %v", h.ran[ranClosed:])
	}
}

func downloadOf(t *testing.T, tokens ...string) planCommand {
	t.Helper()
	c, err := downloadCommand(tokens)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func installOf(t *testing.T, tokens ...string) planCommand {
	t.Helper()
	c, err := installCommand(tokens)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Covers AC-080
func TestSection_PD_AC080_NoCommandWithoutLocks(t *testing.T) {
	h, cfg := secWorld(t)
	s, err := OpenSection(context.Background(), h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.run(context.Background(), planCommand{Path: "/bin/sh", Args: []string{"-c", "true"}}, quick(time.Second), nil); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-080] a command outside the plan: %v, want R16", err)
	}
	_ = s.Close()
	if _, err := s.run(context.Background(), fullPlanCommand(), quick(time.Second), nil); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-080] a command after Close: %v, want R16", err)
	}
	var zero *Section
	if _, err := zero.run(context.Background(), fullPlanCommand(), quick(time.Second), nil); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-080] a command of a nil section: %v, want R16", err)
	}
	empty := &Section{host: h}
	if _, err := empty.run(context.Background(), fullPlanCommand(), quick(time.Second), nil); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-080] a command of a section without locks: %v, want R16", err)
	}
	if len(h.ran) != 0 {
		t.Errorf("[AC-080] the host ran %v", h.ran)
	}
}

// Covers AC-045, AC-047, AC-050
func TestSection_PD_AC045_ProofMustEqualTargetBeforeDownload(t *testing.T) {
	ctx := context.Background()
	// P brings a second package: R11, nothing saved, nothing downloaded.
	h, cfg := secWorld(t)
	saved := 0
	cfg.SavePlan = func(PlanView) error { saved++; return nil }
	proof, _ := proofCommand([]string{"foo"})
	h.set(proof, PlanOutput{Stdout: "2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\nInst foo [1] (2 Debian:stable [amd64])\nInst bar [1] (2 Debian:stable [amd64])\nConf foo (2 Debian:stable [amd64])\nConf bar (2 Debian:stable [amd64])\n"})
	s, tg := runToTarget(t, h, cfg)
	if _, err := s.Prove(ctx, tg); err == nil || saved != 0 {
		t.Fatalf("[AC-045] Prove with an extra package: %v, saved %d", err, saved)
	}
	if h.did(downloadOf(t, "foo")) {
		t.Errorf("[AC-045] a download ran after a refused proof")
	}
	// The same section cannot download for the unconfirmed target.
	if _, err := s.Download(ctx, &ConfirmedTarget{sec: s, target: tg}); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-045] Download for an unconfirmed target: %v", err)
	}
	_ = s.Close()

	// The plan callback fails: nothing is downloaded either.
	h, cfg = secWorld(t)
	cfg.SavePlan = func(PlanView) error { return errors.New("disk full") }
	s, tg = runToTarget(t, h, cfg)
	if _, err := s.Prove(ctx, tg); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-045] Prove with a failing callback: %v, want R16", err)
	}
	if _, err := s.Download(ctx, &ConfirmedTarget{sec: s, target: tg}); err == nil {
		t.Errorf("[AC-045] a download was accepted after the plan was not saved")
	}
	_ = s.Close()

	// The callback receives the plan before the download.
	h, cfg = secWorld(t)
	var got PlanView
	cfg.SavePlan = func(v PlanView) error { got = v; return nil }
	s, tg = runToTarget(t, h, cfg)
	if _, err := s.Prove(ctx, tg); err != nil {
		t.Fatal(err)
	}
	if !equalStrings(got.Tokens, []string{"foo"}) || len(got.Changes) != 1 {
		t.Errorf("[AC-045] saved plan %+v", got)
	}
	if h.did(downloadOf(t, "foo")) {
		t.Errorf("[AC-045] the download ran before Download was called")
	}
	if _, err := s.Prove(ctx, tg); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-045] a second Prove in one section: %v", err)
	}
	_ = s.Close()
}

// Covers AC-070, AC-071
func TestSection_PD_AC070_InstallNeedsTimeAndWorksOnce(t *testing.T) {
	ctx := context.Background()
	h, cfg := secWorld(t)
	s, tg := runToTarget(t, h, cfg)
	c, err := s.Prove(ctx, tg)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Download(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	// 14 minutes 59 seconds left: no install.
	h.now = cfg.End.Add(-15*time.Minute + time.Second)
	if _, err := s.Install(ctx, d); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-070] install with 14:59 left: %v, want R16", err)
	}
	if h.did(installOf(t, "foo")) {
		t.Errorf("[AC-070] the install ran with too little time")
	}
	h.now = cfg.End.Add(-15 * time.Minute)
	a, err := s.Install(ctx, d)
	if err != nil || !a.Started {
		t.Fatalf("[AC-070] install with exactly 15:00 left: %v", err)
	}
	if _, err := s.Install(ctx, d); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-070] a second install: %v, want R16", err)
	}
	n := 0
	for _, r := range h.ran {
		if r == installOf(t, "foo").Path+" "+strings.Join(installOf(t, "foo").Args, " ") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("[AC-070] the install command ran %d times, want once", n)
	}
	_ = s.Close()

	// A download with less than the reserve left fails with download_failed.
	h, cfg = secWorld(t)
	s, tg = runToTarget(t, h, cfg)
	c, _ = s.Prove(ctx, tg)
	h.now = cfg.End.Add(-15 * time.Minute)
	if _, err := s.Download(ctx, c); RefusalCode(err) != ResultDownloadFailed {
		t.Errorf("[AC-070] download without time: %v, want %s", err, ResultDownloadFailed)
	}
	_ = s.Close()
}

// Covers AC-049, SEC-010
func TestSection_PD_AC049_FingerprintAndVerification(t *testing.T) {
	ctx := context.Background()
	// The apt configuration changed after the state was read: no download.
	h, cfg := secWorld(t)
	s, tg := runToTarget(t, h, cfg)
	c, err := s.Prove(ctx, tg)
	if err != nil {
		t.Fatal(err)
	}
	h.fingerprint2 = "fp2"
	if _, err := s.Download(ctx, c); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[SEC-010] download after a changed configuration: %v, want R16", err)
	}
	if h.did(downloadOf(t, "foo")) {
		t.Errorf("[SEC-010] the download ran")
	}
	_ = s.Close()

	// The install changed another package: Verify names it and returns no value.
	h, cfg = secWorld(t)
	inst := installOf(t, "foo")
	h.fallback = func(key string) (PlanOutput, bool) {
		q := stateQueryCommand()
		switch key {
		case q.Path + " " + strings.Join(q.Args, " "):
			for _, r := range h.ran {
				if r == inst.Path+" "+strings.Join(inst.Args, " ") {
					return PlanOutput{Stdout: "foo\tamd64\t2\tinstall\tinstalled\nsurprise\tall\t1\tinstall\tinstalled\n"}, true
				}
			}
			return PlanOutput{Stdout: "foo\tamd64\t1\tinstall\tinstalled\n"}, true
		case inst.Path + " " + strings.Join(inst.Args, " "):
			return PlanOutput{}, true
		}
		return PlanOutput{}, false
	}
	s, tg = runToTarget(t, h, cfg)
	c, _ = s.Prove(ctx, tg)
	d, _ := s.Download(ctx, c)
	a, err := s.Install(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Verify(ctx, a)
	var diff *InstallDifference
	if v != nil || !errors.As(err, &diff) || !hasString(diff.Names, "surprise") {
		t.Errorf("[AC-049] Verify = %v, %v, want the difference naming surprise", v, err)
	}
	_ = s.Close()

	// apt-get check fails: no VerifiedInstall.
	h, cfg = secWorld(t)
	s, tg = runToTarget(t, h, cfg)
	c, _ = s.Prove(ctx, tg)
	d, _ = s.Download(ctx, c)
	a, _ = s.Install(ctx, d)
	h.set(checkCommand(), PlanOutput{ExitCode: 100})
	if v, err := s.Verify(ctx, a); v != nil || err == nil {
		t.Errorf("[AC-049] Verify with a failing check = %v, %v", v, err)
	}
	_ = s.Close()

	// A journal left behind by the install: no VerifiedInstall.
	h, cfg = secWorld(t)
	s, tg = runToTarget(t, h, cfg)
	c, _ = s.Prove(ctx, tg)
	d, _ = s.Download(ctx, c)
	a, _ = s.Install(ctx, d)
	h.journal = true
	if v, err := s.Verify(ctx, a); v != nil || err == nil {
		t.Errorf("[AC-049] Verify with a journal = %v, %v", v, err)
	}
	_ = s.Close()
}

// Covers C22
func TestSection_PD_C22_RestoreMarksOnlyForTheAttempt(t *testing.T) {
	ctx := context.Background()
	h, cfg := secWorld(t)
	// foo was automatic; after the install the file lost the mark.
	h.texts[HostExtendedStates] = "Package: foo\nArchitecture: amd64\nAuto-Installed: 1\n\n"
	s, tg := runToTarget(t, h, cfg)
	c, _ := s.Prove(ctx, tg)
	d, _ := s.Download(ctx, c)
	// Before the install no apt-mark command is allowed.
	mark, _ := markAutoCommand([]string{"foo"})
	if _, err := s.run(ctx, mark, quick(time.Second), nil); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[C22] apt-mark before the install: %v, want R16", err)
	}
	a, err := s.Install(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	orig := h.fallback
	h.fallback = func(key string) (PlanOutput, bool) {
		if key == mark.Path+" "+strings.Join(mark.Args, " ") {
			h.texts[HostExtendedStates] = "Package: foo\nArchitecture: amd64\nAuto-Installed: 1\n\n"
			calls++
			return PlanOutput{}, true
		}
		return orig(key)
	}
	h.texts[HostExtendedStates] = ""
	left, err := s.RestoreMarks(ctx, a)
	if err != nil || len(left) != 0 || calls != 1 {
		t.Errorf("[C22] RestoreMarks = %v, %v after %d apt-mark calls, want one call and nothing left", left, err, calls)
	}
	_ = s.Close()
}

// Covers AC-080
func TestSection_PD_AC080_EveryRunnerIsPrivate(t *testing.T) {
	// The runner, the argument builders and the parsers are unexported: a scan of
	// the exported function names must not find any of them.
	fset := token.NewFileSet()
	banned := []string{"RunPlanCommand", "PlanCommandAllowed", "InstallCommand", "DownloadCommand", "ProofCommand", "MarkAutoCommand", "PlanArgv", "AcquireAptLocks", "ParseFullPlan", "ParseProofPlan", "Proof", "EvaluateFamily"}
	for _, path := range goFilesOf(t, ".") {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			if fd, ok := decl.(*ast.FuncDecl); ok && hasString(banned, fd.Name.Name) {
				t.Errorf("[AC-080] %s declares exported %s", filepath.Base(path), fd.Name.Name)
			}
		}
	}
}

// Covers AC-075
func TestSection_PD_AC075_PlanWithoutPinsRunsAtMostOncePerSection(t *testing.T) {
	ctx := context.Background()
	h, cfg := secWorld(t)
	h.pins = PinFacts{Known: true, Any: true}
	h.fallback = nil
	h.set(stateQueryCommand(), PlanOutput{Stdout: "grub-fix\tamd64\t1\tinstall\tinstalled\nshim-fix\tamd64\t1\tinstall\tinstalled\n"})
	moveGrub := "Inst grub-fix [1] (2 Debian:stable [amd64])\nConf grub-fix (2 Debian:stable [amd64])\n"
	h.set(fullPlanCommand(), PlanOutput{Stdout: "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + moveGrub})
	h.set(noPinsPlanCommand(), PlanOutput{Stdout: "2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + moveGrub +
		"Inst shim-fix [1] (2 Debian:stable [amd64])\nConf shim-fix (2 Debian:stable [amd64])\n"})
	s, err := OpenSection(ctx, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cs, err := s.ReadState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := s.PlanFull(ctx, cs)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		_, err := s.TargetSelected(ctx, fp, []string{"grub-fix"})
		r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
		if len(r.Groups) == 0 || r.Groups[0].Reason != GroupPinned || !hasString(r.Groups[0].Names, "shim-fix") {
			t.Errorf("[AC-075] groups %+v, want shim-fix pinned", r.Groups)
		}
	}
	runs := 0
	for _, r := range h.ran {
		if r == argvJoin(noPinsPlanCommand()) {
			runs++
		}
	}
	if runs != 1 {
		t.Errorf("[AC-075] the plan without pins ran %d times in one section, want once", runs)
	}
}

// Covers AC-075
func TestSection_PD_AC075_NoPinsOnTheHostNeedsNoExtraPlan(t *testing.T) {
	ctx := context.Background()
	h, cfg := secWorld(t)
	h.fallback = nil
	h.set(stateQueryCommand(), PlanOutput{Stdout: "grub-fix\tamd64\t1\tinstall\tinstalled\nshim-fix\tamd64\t1\tinstall\tinstalled\n"})
	moveGrub := "Inst grub-fix [1] (2 Debian:stable [amd64])\nConf grub-fix (2 Debian:stable [amd64])\n"
	h.set(fullPlanCommand(), PlanOutput{Stdout: "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + moveGrub})
	s, err := OpenSection(ctx, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cs, _ := s.ReadState(ctx)
	fp, err := s.PlanFull(ctx, cs)
	if err != nil {
		t.Fatal(err)
	}
	// shim-fix is current, nothing pins it: the family is complete with grub-fix alone.
	if tg, err := s.TargetSelected(ctx, fp, []string{"grub-fix"}); err != nil || len(tg.Tokens()) != 1 {
		t.Errorf("[AC-075] host without pins: %v, %v", tg, err)
	}
	if h.did(noPinsPlanCommand()) {
		t.Errorf("[AC-075] the plan without pins ran on a host that has no pin")
	}
	// An unreadable preferences directory: not known, so the family is incomplete.
	h.pins = PinFacts{}
	s2, err := OpenSection(ctx, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	cs2, _ := s2.ReadState(ctx)
	fp2, err := s2.PlanFull(ctx, cs2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.TargetSelected(ctx, fp2, []string{"grub-fix"}); RefusalCode(err) != PlanRefuseIncompleteFamily {
		t.Errorf("[AC-075] unreadable preferences: %v, want R17", err)
	}
}
