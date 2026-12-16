package maintenance

import (
	"fmt"
	"strings"
	"testing"
)

// Added by QA Engineer (PATCH-DASH-001 slice 8). The closed family table pinned
// name by name from ADD AD-013 (not from the code), the target builders'
// exclusions and limits, and every size limit at its exact edge. Synthetic data.

// Covers AC-063
func TestFamilies_PD_AC063_QA_EveryNameOfTheAddTableIsPinned(t *testing.T) {
	type tc struct {
		name string
		pve  bool
		id   string
	}
	var cases []tc
	add := func(id string, pve bool, names ...string) {
		for _, n := range names {
			cases = append(cases, tc{n, pve, id})
		}
	}
	// Row 1 exceptions to rows 2 and 7/8.
	add("proxmox_ve", false, "proxmox-kernel-helper", "librados2-perl")
	// Row 2.
	add("proxmox_kernel", false, "proxmox-kernel-6.8", "proxmox-kernel-7.0.2-6-pve", "proxmox-headers-6.8", "pve-kernel-5.15", "pve-kernel-6.8.12-1-pve",
		"pve-headers-5.15", "pve-headers", "proxmox-default-kernel", "proxmox-default-headers")
	// Row 3.
	add("rpi_kernel", false, "raspberrypi-kernel", "raspberrypi-kernel-headers", "libraspberrypi0", "libraspberrypi-bin", "raspberrypi-bootloader", "raspi-firmware", "rpi-eeprom")
	// Row 4, which also takes proxmox-grub from row 7.
	add("boot_loader", false, "grub-pc", "grub-efi-amd64-signed", "grub2-common", "shim-signed", "shim-helpers-amd64-signed", "proxmox-grub")
	// Row 5.
	add("systemd", false, "systemd", "systemd-sysv", "systemd-timesyncd", "systemd-boot-efi", "libsystemd0", "libsystemd-shared", "libudev1", "udev",
		"libpam-systemd", "libnss-systemd", "libnss-resolve", "libnss-myhostname", "libnss-mymachines")
	// Row 6.
	add("zfs", false, "zfsutils-linux", "zfs-zed", "zfs-initramfs", "libzfs4linux", "libzfs6linux", "libzpool5linux", "libnvpair3linux", "libuutil3linux", "spl-dkms", "spl", "python3-pyzfs", "libpam-zfs")
	// Row 7, always.
	add("proxmox_ve", false, "pve-manager", "pve-cluster", "libpve-common-perl", "proxmox-widget-toolkit", "proxmox-backup-client", "libproxmox-rs-perl",
		"corosync", "corosync-qdevice", "libcorosync-common4", "libknet1", "libnozzle1", "libqb100", "qemu-server", "lxc-pve", "lxcfs", "novnc-pve",
		"spiceterm", "vncterm", "libcfg7", "libcmap4", "libcpg4", "libquorum5", "libvotequorum8")
	// Row 7, only on a Proxmox VE host.
	pveOnly := []string{"frr", "frr-pythontools", "swtpm", "swtpm-tools", "liblvm2cmd2.03", "libdevmapper1.02.1", "sg3-utils", "sg3-utils-udev", "libsgutils2-1.46-2",
		"librrd8", "ifupdown2", "libtpms0", "ksm-control-daemon", "lvm2", "dmsetup", "dmeventd", "apparmor", "libapparmor1", "rrdcached", "libcrypt-openssl-rsa-perl"}
	add("proxmox_ve", true, pveOnly...)
	// Row 8.
	add("ceph", false, "ceph", "ceph-common", "ceph-fuse", "librados2", "librbd1", "librgw2", "libcephfs2", "python3-ceph-argparse", "python3-cephfs", "radosgw", "rbd-fuse",
		"python3-rados", "python3-rbd", "python3-rgw", "libsqlite3-mod-ceph")
	// Row 9.
	add("gpu", false, "nvidia-smi", "nvidia-driver", "libnvidia-ml1", "xserver-xorg-video-nvidia", "nvidia-settings", "amdgpu-install", "rocm-core", "rocm-smi",
		"libcuda1", "libnvcuvid1", "rock-dkms")
	var plain []string
	plain = append(plain, "chrony", "smartmontools", "libjs-extjs", "libjs-qrcodejs", "fonts-font-logos", "uuid-runtime", "apache2-bin", "containerd.io",
		"linux-libc-dev", "dkms", "curl", "libc6", "openssl",
		"libnvidia-container1", "libnvidia-container-tools", "libnvidia-container", "nvidia-container-toolkit", "nvidia-container-runtime", "nvidia-docker2")
	for _, c := range cases {
		f, ok := FamilyOf(c.name, c.pve)
		if !ok || f.ID != c.id {
			t.Errorf("[AC-063] %s (pve=%v): family %q (found %v), want %s", c.name, c.pve, f.ID, ok, c.id)
		}
		if c.id != "proxmox_ve" && c.pve {
			t.Errorf("bad test row %s", c.name)
		}
		wantKernel := c.id == "proxmox_kernel" || c.id == "rpi_kernel"
		if ok && f.Kernel != wantKernel {
			t.Errorf("[AC-063] %s: kernel flag %v, want %v", c.name, f.Kernel, wantKernel)
		}
	}
	for _, n := range pveOnly {
		if f, ok := FamilyOf(n, false); ok {
			t.Errorf("[AC-063] %s belongs to %s without pve-manager, want none", n, f.ID)
		}
	}
	for _, n := range plain {
		for _, pve := range []bool{false, true} {
			if f, ok := FamilyOf(n, pve); ok {
				t.Errorf("[AC-063] %s (pve=%v) belongs to %s, want none", n, pve, f.ID)
			}
		}
	}
}

