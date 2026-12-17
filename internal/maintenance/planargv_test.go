package maintenance

import (
	"strings"
	"testing"
)

func argvJoin(c planCommand) string { return c.Path + " " + strings.Join(c.Args, " ") }

func TestPlanArgv_PD_AC060_InstallListIsExactlyTheDesignedOne(t *testing.T) {
	c, err := installCommand([]string{"sec-a", "ms:i386"})
	if err != nil {
		t.Fatal(err)
	}
	want := "/usr/bin/apt-get --trivial-only --no-remove -o Dpkg::Use-Pty=0 --only-upgrade --no-install-recommends -o APT::Cmd::Pattern-Only=true -o Acquire::Retries=0 " +
		"-o Dpkg::Options::=--force-confold -o Dpkg::Options::=--force-confdef -o APT::Get::Assume-Yes=false -o APT::Get::Force-Yes=false " +
		"-o Debug::NoLocking=true -o APT::Get::Fix-Broken=false -o APT::Get::allow-downgrades=false -o APT::Get::allow-remove-essential=false " +
		"-o APT::Get::allow-change-held-packages=false -o APT::Get::AllowUnauthenticated=false -o APT::Get::AutomaticRemove=false install -- sec-a ms:i386"
	if got := argvJoin(c); got != want {
		t.Errorf("[AC-060] install argv =\n%s\nwant\n%s", got, want)
	}
}

