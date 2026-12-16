package maintenance

import (
	"strings"
	"testing"
)

func argvJoin(c PlanCommand) string { return c.Path + " " + strings.Join(c.Args, " ") }

func TestPlanArgv_PD_AC060_InstallListIsExactlyTheDesignedOne(t *testing.T) {
	c, err := InstallCommand([]string{"sec-a", "ms:i386"})
	if err != nil {
		t.Fatal(err)
	}
	want := "/usr/bin/apt-get --trivial-only --no-remove --only-upgrade --no-install-recommends -o APT::Cmd::Pattern-Only=true -o Acquire::Retries=0 " +
		"-o Dpkg::Options::=--force-confold -o Dpkg::Options::=--force-confdef -o APT::Get::Assume-Yes=false -o APT::Get::Force-Yes=false " +
		"-o Debug::NoLocking=true -o APT::Get::Fix-Broken=false -o APT::Get::allow-downgrades=false -o APT::Get::allow-remove-essential=false " +
		"-o APT::Get::allow-change-held-packages=false -o APT::Get::AllowUnauthenticated=false -o APT::Get::AutomaticRemove=false install -- sec-a ms:i386"
	if got := argvJoin(c); got != want {
		t.Errorf("[AC-060] install argv =\n%s\nwant\n%s", got, want)
	}
}