// Covers AC-063
func TestFamilies_PD_AC063_QA_DKMSFamiliesByStem(t *testing.T) {
	state := qaState(t,
		qaRow("foo-dkms", "amd64", "1", "install"),
		qaRow("foo-bar-dkms", "amd64", "1", "install"),
		qaRow("ab-dkms", "amd64", "1", "install"))
	_, changes := qaPlan(t, state, qaInst("foo-bar-dkms", "1", "2", "amd64")+qaConf("foo-bar-dkms", "2", "amd64")+
		"Inst qux-dkms (1 Debian:stable [all])\nConf qux-dkms (1 Debian:stable [all])\n")
	set := newFamilySet(state, changes)
	for name, stem := range map[string]string{
		"foo-dkms": "foo", "foo": "foo", "foo-utils": "foo", "libfoo1": "foo",
		"foo-bar-utils": "foo-bar", "foo-bar": "foo-bar", "libfoo-bar2": "foo-bar",
		"qux-tools": "qux", "libqux0": "qux", "qux-dkms": "qux",
	} {
		f, ok := set.Of(name)
		if !ok || f.ID != "dkms" || f.Stem != stem {
			t.Errorf("[AC-063] %s: family %+v (found %v), want dkms %s", name, f, ok, stem)
		}
	}
	for _, name := range []string{"ab-tools", "ab", "libab1", "fo", "curl"} {
		if f, ok := set.Of(name); ok {
			t.Errorf("[AC-063] %s is in %+v, want none (a stem of two characters makes no family)", name, f)
		}
	}
	a, _ := set.Of("foo-utils")
	b, _ := set.Of("foo-bar-utils")
	if a.Key() == b.Key() {
		t.Errorf("[AC-063] two modules share the family key %s", a.Key())
	}
}

// Two DKMS modules are two families: an unmoved upgrade of the other module is
// not a missing part of this one.
// Covers AC-063
func TestFamilies_PD_AC063_QA_DKMSModulesAreSeparateFamilies(t *testing.T) {
	state := qaState(t,
		qaRow("foo-dkms", "amd64", "1", "install"),
		qaRow("foo-utils", "amd64", "1", "install"),
		qaRow("bar-dkms", "amd64", "1", "install"),
		qaRow("bar-utils", "amd64", "1", "install"))
	plan, changes := qaPlan(t, state, qaInst("foo-utils", "1", "2", "amd64")+qaInst("bar-utils", "1", "2", "amd64")+
		qaConf("foo-utils", "2", "amd64")+qaConf("bar-utils", "2", "amd64")+
		"2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	tg, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, []string{"foo-utils"})
	if err != nil || len(tg.Changes) != 1 {
		t.Errorf("[AC-063] foo-utils: %v %+v, want it approved: bar is another family", err, tg)
	}
}

// Security only never puts a kernel or GPU package, or a held one, in T, even if
// F lists it and a counted index offers it, and it names what it left out.
// Covers AC-044, AC-034
func TestSecurityTarget_PD_AC044_QA_KernelGPUAndHeldAreLeftOut(t *testing.T) {
	state := qaState(t,
		qaRow("linux-image-6.1-amd64", "amd64", "1", "install"),
		qaRow("nvidia-driver", "amd64", "1", "install"),
		qaRow("held-x", "amd64", "1", "hold"),
		qaRow("curl", "amd64", "1", "install"))
	text := ""
	for _, n := range []string{"linux-image-6.1-amd64", "nvidia-driver", "held-x", "curl"} {
		text += qaInst(n, "1", "2", "amd64") + qaConf(n, "2", "amd64")
	}
	plan, changes := qaPlan(t, state, text+"4 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	counted := newIndexOffers()
	for _, n := range []string{"linux-image-6.1-amd64", "nvidia-driver", "held-x", "curl"} {
		if err := counted.add(n, "amd64", "2"); err != nil {
			t.Fatal(err)
		}
	}
	tg, err := securityTarget(securityInput{targetInput: targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, Counted: counted})
	if err != nil {
		t.Fatal(err)
	}
	if got := tg.Tokens(); len(got) != 1 || got[0] != "curl" {
		t.Fatalf("[AC-044] T = %v, want curl alone", got)
	}
	reasons := map[string]string{}
	for _, it := range tg.LeftOut.Items {
		reasons[it.Name] = it.Reason
	}
	want := map[string]string{"linux-image-6.1-amd64": LeftOutKernelGPU, "nvidia-driver": LeftOutKernelGPU, "held-x": LeftOutHeld}
	for n, r := range want {
		if reasons[n] != r {
			t.Errorf("[AC-034] %s left out as %q, want %q (all: %v)", n, reasons[n], r, reasons)
		}
	}
	if _, bad := reasons["curl"]; bad {
		t.Errorf("[AC-034] curl is in T and must not be listed as left out")
	}
}

// Covers AC-045
func TestTarget_PD_AC045_QA_PackageLimitsAreExact(t *testing.T) {
	build := func(n int) (*dpkgState, *simPlan, []PlanChange, []string) {
		var rows, text []string
		var names []string
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("pk%04d", i)
			names = append(names, name)
			rows = append(rows, qaRow(name, "amd64", "1", "install"))
			text = append(text, qaInst(name, "1", "2", "amd64"))
		}
		state := qaState(t, rows...)
		plan, changes := qaPlan(t, state, strings.Join(text, "")+fmt.Sprintf("%d upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n", n))
		return state, plan, changes, names
	}
	// Patch selected: Limit counts packages of T.
	state, plan, changes, names := build(3)
	in := targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}
	in.Limit = 3
	if _, err := selectedTarget(in, names); err != nil {
		t.Errorf("[AC-045] a selection of exactly the limit: %v", err)
	}
	in.Limit = 2
	_, err := selectedTarget(in, names)
	wantRefusal(t, err, PlanRefusePlanUnverified)
	// Security only: the default limit is MaxPlanTokens, and a larger Limit does not raise it.
	for _, tcase := range []struct {
		n, limit int
		ok       bool
	}{{MaxPlanTokens, 0, true}, {MaxPlanTokens + 1, 0, false}, {MaxPlanTokens + 1, 100000, false}, {10, 9, false}, {10, 10, true}} {
		state, plan, changes, names := build(tcase.n)
		counted := newIndexOffers()
		for _, n := range names {
			_ = counted.add(n, "amd64", "2")
		}
		_, err := securityTarget(securityInput{
			targetInput: targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Limit: tcase.limit},
			Counted:     counted})
		if tcase.ok && err != nil {
			t.Errorf("[AC-045] %d packages, limit %d: %v", tcase.n, tcase.limit, err)
		}
		if !tcase.ok {
			wantRefusal(t, err, PlanRefusePlanUnverified)
		}
	}
}