func TestPlanArgv_PD_AC060_ProofListDropsTheTwoGuards(t *testing.T) {
	inst, _ := installCommand([]string{"sec-a"})
	p, err := proofCommand([]string{"sec-a"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Args[0] != "-s" || hasString(p.Args, "--trivial-only") || hasString(p.Args, "--no-remove") {
		t.Errorf("[AC-060] proof argv %v must start with -s and carry neither --trivial-only nor --no-remove", p.Args)
	}
	rest := strings.Join(inst.Args[len(installFront):], " ")
	if !strings.Contains(strings.Join(p.Args[1:], " "), rest) {
		t.Errorf("[AC-060] the proof must otherwise equal the install list:\n%v\n%v", p.Args, inst.Args)
	}
}

func TestPlanArgv_PD_AC060_NoVersionOperand(t *testing.T) {
	for _, tok := range []string{"foo=1.0", "-oX=y", "--allow-downgrades", "foo-", "foo/unstable", "foo bar", "Foo", "", "foo=", "*", "^foo$", "foo:", "foo*"} {
		for _, build := range []func([]string) (planCommand, error){installCommand, proofCommand, downloadCommand, markAutoCommand} {
			if _, err := build([]string{"ok-pkg", tok}); err == nil {
				t.Errorf("[AC-060][AC-042] token %q reached an argument list", tok)
			}
		}
	}
	for _, build := range []func([]string) (planCommand, error){installCommand, proofCommand, downloadCommand, markAutoCommand} {
		if _, err := build(nil); err == nil {
			t.Error("[AC-060] an empty token list must be refused")
		}
		if _, err := build([]string{"aa", "aa"}); err == nil {
			t.Error("[AC-060] a repeated token must be refused")
		}
		many := make([]string, MaxPlanTokens+1)
		for i := range many {
			many[i] = "pk" + strings.Repeat("a", i%7) + string(rune('a'+i/26%26)) + string(rune('a'+i%26)) + strings.Repeat("b", i/676)
		}
		if _, err := build(many); err == nil {
			t.Errorf("[AC-060] more than %d tokens must be refused", MaxPlanTokens)
		}
	}
}

func TestPlanArgv_PD_AC060_TokensComeAfterDoubleDash(t *testing.T) {
	for name, build := range map[string]func([]string) (planCommand, error){"install": installCommand, "proof": proofCommand, "download": downloadCommand, "mark": markAutoCommand} {
		c, err := build([]string{"aa", "bb:i386"})
		if err != nil {
			t.Fatal(err)
		}
		n := len(c.Args)
		if c.Args[n-3] != "--" || c.Args[n-2] != "aa" || c.Args[n-1] != "bb:i386" {
			t.Errorf("[AC-060] %s: argv tail = %v, want -- aa bb:i386", name, c.Args[n-3:])
		}
		for _, a := range c.Args[:n-3] {
			if a == "aa" || a == "bb:i386" {
				t.Errorf("[AC-060] %s: a token appears before --", name)
			}
		}
	}
}

func TestPlanArgv_PD_AC060_FullPlanAndCheckForceTheirOptions(t *testing.T) {
	f := argvJoin(fullPlanCommand())
	for _, must := range []string{"-s ", "Debug::NoLocking=true", "APT::Get::Fix-Broken=false", "allow-downgrades=false", "allow-remove-essential=false", "AutomaticRemove=false", " dist-upgrade"} {
		if !strings.Contains(f, must) {
			t.Errorf("[AC-060] full plan argv lacks %q: %s", must, f)
		}
	}
	if strings.Contains(f, "--no-remove") {
		t.Error("[AC-047] F must not carry --no-remove: a removal has to show in the plan")
	}
	c := checkCommand()
	if got := strings.Join(c.Args, " "); got != "-o Debug::NoLocking=true -o APT::Get::Fix-Broken=false check" {
		t.Errorf("[AC-076][C24] check argv = %q", got)
	}
}

func TestPlanArgv_PD_AC060_CatFileOnlyForListFiles(t *testing.T) {
	if c, err := catFileCommand("/var/lib/apt/lists/x_Packages.lz4"); err != nil || c.Path != aptHelperPath || c.Args[0] != "cat-file" {
		t.Errorf("[AC-060] cat-file = %+v, %v", c, err)
	}
	for _, f := range []string{"/etc/shadow", "/var/lib/apt/lists/../../etc/shadow", "-x", ""} {
		if _, err := catFileCommand(f); err == nil {
			t.Errorf("[AC-060] cat-file of %q must be refused", f)
		}
	}
}

func TestPlanArgv_PD_AC060_CommandAllowedIsEqualityWithTheRebuiltList(t *testing.T) {
	plan := planArgv{Tokens: []string{"aa", "bb:i386"}, Confirmed: true, Installed: true, ListFiles: []string{"/var/lib/apt/lists/x_Packages.lz4"}, MarkTokens: []string{"aa"}}
	inst, _ := installCommand(plan.Tokens)
	proof, _ := proofCommand(plan.Tokens)
	dl, _ := downloadCommand(plan.Tokens)
	mark, _ := markAutoCommand(plan.MarkTokens)
	cat, _ := catFileCommand(plan.ListFiles[0])
	allowed := []planCommand{inst, proof, dl, mark, cat, fullPlanCommand(), checkCommand(), indexTargetsCommand(), StrictRefreshCommand(), stateQueryCommand(), auditCommand(), nativeArchCommand()}
	for _, c := range allowed {
		if !planCommandAllowed(plan, c.Path, c.Args) {
			t.Errorf("[AC-060] the designed command %s was refused", argvJoin(c))
		}
	}
	mutate := func(c planCommand, f func(a []string) []string) (string, []string) {
		return c.Path, f(append([]string{}, c.Args...))
	}
	cases := map[string]func() (string, []string){
		"another program":       func() (string, []string) { return "/bin/sh", inst.Args },
		"install with one more": func() (string, []string) { return mutate(inst, func(a []string) []string { return append(a, "cc") }) },
		"install with one less": func() (string, []string) { return mutate(inst, func(a []string) []string { return a[:len(a)-1] }) },
		"install with a version": func() (string, []string) {
			return mutate(inst, func(a []string) []string { a[len(a)-1] = "bb:i386=1"; return a })
		},
		"install without --": func() (string, []string) {
			return mutate(inst, func(a []string) []string { return append(a[:len(a)-3], a[len(a)-2:]...) })
		},
		"install without no-remove": func() (string, []string) {
			return mutate(inst, func(a []string) []string { return append(a[:1], a[2:]...) })
		},
		"install with a forced option": func() (string, []string) {
			return mutate(inst, func(a []string) []string { return append([]string{"--allow-downgrades"}, a...) })
		},
		"install reordered": func() (string, []string) {
			return mutate(inst, func(a []string) []string { n := len(a); a[n-1], a[n-2] = a[n-2], a[n-1]; return a })
		},
		"cat-file of another file": func() (string, []string) { return aptHelperPath, []string{"cat-file", "/etc/shadow"} },
		"remove":                   func() (string, []string) { return aptGetPath, []string{"remove", "aa"} },
		"plain upgrade":            func() (string, []string) { return aptGetPath, []string{"-y", "upgrade"} },
		"empty":                    func() (string, []string) { return "", nil },
		"check without the option": func() (string, []string) { return aptGetPath, []string{"check"} },
	}
	for name, f := range cases {
		path, args := f()
		if planCommandAllowed(plan, path, args) {
			t.Errorf("[AC-060] %s must be refused: %s %v", name, path, args)
		}
	}
	if planCommandAllowed(planArgv{}, inst.Path, inst.Args) {
		t.Error("[AC-060] an install is not allowed without a saved plan")
	}
}

func TestArchive_PD_AC033_UbuntuRowIgnoresCodenameWhenItNamesASuite(t *testing.T) {
	row, _ := archiveRowFor(osRelease{ID: "ubuntu", Codename: "noble"})
	t1 := indexTarget{Origin: "Ubuntu", Label: "Ubuntu", Codename: "noble", Suite: "noble-security", CreatedBy: "Packages", Filename: "/var/lib/apt/lists/x"}
	if !row.matches(t1) {
		t.Error("[AC-033] the Ubuntu security stanza must match")
	}
	t2 := t1
	t2.Suite = "noble-updates"
	if row.matches(t2) {
		t.Error("[AC-033] noble-updates is not the security archive")
	}
	d, _ := archiveRowFor(debianRow(t, "trixie"))
	t3 := indexTarget{Origin: "Debian", Label: "Debian-Security", Codename: "trixie-security", Suite: "stable-security", CreatedBy: "Packages"}
	if !d.matches(t3) {
		t.Error("[AC-033] the Debian security stanza must match whatever its suite")
	}
	t3.Codename = "trixie"
	if d.matches(t3) {
		t.Error("[AC-033] the Debian row needs the -security codename")
	}
}

// Download and install are allowed only for a confirmed plan, and apt-mark only
// after the install ran (C28): an unconfirmed target can only be simulated.
// Covers AC-060
func TestPlanArgv_PD_AC060_DownloadInstallAndMarksNeedTheirStep(t *testing.T) {
	tokens := []string{"aa", "bb:i386"}
	proof, _ := proofCommand(tokens)
	dl, _ := downloadCommand(tokens)
	inst, _ := installCommand(tokens)
	mark, _ := markAutoCommand([]string{"aa"})
	for name, tc := range map[string]struct {
		plan  planArgv
		allow []planCommand
		deny  []planCommand
	}{
		"nothing known":       {planArgv{}, nil, []planCommand{proof, dl, inst, mark}},
		"tokens, unconfirmed": {planArgv{Tokens: tokens, MarkTokens: []string{"aa"}}, []planCommand{proof}, []planCommand{dl, inst, mark}},
		"confirmed":           {planArgv{Tokens: tokens, Confirmed: true, MarkTokens: []string{"aa"}}, []planCommand{proof, dl, inst}, []planCommand{mark}},
		"installed":           {planArgv{Tokens: tokens, Confirmed: true, Installed: true, MarkTokens: []string{"aa"}}, []planCommand{proof, dl, inst, mark}, nil},
	} {
		for _, c := range tc.allow {
			if !planCommandAllowed(tc.plan, c.Path, c.Args) {
				t.Errorf("[AC-060] %s: %s was refused", name, argvJoin(c))
			}
		}
		for _, c := range tc.deny {
			if planCommandAllowed(tc.plan, c.Path, c.Args) {
				t.Errorf("[AC-060] %s: %s was allowed", name, argvJoin(c))
			}
		}
	}
	for _, c := range []planCommand{aptConfigCommand(), noPinsPlanCommand()} {
		if !planCommandAllowed(planArgv{}, c.Path, c.Args) {
			t.Errorf("[AC-060] the fixed command %s was refused", argvJoin(c))
		}
	}
}