func TestPlanArgv_PD_AC060_ProofListDropsTheTwoGuards(t *testing.T) {
	inst, _ := InstallCommand([]string{"sec-a"})
	p, err := ProofCommand([]string{"sec-a"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Args[0] != "-s" || hasString(p.Args, "--trivial-only") || hasString(p.Args, "--no-remove") {
		t.Errorf("[AC-060] proof argv %v must start with -s and carry neither --trivial-only nor --no-remove", p.Args)
	}
	rest := strings.Join(inst.Args[2:], " ")
	if !strings.Contains(strings.Join(p.Args[1:], " "), rest) {
		t.Errorf("[AC-060] the proof must otherwise equal the install list:\n%v\n%v", p.Args, inst.Args)
	}
}

func TestPlanArgv_PD_AC060_NoVersionOperandAndNoOptionFromATokenSource(t *testing.T) {
	for _, tok := range []string{"foo=1.0", "-oX=y", "--allow-downgrades", "foo-", "foo/unstable", "foo bar", "Foo", "", "foo=", "*", "^foo$", "foo:", "foo*"} {
		for _, build := range []func([]string) (PlanCommand, error){InstallCommand, ProofCommand, DownloadCommand, MarkAutoCommand} {
			if _, err := build([]string{"ok-pkg", tok}); err == nil {
				t.Errorf("[AC-060][AC-042] token %q reached an argument list", tok)
			}
		}
	}
	for _, build := range []func([]string) (PlanCommand, error){InstallCommand, ProofCommand, DownloadCommand, MarkAutoCommand} {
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
	for name, build := range map[string]func([]string) (PlanCommand, error){"install": InstallCommand, "proof": ProofCommand, "download": DownloadCommand, "mark": MarkAutoCommand} {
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
	f := argvJoin(FullPlanCommand())
	for _, must := range []string{"-s ", "Debug::NoLocking=true", "APT::Get::Fix-Broken=false", "allow-downgrades=false", "allow-remove-essential=false", "AutomaticRemove=false", " dist-upgrade"} {
		if !strings.Contains(f, must) {
			t.Errorf("[AC-060] full plan argv lacks %q: %s", must, f)
		}
	}
	if strings.Contains(f, "--no-remove") {
		t.Error("[AC-047] F must not carry --no-remove: a removal has to show in the plan")
	}
	c := CheckCommand()
	if got := strings.Join(c.Args, " "); got != "-o Debug::NoLocking=true -o APT::Get::Fix-Broken=false check" {
		t.Errorf("[AC-076][C24] check argv = %q", got)
	}
}

func TestPlanArgv_PD_AC060_CatFileOnlyForListFiles(t *testing.T) {
	if c, err := CatFileCommand("/var/lib/apt/lists/x_Packages.lz4"); err != nil || c.Path != AptHelperPath || c.Args[0] != "cat-file" {
		t.Errorf("[AC-060] cat-file = %+v, %v", c, err)
	}
	for _, f := range []string{"/etc/shadow", "/var/lib/apt/lists/../../etc/shadow", "-x", ""} {
		if _, err := CatFileCommand(f); err == nil {
			t.Errorf("[AC-060] cat-file of %q must be refused", f)
		}
	}
}

func TestPlanArgv_PD_AC060_CommandAllowedIsEqualityWithTheRebuiltList(t *testing.T) {
	plan := PlanArgv{Tokens: []string{"aa", "bb:i386"}, ListFiles: []string{"/var/lib/apt/lists/x_Packages.lz4"}, MarkTokens: []string{"aa"}}
	inst, _ := InstallCommand(plan.Tokens)
	proof, _ := ProofCommand(plan.Tokens)
	dl, _ := DownloadCommand(plan.Tokens)
	mark, _ := MarkAutoCommand(plan.MarkTokens)
	cat, _ := CatFileCommand(plan.ListFiles[0])
	allowed := []PlanCommand{inst, proof, dl, mark, cat, FullPlanCommand(), CheckCommand(), IndexTargetsCommand(), StrictRefreshCommand(), StateQueryCommand(), AuditCommand(), NativeArchCommand()}
	for _, c := range allowed {
		if !PlanCommandAllowed(plan, c.Path, c.Args) {
			t.Errorf("[AC-060] the designed command %s was refused", argvJoin(c))
		}
	}
	mutate := func(c PlanCommand, f func(a []string) []string) (string, []string) {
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
		"cat-file of another file": func() (string, []string) { return AptHelperPath, []string{"cat-file", "/etc/shadow"} },
		"remove":                   func() (string, []string) { return AptGetPath, []string{"remove", "aa"} },
		"plain upgrade":            func() (string, []string) { return AptGetPath, []string{"-y", "upgrade"} },
		"empty":                    func() (string, []string) { return "", nil },
		"check without the option": func() (string, []string) { return AptGetPath, []string{"check"} },
	}
	for name, f := range cases {
		path, args := f()
		if PlanCommandAllowed(plan, path, args) {
			t.Errorf("[AC-060] %s must be refused: %s %v", name, path, args)
		}
	}
	if PlanCommandAllowed(PlanArgv{}, inst.Path, inst.Args) {
		t.Error("[AC-060] an install is not allowed without a saved plan")
	}
}

func TestArchive_PD_AC033_UbuntuRowIgnoresCodenameWhenItNamesASuite(t *testing.T) {
	row, _ := ArchiveRowFor(OSRelease{ID: "ubuntu", Codename: "noble"})
	t1 := IndexTarget{Origin: "Ubuntu", Label: "Ubuntu", Codename: "noble", Suite: "noble-security", CreatedBy: "Packages", Filename: "/var/lib/apt/lists/x"}
	if !row.matches(t1) {
		t.Error("[AC-033] the Ubuntu security stanza must match")
	}
	t2 := t1
	t2.Suite = "noble-updates"
	if row.matches(t2) {
		t.Error("[AC-033] noble-updates is not the security archive")
	}
	d := debianRow(t, "trixie")
	t3 := IndexTarget{Origin: "Debian", Label: "Debian-Security", Codename: "trixie-security", Suite: "stable-security", CreatedBy: "Packages"}
	if !d.matches(t3) {
		t.Error("[AC-033] the Debian security stanza must match whatever its suite")
	}
	t3.Codename = "trixie"
	if d.matches(t3) {
		t.Error("[AC-033] the Debian row needs the -security codename")
	}
}