// Covers AC-044
func TestSelection_PD_AC044_QA_NameCountLimitIsExact(t *testing.T) {
	var rows []string
	var names []string
	for i := 0; i < MaxSelectedNames+1; i++ {
		n := fmt.Sprintf("pk%03d", i)
		names = append(names, n)
		rows = append(rows, qaRow(n, "amd64", "1", "install"))
	}
	state := qaState(t, rows...)
	if err := checkSelectionEarly(state, testClass, names[:MaxSelectedNames]); err != nil {
		t.Errorf("[AC-044] %d names: %v", MaxSelectedNames, err)
	}
	wantRefusal(t, checkSelectionEarly(state, testClass, names), PlanRefuseInvalidSelection)
	if MaxSelectedNames != 100 || MaxPlanTokens != 500 {
		t.Errorf("[AC-044] limits changed: names %d, tokens %d, FRD section 7 says 100 and 500", MaxSelectedNames, MaxPlanTokens)
	}
}

// Covers AC-050
func TestSimulation_PD_AC050_QA_SizeLimitsAreExact(t *testing.T) {
	line := func(total int) string {
		head, tail := "Inst foo [1.0] (2.0 ", " [amd64])"
		return head + strings.Repeat("x", total-len(head)-len(tail)) + tail
	}
	if l := line(maxPlanLine); len(l) != 4096 {
		t.Fatalf("test line is %d bytes", len(l))
	}
	if _, err := parseProofPlan(PlanOutput{Stdout: line(maxPlanLine) + "\n"}); err != nil {
		t.Errorf("[AC-050] a plan line of exactly %d bytes: %v", maxPlanLine, err)
	}
	_, err := parseProofPlan(PlanOutput{Stdout: line(maxPlanLine+1) + "\n"})
	wantRefusal(t, err, PlanRefusePlanUnverified)

	// Trailing groups: exactly 1024 bytes pass, 1025 do not.
	trail := func(n int) string { return " [" + strings.Repeat("y", n-3) + "]" }
	base := "Inst foo [1.0] (2.0 Debian:stable [amd64])"
	if _, err := parseProofPlan(PlanOutput{Stdout: base + trail(maxTrailBytes) + "\n"}); err != nil {
		t.Errorf("[AC-050] trailing text of exactly %d bytes: %v", maxTrailBytes, err)
	}
	_, err = parseProofPlan(PlanOutput{Stdout: base + trail(maxTrailBytes+1) + "\n"})
	wantRefusal(t, err, PlanRefusePlanUnverified)

	// Number of lines.
	many := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "Inst p%05d [1] (2 Debian:stable [amd64])\n", i)
		}
		return b.String()
	}
	if _, err := parseProofPlan(PlanOutput{Stdout: many(MaxPlanChanges)}); err != nil {
		t.Errorf("[AC-050] %d plan lines: %v", MaxPlanChanges, err)
	}
	_, err = parseProofPlan(PlanOutput{Stdout: many(MaxPlanChanges + 1)})
	wantRefusal(t, err, PlanRefusePlanUnverified)

	// Output size: ignored filler lines up to exactly the limit.
	filler := func(total int) string {
		var b strings.Builder
		for b.Len() < total-1001 {
			b.WriteString(strings.Repeat("z", 999) + "\n")
		}
		rest := total - b.Len()
		b.WriteString(strings.Repeat("z", rest-1) + "\n")
		return b.String()
	}
	if s := filler(MaxSimulationBytes); len(s) != MaxSimulationBytes {
		t.Fatalf("filler is %d bytes", len(s))
	}
	if _, err := parseProofPlan(PlanOutput{Stdout: filler(MaxSimulationBytes)}); err != nil {
		t.Errorf("[AC-050] output of exactly %d bytes: %v", MaxSimulationBytes, err)
	}
	_, err = parseProofPlan(PlanOutput{Stdout: filler(MaxSimulationBytes + 1)})
	wantRefusal(t, err, PlanRefusePlanUnverified)

	// Digits of a summary count: 7 are read, 8 are not a summary.
	p, _ := parseFullPlan(PlanOutput{Stdout: "0 upgraded, 0 newly installed, 0 to remove and 9999999 not upgraded.\n"})
	if p.summary == nil {
		t.Errorf("[AC-050] a 7-digit count is not read")
	}
	p, _ = parseFullPlan(PlanOutput{Stdout: "0 upgraded, 0 newly installed, 0 to remove and 10000000 not upgraded.\n"})
	if p.summary != nil {
		t.Errorf("[AC-050] an 8-digit count was read")
	}
}

// Covers AC-050
func TestSimulation_PD_AC050_QA_ParsingDetailsThatDecideProof(t *testing.T) {
	// Two kept-back blocks make the proof unknown.
	p, _ := parseFullPlan(PlanOutput{Stdout: "The following packages have been kept back:\n  a-pkg\nThe following packages have been kept back:\n  a-pkg\n0 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n"})
	if got := p.proof(stateForProof(t, p, "zz-pkg", "amd64"), "zz-pkg", "amd64"); got != proofUnknown {
		t.Errorf("[AC-075] proof after two kept-back blocks = %v, want proofUnknown", got)
	}
	// A summary with a list larger than the count.
	p, _ = parseFullPlan(PlanOutput{Stdout: "The following packages have been kept back:\n  a-pkg b-pkg\n0 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n"})
	if got := p.proof(stateForProof(t, p, "a-pkg", "amd64"), "a-pkg", "amd64"); got != proofKeptBack {
		t.Errorf("[AC-075] kept-back member = %v", got)
	}
	// A configure line that names another version than its Inst line.
	_, err := parseProofPlan(PlanOutput{Stdout: "Inst foo [1.0] (2.0 Debian:stable [amd64])\nConf foo (3.0 Debian:stable [amd64])\n"})
	wantRefusal(t, err, PlanRefusePlanUnverified)
	// A configure line for a removal.
	_, err = parseProofPlan(PlanOutput{Stdout: "Remv foo [1.0]\nConf foo (2.0 Debian:stable [amd64])\n"})
	wantRefusal(t, err, PlanRefusePlanUnverified)
	// Purge lines and configure lines with an old version.
	_, err = parseProofPlan(PlanOutput{Stdout: "Purg foo [1.0]\n"})
	wantRefusal(t, err, PlanRefusePlanUnverified)
	_, err = parseProofPlan(PlanOutput{Stdout: "Inst foo [1.0] (2.0 Debian:stable [amd64])\nConf foo [1.0] (2.0 Debian:stable [amd64])\n"})
	wantRefusal(t, err, PlanRefusePlanUnverified)
	// Text after a removal token that is not a bracket.
	_, err = parseProofPlan(PlanOutput{Stdout: "Remv foo [1.0] garbage\n"})
	wantRefusal(t, err, PlanRefusePlanUnverified)
	_, err = parseProofPlan(PlanOutput{Stdout: "Remv foo garbage\n"})
	wantRefusal(t, err, PlanRefusePlanUnverified)
	// stderr cut does not matter to the parser of a successful stdout, but a cut stdout does.
	_, err = parseProofPlan(PlanOutput{Stdout: "Inst foo [1.0] (2.0 Debian:stable [amd64])\n", StdoutCut: true})
	wantRefusal(t, err, PlanRefusePlanUnverified)
	_, err = parseProofPlan(PlanOutput{Stdout: "Inst foo [1.0] (2.0 Debian:stable [amd64])\n", TimedOut: true})
	wantRefusal(t, err, PlanRefusePlanUnverified)
	_, err = parseProofPlan(PlanOutput{Stdout: "Inst foo [1.0] (2.0 Debian:stable [amd64])\n", Interrupted: true})
	wantRefusal(t, err, PlanRefusePlanUnverified)
	if (PlanOutput{StderrCut: true}).Succeeded() {
		t.Errorf("[AC-050] a command with a cut stderr counts as succeeded")
	}
	if (PlanOutput{ExitCode: 1}).Succeeded() || (PlanOutput{TimedOut: true}).Succeeded() {
		t.Errorf("[AC-050] a failed command counts as succeeded")
	}
	// Unmet dependencies of both spellings, and the other refusal codes of F and P.
	for _, e := range []string{"E: Unmet dependencies. Try 'apt --fix-broken install'.\n", "Error: Unmet dependencies. Try 'apt --fix-broken install'.\n"} {
		_, err = parseFullPlan(PlanOutput{ExitCode: 100, Stderr: "x\n" + e})
		wantRefusal(t, err, PlanRefuseStateBroken)
		_, err = parseProofPlan(PlanOutput{ExitCode: 100, Stderr: e})
		wantRefusal(t, err, PlanRefuseNeedsOthers)
	}
	_, err = parseFullPlan(PlanOutput{ExitCode: 100, Stderr: "E: something else\n"})
	wantRefusal(t, err, PlanRefusePlanUnverified)
	_, err = parseFullPlan(PlanOutput{Stdout: "1 not fully installed or removed.\n"})
	wantRefusal(t, err, PlanRefuseStateBroken)
}

// Covers AC-076, AC-050
func TestState_PD_AC050_QA_StateReaderLimitsAreExact(t *testing.T) {
	rows := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "p%d\tamd64\t1\tinstall\tinstalled\n", i)
		}
		return b.String()
	}
	if _, err := parseDpkgQuery(PlanOutput{Stdout: rows(MaxInstalledPackages)}, qaNative); err != nil {
		t.Errorf("[AC-050] %d installed packages: %v", MaxInstalledPackages, err)
	}
	_, err := parseDpkgQuery(PlanOutput{Stdout: rows(MaxInstalledPackages + 1)}, qaNative)
	wantRefusal(t, err, PlanRefusePlanUnverified)
	big := strings.Repeat("p0\tamd64\t1\tinstall\tnot-installed\n", MaxDpkgQueryBytes/30+1)
	_, err = parseDpkgQuery(PlanOutput{Stdout: big[:MaxDpkgQueryBytes+1]}, qaNative)
	wantRefusal(t, err, PlanRefusePlanUnverified)
	for name, out := range map[string]PlanOutput{
		"a row cut in the middle": {Stdout: "foo\tamd64\t1\tinstall\tinstalled"},
		"six fields":              {Stdout: "foo\tamd64\t1\tinstall\tinstalled\tx\n"},
		"stderr cut":              {Stdout: "", StderrCut: true},
		"exit code":               {Stdout: "", ExitCode: 1},
		"bad version":             {Stdout: "foo\tamd64\t1 2\tinstall\tinstalled\n"},
		"bad name":                {Stdout: "Foo\tamd64\t1\tinstall\tinstalled\n"},
		"bad arch":                {Stdout: "foo\tAMD64\t1\tinstall\tinstalled\n"},
		"unreadable name":         {Stdout: "Foo\tamd64\t1\tinstall\thalf-installed\n"},
		"twice":                   {Stdout: "foo\tamd64\t1\tinstall\tinstalled\nfoo\tamd64\t2\tinstall\tinstalled\n"},
	} {
		if _, err := parseDpkgQuery(out, qaNative); err == nil {
			t.Errorf("[AC-050] %s: no refusal", name)
		}
	}
	// A package that dpkg wants removed but still has installed is unfinished.
	st, err := parseDpkgQuery(PlanOutput{Stdout: "foo\tamd64\t1\tdeinstall\tinstalled\n"}, qaNative)
	if err != nil || len(st.Unfinished()) != 1 || st.Has("foo") {
		t.Errorf("[AC-076] deinstall/installed: %v %v", err, st)
	}
	// Native architecture reading.
	if _, err := parseNativeArch(PlanOutput{Stdout: strings.Repeat("a", 65)}); err == nil {
		t.Errorf("[AC-050] a 65-byte architecture was read")
	}
	if _, err := parseNativeArch(PlanOutput{Stdout: "AMD64\n"}); err == nil {
		t.Errorf("[AC-050] an invalid architecture was read")
	}
	if _, err := parseNativeArch(PlanOutput{Stdout: "amd64\n", ExitCode: 1}); err == nil {
		t.Errorf("[AC-050] the architecture of a failed command was read")
	}
	// A token with several instances installed has no instance.
	st = qaState(t, qaRow("foo", "amd64", "1", "install"), qaRow("foo", "all", "1", "install"), qaRow("foo", "i386", "1", "install"))
	if _, ok := st.ResolveToken("foo"); ok {
		t.Errorf("[AC-050] a token with a native and an all instance resolved")
	}
	if p, ok := st.ResolveToken("foo:i386"); !ok || p.Arch != "i386" {
		t.Errorf("[AC-050] foo:i386 = %+v %v", p, ok)
	}
	st = qaState(t, qaRow("foo", "all", "1", "install"))
	if p, ok := st.ResolveToken("foo"); !ok || p.Arch != "all" {
		t.Errorf("[AC-050] an all-only package did not resolve: %+v %v", p, ok)
	}
	if _, ok := st.ResolveToken("foo:"); ok {
		t.Errorf("[AC-050] foo: resolved")
	}
	if st.ProxmoxVE() {
		t.Errorf("[AC-063] ProxmoxVE without pve-manager")
	}
	if !qaState(t, qaRow("pve-manager", "all", "1", "install")).ProxmoxVE() {
		t.Errorf("[AC-063] no ProxmoxVE with pve-manager")
	}
	if !qaState(t, qaRow("foo", "amd64", "1", "install"), qaRow("foo", "i386", "1", "hold")).Held("foo") {
		t.Errorf("[AC-076] a hold on one instance is not a hold of the name")
	}
	// The state refusal: audit output, audit failure and a cut audit each refuse.
	good := qaState(t, qaRow("foo", "amd64", "1", "install"))
	for name, a := range map[string]PlanOutput{
		"text":   {Stdout: "The following packages are only half configured\n"},
		"exit":   {ExitCode: 1},
		"stderr": {StderrCut: true},
	} {
		if r := stateRefusal(good, a); RefusalCode(r) != PlanRefuseStateBroken {
			t.Errorf("[AC-076] audit %s: %v", name, r)
		}
	}
	if r := stateRefusal(good, PlanOutput{}); r != nil {
		t.Errorf("[AC-076] a clean state refused: %v", r)
	}
	if r := journalRefusal(true, nil); RefusalCode(r) != PlanRefuseStateBroken {
		t.Errorf("[AC-076] non-empty journal: %v", r)
	}
	if r := journalRefusal(false, fmt.Errorf("x")); RefusalCode(r) != PlanRefuseStateBroken {
		t.Errorf("[AC-076] unreadable journal: %v", r)
	}
	if r := journalRefusal(false, nil); r != nil {
		t.Errorf("[AC-076] empty journal refused: %v", r)
	}
}

// Covers C22
func TestExtendedStates_PD_C22_QA_LimitsAndMarksAreExact(t *testing.T) {
	entries := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "Package: p%d\nArchitecture: amd64\nAuto-Installed: 1\n\n", i)
		}
		return b.String()
	}
	if _, err := parseExtendedStates(entries(MaxExtendedStatesEntries), qaNative); err != nil {
		t.Errorf("[C22] %d entries: %v", MaxExtendedStatesEntries, err)
	}
	if _, err := parseExtendedStates(entries(MaxExtendedStatesEntries+1), qaNative); err == nil {
		t.Errorf("[C22] %d entries were accepted", MaxExtendedStatesEntries+1)
	}
	pad := func(total int) string {
		e := "Package: aa\nArchitecture: amd64\nAuto-Installed: 1\nDescription: "
		return e + strings.Repeat("d", total-len(e)-1) + "\n"
	}
	if _, err := parseExtendedStates(pad(MaxExtendedStatesBytes), qaNative); err != nil {
		t.Errorf("[C22] a file of exactly %d bytes: %v", MaxExtendedStatesBytes, err)
	}
	if _, err := parseExtendedStates(pad(MaxExtendedStatesBytes+1), qaNative); err == nil {
		t.Errorf("[C22] a file of %d bytes was accepted", MaxExtendedStatesBytes+1)
	}
	for name, text := range map[string]string{
		"flag 2":           "Package: a1\nArchitecture: amd64\nAuto-Installed: 2\n\n",
		"no flag":          "Package: a1\nArchitecture: amd64\n\n",
		"no arch":          "Package: a1\nAuto-Installed: 1\n\n",
		"repeated arch":    "Package: a1\nArchitecture: amd64\nArchitecture: i386\nAuto-Installed: 1\n\n",
		"repeated flag":    "Package: a1\nArchitecture: amd64\nAuto-Installed: 1\nAuto-Installed: 0\n\n",
		"repeated package": "Package: a1\nPackage: a2\nArchitecture: amd64\nAuto-Installed: 1\n\n",
		"no colon":         "Package a1\n\n",
		"space in key":     "Pack age: a1\n\n",
		"bad name":         "Package: A1\nArchitecture: amd64\nAuto-Installed: 1\n\n",
		"the same twice":   "Package: a1\nArchitecture: amd64\nAuto-Installed: 1\n\nPackage: a1\nArchitecture: amd64\nAuto-Installed: 0\n\n",
	} {
		if _, err := parseExtendedStates(text, qaNative); err == nil {
			t.Errorf("[C22] %s: no refusal", name)
		}
	}
	// Marks: only an automatic package that became manual is put back.
	before, _ := parseExtendedStates("Package: auto-a\nArchitecture: amd64\nAuto-Installed: 1\n\nPackage: man-b\nArchitecture: amd64\nAuto-Installed: 0\n\n", qaNative)
	after, _ := parseExtendedStates("Package: auto-a\nArchitecture: amd64\nAuto-Installed: 0\n\nPackage: man-b\nArchitecture: amd64\nAuto-Installed: 0\n\n", qaNative)
	st := qaState(t, qaRow("auto-a", "amd64", "1", "install"), qaRow("man-b", "amd64", "1", "install"))
	plan, changes := qaPlan(t, st, qaInst("auto-a", "1", "2", "amd64")+qaInst("man-b", "1", "2", "amd64")+"2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	tg, err := selectedTarget(targetInput{State: st, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, []string{"auto-a", "man-b"})
	if err != nil {
		t.Fatal(err)
	}
	if got := marksToRestore(before, after, tg); len(got) != 1 || got[0] != "auto-a" {
		t.Errorf("[C22] marks to restore = %v, want [auto-a]", got)
	}
	if got := marksToRestore(after, after, tg); len(got) != 0 {
		t.Errorf("[C22] a package that was manual before is put back as automatic: %v", got)
	}
	if got := marksToRestore(before, before, tg); len(got) != 0 {
		t.Errorf("[C22] a mark that was not lost is restored: %v", got)
	}
	if d := markDifferences(before, after, st.Installed()); len(d) != 1 || d[0] != "auto-a" {
		t.Errorf("[C22] differences = %v", d)
	}
}

// Covers AC-033, AC-034
func TestIndex_PD_AC033_QA_SizeLimitsAndLabelsAreExact(t *testing.T) {
	// os-release: 16 KiB.
	osr := func(total int) string {
		s := "ID=debian\nVERSION_CODENAME=bookworm\n# "
		return s + strings.Repeat("c", total-len(s)-1) + "\n"
	}
	if _, err := parseOSRelease(osr(MaxOSReleaseBytes)); err != nil {
		t.Errorf("[AC-033] os-release of exactly %d bytes: %v", MaxOSReleaseBytes, err)
	}
	if _, err := parseOSRelease(osr(MaxOSReleaseBytes + 1)); err == nil {
		t.Errorf("[AC-033] os-release over the limit was read")
	}
	if _, err := parseOSRelease("ID=" + strings.Repeat("a", 64) + "\n"); err != nil {
		t.Errorf("[AC-033] 64-character ID: %v", err)
	}
	if _, err := parseOSRelease("ID=" + strings.Repeat("a", 65) + "\n"); err == nil {
		t.Errorf("[AC-033] 65-character ID was read")
	}
	if o, err := parseOSRelease("ID=\"debian\"\nVERSION_CODENAME='bookworm'\n"); err != nil || o.ID != "debian" || o.Codename != "bookworm" {
		t.Errorf("[AC-033] quoted values: %+v %v", o, err)
	}
	if _, err := parseOSRelease("ID=\"debian\nVERSION_CODENAME=x\n"); err == nil {
		t.Errorf("[AC-033] an unbalanced quote was read")
	}
	if _, err := parseOSRelease("ID=Debian\n"); err == nil {
		t.Errorf("[AC-033] an upper-case ID was read")
	}

	// apt-get indextargets: bytes, stanzas, line length.
	stanza := func(i int) string {
		return fmt.Sprintf("Filename: /var/lib/apt/lists/f%d_Packages\nOrigin: x\n\n", i)
	}
	var many strings.Builder
	for i := 0; i < MaxIndexTargets; i++ {
		many.WriteString(stanza(i))
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: many.String()}); err != nil {
		t.Errorf("[AC-033] %d stanzas: %v", MaxIndexTargets, err)
	}
	many.WriteString(stanza(MaxIndexTargets))
	if _, err := parseIndexTargets(PlanOutput{Stdout: many.String()}); err == nil {
		t.Errorf("[AC-033] %d stanzas were read", MaxIndexTargets+1)
	}
	it := func(total int) string {
		var b strings.Builder
		b.WriteString("Filename: /var/lib/apt/lists/a_Packages\n")
		n := 0
		for b.Len() < total-4000 {
			fmt.Fprintf(&b, "X%d: %s\n", n, strings.Repeat("v", 3900))
			n++
		}
		rest := total - b.Len() - 1
		fmt.Fprintf(&b, "Y: %s\n", strings.Repeat("v", rest-3))
		return b.String()
	}
	if s := it(MaxIndexTargetsBytes); len(s) != MaxIndexTargetsBytes {
		t.Fatalf("index targets text is %d bytes", len(s))
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: it(MaxIndexTargetsBytes)}); err != nil {
		t.Errorf("[AC-033] indextargets of exactly %d bytes: %v", MaxIndexTargetsBytes, err)
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: it(MaxIndexTargetsBytes + 1)}); err == nil {
		t.Errorf("[AC-033] indextargets over the limit were read")
	}
	longLine := func(n int) string {
		return "Filename: /var/lib/apt/lists/a_Packages\nSite: " + strings.Repeat("s", n-6) + "\n"
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: longLine(maxIndexLine)}); err != nil {
		t.Errorf("[AC-033] a line of %d bytes: %v", maxIndexLine, err)
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: longLine(maxIndexLine + 1)}); err == nil {
		t.Errorf("[AC-033] a line of %d bytes was read", maxIndexLine+1)
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: "Filename: /var/lib/apt/lists/a_Packages\n", ExitCode: 100}); err == nil {
		t.Errorf("[AC-033] indextargets of a failed command were read")
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: "Origin: x\n\n"}); err == nil {
		t.Errorf("[AC-033] a stanza without a file name was read")
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: "Filename: /a\nFilename: /b\n"}); err == nil {
		t.Errorf("[AC-033] a repeated key was read")
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: "Filename: /a\nnot a field\n"}); err == nil {
		t.Errorf("[AC-033] a line without a field was read")
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: "Filename: /a\nOdd Key: x\n"}); err == nil {
		t.Errorf("[AC-033] a key with a space was read")
	}

	// list files: a name of 255 characters, no dot at the start, no slash.
	long := func(n int) string { return "/var/lib/apt/lists/" + strings.Repeat("a", n) }
	if !validListFile(long(255)) || validListFile(long(256)) {
		t.Errorf("[AC-033] list file name length edge")
	}
	for _, bad := range []string{"/var/lib/apt/lists/", "/var/lib/apt/lists/a/b", "/var/lib/apt/lists/.hidden", "/var/lib/apt/lists/lock", "/var/lib/apt/lists/partial",
		"/var/lib/apt/lists/auxfiles", "/var/lib/apt/lists/a b", "/var/lib/apt/lists/a\n", "/etc/passwd", "/var/lib/apt/listsx/a", "var/lib/apt/lists/a", "/var/lib/apt/lists/../a"} {
		if validListFile(bad) {
			t.Errorf("[AC-033] %q is a valid list file", bad)
		}
	}
	if !validListFile("/var/lib/apt/lists/deb.debian.org_debian-security_dists_bookworm-security_main_binary-amd64_Packages.lz4") {
		t.Errorf("[AC-033] a genuine list name is refused")
	}

	// Keyrings of the closed list.
	row, _ := archiveRowFor(osRelease{ID: "debian", Codename: "bookworm"})
	for v, want := range map[string]bool{
		"/usr/share/keyrings/debian-archive-keyring.gpg": true, "/usr/share/keyrings/debian-archive-keyring.pgp": true,
		"/usr/share/keyrings/debian-archive-keyring.asc": true, "/usr/share/keyrings/debian-archive-bookworm-security-automatic.gpg": true,
		"/usr/share/keyrings/debian-archive-keyring": false, "/usr/share/keyrings/debian-archive-.gpg": false,
		"/usr/share/keyrings/debian-keyring.gpg": false, "/usr/share/keyrings/debian-archive-keyring.gpg.bak": false,
		"/usr/share/keyrings/debian-archive-a/b.gpg": false, "/usr/share/keyrings/debian-archive-a b.gpg": false,
		"/etc/apt/trusted.gpg.d/debian-archive-keyring.gpg": false, "": false,
	} {
		if row.keyringOK(v) != want {
			t.Errorf("[AC-033] debian keyring %q = %v, want %v", v, !want, want)
		}
	}
	urow, _ := archiveRowFor(osRelease{ID: "ubuntu", Codename: "jammy"})
	for v, want := range map[string]bool{
		"/usr/share/keyrings/ubuntu-archive-keyring.gpg": true, "/usr/share/keyrings/ubuntu-archive-keyring.gpg.bak": false,
		"/usr/share/keyrings/ubuntu-archive-keyring.pgp": false, "/usr/share/keyrings/debian-archive-keyring.gpg": false,
	} {
		if urow.keyringOK(v) != want {
			t.Errorf("[AC-033] ubuntu keyring %q = %v, want %v", v, !want, want)
		}
	}
	// The Ubuntu row matches by suite, whatever the codename field says; the Debian row by codename.
	ut := indexTarget{Origin: "Ubuntu", Label: "Ubuntu", Suite: "jammy-security", Codename: "jammy", CreatedBy: "Packages"}
	if !urow.matches(ut) {
		t.Errorf("[AC-033] ubuntu security stanza does not match")
	}
	ut.Suite = "jammy-updates"
	if urow.matches(ut) {
		t.Errorf("[AC-033] ubuntu updates stanza matches the security row")
	}

	// Source labels.
	host := func(n int) string { return strings.Repeat("h", n) }
	for site, want := range map[string]string{
		"https://deb.example.org/":                 "deb.example.org",
		"http://user:secret@deb.example.org:8080/": "deb.example.org:8080",
		"deb.example.org:123456":                   "another source",
		"deb.example.org:80a":                      "another source",
		"deb.example.org:":                         "another source",
		host(128):                                  host(128),
		host(129):                                  "another source",
		"mirror+file:/etc/apt/mirrors/debian.list": "mirror list /etc/apt/mirrors/debian.list",
		"mirror+file:":                             "another source",
		"mirror+file:/" + host(115):                "mirror list /" + host(115),
		"mirror+file:/" + host(116):                "another source",
		"mirror+file:/a\tb":                        "another source",
		"ftp://x/":                                 "another source",
		"":                                         "another source",
		"bad host/":                                "another source",
	} {
		if got := sourceLabel(site); got != want {
			t.Errorf("[AC-034] sourceLabel(%q) = %q, want %q", site, got, want)
		}
	}
	var ts []indexTarget
	for _, h := range []string{"a.example", "b.example", "c.example", "d.example", "e.example", "e.example", "a.example"} {
		ts = append(ts, indexTarget{Site: "https://" + h + "/"})
	}
	if got := formatSources(ts); got != "a.example, b.example, c.example, d.example, e.example" {
		t.Errorf("[AC-034] formatSources = %q", got)
	}
	ts = append(ts, indexTarget{Site: "f.example"}, indexTarget{Site: "g.example"})
	if got := formatSources(ts); got != "a.example, b.example, c.example, d.example, e.example and 2 more" {
		t.Errorf("[AC-034] formatSources = %q", got)
	}

	// The key sentence.
	sel := indexSelection{CountedWithoutKey: true}
	if got := sel.KeySentence("2.6.2", testCompare); got != KeyTextNotKnown {
		t.Errorf("[AC-033] sentence on apt 2.6.2 = %q", got)
	}
	if got := sel.KeySentence("3.0", testCompare); got != KeyTextNotNamed {
		t.Errorf("[AC-033] sentence on apt 3.0 = %q", got)
	}
	if got := sel.KeySentence("", testCompare); got != KeyTextNotNamed {
		t.Errorf("[AC-033] sentence with an unknown apt version = %q", got)
	}
	sel.AnyKeyReported = true
	if got := sel.KeySentence("2.6.2", testCompare); got != KeyTextNotNamed {
		t.Errorf("[AC-033] sentence when some stanza names a key = %q", got)
	}
	if got := (indexSelection{}).KeySentence("2.6.2", testCompare); got != "" {
		t.Errorf("[AC-033] a sentence although every counted index names a key: %q", got)
	}

	// Archive rows: the match needs every field the row names.
	drow, _ := archiveRowFor(osRelease{ID: "debian", Codename: "bookworm"})
	dt := indexTarget{Origin: "Debian", Label: "Debian-Security", Codename: "bookworm-security", CreatedBy: "Packages"}
	for name, f := range map[string]func(*indexTarget){
		"created by": func(x *indexTarget) { x.CreatedBy = "Contents" },
		"origin":     func(x *indexTarget) { x.Origin = "Other" },
		"label":      func(x *indexTarget) { x.Label = "Other" },
	} {
		x := dt
		f(&x)
		if drow.matches(x) {
			t.Errorf("[AC-033] a stanza with another %s matches", name)
		}
	}
}

// Covers AC-033
func TestIndexReader_PD_AC033_QA_ReaderLimitsAreExact(t *testing.T) {
	stanza := "Package: foo\nVersion: 2\nArchitecture: amd64\n\n"
	r := newIndexReader(map[string]bool{"foo": true}, newIndexOffers(), newListBudget(int64(len(stanza))))
	if _, err := r.Write([]byte(stanza)); err != nil {
		t.Errorf("[AC-033] a list of exactly the limit: %v", err)
	}
	r = newIndexReader(map[string]bool{"foo": true}, newIndexOffers(), newListBudget(int64(len(stanza)-1)))
	if _, err := r.Write([]byte(stanza)); err == nil {
		t.Errorf("[AC-033] a list over the limit was read")
	}
	// Lines: 4096 bytes pass, 4097 are a fault in a field we read.
	pkg := func(n int) string {
		return "Package: foo" + strings.Repeat("o", n-12) + "\nVersion: 2\nArchitecture: amd64\n\n"
	}
	r = newIndexReader(map[string]bool{"zz": true}, newIndexOffers(), newListBudget(MaxIndexBytes))
	r.Write([]byte(pkg(maxIndexLine)))
	if err := r.finish(PlanOutput{}); err != nil {
		t.Errorf("[AC-033] a Package line of exactly %d bytes: %v", maxIndexLine, err)
	}
	r = newIndexReader(map[string]bool{"zz": true}, newIndexOffers(), newListBudget(MaxIndexBytes))
	_, werr := r.Write([]byte(pkg(maxIndexLine + 1)))
	if werr == nil && r.finish(PlanOutput{}) == nil {
		t.Errorf("[AC-033] a Package line of %d bytes was read", maxIndexLine+1)
	}
	// A long line of a field we do not read is fine; so is a continuation line.
	r = newIndexReader(map[string]bool{"foo": true}, newIndexOffers(), newListBudget(MaxIndexBytes))
	r.Write([]byte("Package: foo\nDescription: " + strings.Repeat("d", 6000) + "\n more text\n\tmore\nVersion: 2\nArchitecture: amd64\n\n"))
	if err := r.finish(PlanOutput{}); err != nil {
		t.Errorf("[AC-033] a long description: %v", err)
	}
	// A last stanza without a line end and a closing blank line is a list that was
	// cut: it is refused, and its offers never become complete (S8-04, C31). This
	// replaces the assertion "still counts" of the QA test, which pinned the
	// behaviour that S8-04 removed.
	offers := newIndexOffers()
	r = newIndexReader(map[string]bool{"foo": true}, offers, newListBudget(MaxIndexBytes))
	r.Write([]byte("Package: foo\nVersion: 2\nArchitecture: amd64"))
	if err := r.finish(PlanOutput{}); err == nil || offers.complete() {
		t.Errorf("[AC-033][C31] last stanza without line end: err %v, complete %v", err, offers.complete())
	}
	// Only wanted names are kept, a wanted name needs the grammar.
	offers = newIndexReader(map[string]bool{"foo": true}, newIndexOffers(), newListBudget(MaxIndexBytes)).offers
	r = newIndexReader(map[string]bool{"foo": true}, offers, newListBudget(MaxIndexBytes))
	r.Write([]byte("Package: other\nVersion: 2\nArchitecture: amd64\n\nPackage: foo\nVersion: 2\nArchitecture: amd64\n\n"))
	if err := r.finish(PlanOutput{}); err != nil || len(offers.byName) != 1 {
		t.Errorf("[AC-033] kept %v, %v", offers.byName, err)
	}
	r = newIndexReader(map[string]bool{"foo": true}, newIndexOffers(), newListBudget(MaxIndexBytes))
	r.Write([]byte("Package: foo\nVersion: 2 3\nArchitecture: amd64\n\n"))
	if err := r.finish(PlanOutput{}); err == nil {
		t.Errorf("[AC-033] an installed package with a bad version in the list was read")
	}
	// After a fault every later write fails.
	r = newIndexReader(map[string]bool{"foo": true}, newIndexOffers(), newListBudget(MaxIndexBytes))
	r.Write([]byte("garbage\n"))
	if _, err := r.Write([]byte("Package: foo\n")); err == nil {
		t.Errorf("[AC-033] a write after a fault succeeded")
	}
	// Higher offers: same or all architecture, or an all instance against any build.
	o := newIndexOffers()
	_ = o.add("pp", "all", "3")
	_ = o.add("qq", "i386", "3")
	if !o.OffersHigher("pp", "amd64", "2", testCompare) || o.OffersHigher("pp", "amd64", "3", testCompare) {
		t.Errorf("[AC-034] an all build against an amd64 instance")
	}
	if o.OffersHigher("qq", "amd64", "2", testCompare) || !o.OffersHigher("qq", "all", "2", testCompare) {
		t.Errorf("[AC-034] an i386 build offered for an amd64 instance counts")
	}
	// computeLeftOut: one package counts once, reasons, and the proof sentence.
	st := qaState(t, qaRow("pp", "amd64", "2", "install"), qaRow("pp", "i386", "2", "install"), qaRow("qq", "amd64", "2", "install"), qaRow("rr", "amd64", "2", "install"))
	counted, dropped := newIndexOffers(), newIndexOffers()
	_ = counted.add("pp", "all", "3")
	_ = counted.add("rr", "amd64", "3")
	_ = dropped.add("qq", "amd64", "3")
	sum := computeLeftOut(st, counted, dropped, true, map[string]bool{"rr:amd64": true}, map[string]LeftOut{"pp": {Name: "pp", Reason: LeftOutHeld}}, testCompare)
	if len(sum.Items) != 2 || sum.Items[0].Name != "pp" || sum.Items[0].Reason != LeftOutHeld || sum.Items[1].Name != "qq" || sum.Items[1].Reason != LeftOutUncounted {
		t.Errorf("[AC-034] left out = %+v", sum.Items)
	}
	if !sum.ListsDropped || sum.NoneAvailableProven() {
		t.Errorf("[AC-034] a result with left-out packages claims none")
	}
	if (LeftOutSummary{ListsDropped: true}).NoneAvailableProven() || !(LeftOutSummary{}).NoneAvailableProven() {
		t.Errorf("[AC-034] the proof of none depends on the dropped lists")
	}
	sum = computeLeftOut(st, counted, dropped, false, map[string]bool{"rr:amd64": true, "pp:amd64": true, "pp:i386": true, "qq:amd64": true}, nil, testCompare)
	if sum.Count() != 0 {
		t.Errorf("[AC-034] packages in T were counted as left out: %+v", sum.Items)
	}
}
