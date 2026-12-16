package maintenance

import (
	"fmt"
	"strings"
	"testing"
)

func TestFamilies_PD_AC063_Table(t *testing.T) {
	cases := []struct {
		name   string
		pve    bool
		id     string
		kernel bool
	}{
		{"proxmox-kernel-6.8.12-4-pve", false, "proxmox_kernel", true},
		{"proxmox-headers-6.8", false, "proxmox_kernel", true},
		{"pve-kernel-5.15.0-1-pve", false, "proxmox_kernel", true},
		{"proxmox-default-kernel", false, "proxmox_kernel", true},
		{"raspberrypi-kernel", false, "rpi_kernel", true},
		{"libraspberrypi0", false, "rpi_kernel", true},
		{"raspi-firmware", false, "rpi_kernel", true},
		{"rpi-eeprom", false, "rpi_kernel", true},
		{"grub-efi-amd64", false, "boot_loader", false},
		{"shim-signed", false, "boot_loader", false},
		{"systemd", false, "systemd", false},
		{"libsystemd0", false, "systemd", false},
		{"udev", false, "systemd", false},
		{"libudev1", false, "systemd", false},
		{"zfsutils-linux", false, "zfs", false},
		{"libzfs6linux", false, "zfs", false},
		{"zfs-dkms", false, "zfs", false},
		{"pve-manager", false, "proxmox_ve", false},
		{"qemu-server", false, "proxmox_ve", false},
		{"libpve-common-perl", false, "proxmox_ve", false},
		{"corosync", false, "proxmox_ve", false},
		{"lvm2", true, "proxmox_ve", false},
		{"apparmor", true, "proxmox_ve", false},
		{"ceph-common", false, "ceph", false},
		{"librbd1", false, "ceph", false},
		{"amdgpu-dkms", false, "gpu", false},
		{"libcuda1", false, "gpu", false},
		{"nvidia-driver", false, "gpu", false},
	}
	for _, tc := range cases {
		f, ok := FamilyOf(tc.name, tc.pve)
		if !ok {
			t.Errorf("[AC-063] %s (pve=%v) is in no family, want %s", tc.name, tc.pve, tc.id)
			continue
		}
		if f.ID != tc.id || f.Kernel != tc.kernel {
			t.Errorf("[AC-063] %s is in %s (kernel=%v), want %s (kernel=%v)", tc.name, f.ID, f.Kernel, tc.id, tc.kernel)
		}
	}
}

func TestFamilies_PD_AC063_ProxmoxOnlyNamesNeedProxmox(t *testing.T) {
	for _, name := range []string{"lvm2", "apparmor", "libtpms0", "dmsetup", "ifupdown2", "frr", "librrd8"} {
		if f, ok := FamilyOf(name, false); ok {
			t.Errorf("[AC-063] %s belongs to %s on a host without pve-manager; it must belong to none", name, f.ID)
		}
	}
}

func TestFamilies_PD_AC063_OrdinaryNamesAreInNoFamily(t *testing.T) {
	for _, name := range []string{"curl", "libc6", "openssl", "sec-a", "bash", "grubby-not", "systemdtool-x"} {
		f, ok := FamilyOf(name, false)
		if name == "grubby-not" || name == "systemdtool-x" {
			// A prefix rule is a prefix rule: these two do belong. The row says so.
			if !ok {
				t.Errorf("[AC-063] %s starts with a family prefix and must belong to it", name)
			}
			continue
		}
		if ok {
			t.Errorf("[AC-063] %s belongs to %s, want none", name, f.ID)
		}
	}
}

func TestFamilies_PD_AC063_DKMSStemFamilies(t *testing.T) {
	state := stateFrom(t, "amd64", "foo-dkms\tall\t1\tinstall\tinstalled\nfoo-utils\tamd64\t1\tinstall\tinstalled\nlibfoo1\tamd64\t1\tinstall\tinstalled\n"+
		"fo-dkms\tall\t1\tinstall\tinstalled\nfo-tools\tall\t1\tinstall\tinstalled\nbar\tamd64\t1\tinstall\tinstalled\n")
	set := newFamilySet(state, nil)
	for name, wantStem := range map[string]string{"foo-dkms": "foo", "foo-utils": "foo", "libfoo1": "foo"} {
		f, ok := set.Of(name)
		if !ok || f.Stem != wantStem {
			t.Errorf("[AC-063] %s is in %+v (ok=%v), want the DKMS family of %s (longest stem wins)", name, f, ok, wantStem)
		}
	}
	if f, ok := set.Of("bar"); ok {
		t.Errorf("[AC-063] bar is in %+v, want none", f)
	}
	short := newFamilySet(stateFrom(t, "amd64", "ab-dkms\tall\t1\tinstall\tinstalled\nab-x\tall\t1\tinstall\tinstalled\n"), nil)
	if _, ok := short.Of("ab-x"); ok {
		t.Error("[AC-063] a stem shorter than 3 characters must not build a family")
	}
}

// familyFixture builds state, F and the shared input for a family test. rows are
// installed packages, plan the text of F's plan lines and summary.
func familyFixture(t *testing.T, rows, plan string) (*dpkgState, *simPlan, []PlanChange) {
	t.Helper()
	state := stateFrom(t, "amd64", rows)
	p, err := parseFullPlan(PlanOutput{Stdout: consistentPlan(plan)})
	if err != nil {
		t.Fatalf("plan: %v\n%s", err, plan)
	}
	changes, err := p.Resolve(state, testCompare)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	return state, p, changes
}

const summaryClean = "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"

func upLine(name, from, to string) string {
	return fmt.Sprintf("Inst %s [%s] (%s Debian:stable [all])\nConf %s (%s Debian:stable [all])\n", name, from, to, name, to)
}

func TestFamilies_PD_AC075_UnprovenMemberIsIncomplete(t *testing.T) {
	rows := "systemd\tamd64\t1\tinstall\tinstalled\nlibsystemd0\tamd64\t1\tinstall\tinstalled\n"
	// The summary is missing: a host's quiet setting. libsystemd0 is not moving,
	// and nothing proves it current.
	state, plan, changes := familyFixture(t, rows, upLine("systemd", "1", "2"))
	set := newFamilySet(state, changes)
	fam, _ := set.Of("systemd")
	rep := evaluateFamily(familyEval{State: state, Plan: plan, Changes: changes, InT: map[string]bool{"systemd:amd64": true}, Class: testClass, Set: set, Pins: noPinsEvidence{}}, fam)
	if rep.Complete() || !equalStrings(rep.Unproven, []string{"libsystemd0"}) {
		t.Fatalf("[AC-075] report = %+v, want libsystemd0 unproven", rep)
	}
	// With the summary proving every other package current, the family is complete.
	state, plan, changes = familyFixture(t, rows, summaryClean+upLine("systemd", "1", "2"))
	set = newFamilySet(state, changes)
	rep = evaluateFamily(familyEval{State: state, Plan: plan, Changes: changes, InT: map[string]bool{"systemd:amd64": true}, Class: testClass, Set: set, Pins: noPinsEvidence{}}, fam)
	if !rep.Complete() {
		t.Errorf("[AC-075] a proven current member must not block the family: %+v", rep)
	}
}

func TestFamilies_PD_AC075_HeldMemberRefusedAndNamed(t *testing.T) {
	rows := "systemd\tamd64\t1\tinstall\tinstalled\nlibsystemd0\tamd64\t1\thold\tinstalled\nudev\tamd64\t1\tinstall\tinstalled\n"
	// udev is kept back and the held package is not mentioned by apt at all.
	plan := "The following packages have been kept back:\n  udev\n1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n" + upLine("systemd", "1", "2")
	state, p, changes := familyFixture(t, rows, plan)
	_, err := selectedTarget(targetInput{State: state, Plan: p, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, []string{"systemd"})
	r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
	if !equalStrings(r.Names, []string{"libsystemd0", "udev"}) {
		t.Errorf("[AC-075] names %v, want [libsystemd0 udev]", r.Names)
	}
	if len(r.Groups) != 2 || r.Groups[0].Reason != GroupHeld || r.Groups[1].Reason != GroupKeptBack {
		t.Errorf("[AC-075] groups = %+v, want held first, then kept back", r.Groups)
	}
	if r.Family != "systemd" && !strings.Contains(strings.ToLower(r.Family), "systemd") {
		t.Errorf("[AC-075] family %q does not name the family", r.Family)
	}
}

func TestFamilies_PD_AC075_HeldMemberBlocksEvenWhenCurrent(t *testing.T) {
	rows := "systemd\tamd64\t1\tinstall\tinstalled\nlibsystemd0\tamd64\t1\thold\tinstalled\n"
	state, p, changes := familyFixture(t, rows, summaryClean+upLine("systemd", "1", "2"))
	_, err := selectedTarget(targetInput{State: state, Plan: p, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, []string{"systemd"})
	r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
	if !equalStrings(r.Names, []string{"libsystemd0"}) {
		t.Errorf("[AC-075] names %v, want [libsystemd0]", r.Names)
	}
}

func TestFamilies_PD_AC063_PartOfAFamilyNeedsAllChanges(t *testing.T) {
	rows := "systemd\tamd64\t1\tinstall\tinstalled\nlibsystemd0\tamd64\t1\tinstall\tinstalled\n"
	plan := "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + upLine("systemd", "1", "2") + upLine("libsystemd0", "1", "2")
	state, p, changes := familyFixture(t, rows, plan)
	in := targetInput{State: state, Plan: p, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}
	_, err := selectedTarget(in, []string{"systemd"})
	r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
	if !equalStrings(r.Names, []string{"libsystemd0"}) || r.Groups[0].Reason != GroupMissing {
		t.Errorf("[AC-063] refusal = %+v, want libsystemd0 missing", r)
	}
	tg, err := selectedTarget(in, []string{"systemd", "libsystemd0"})
	if err != nil {
		t.Fatalf("[AC-063] the whole family ticked must succeed: %v", err)
	}
	if !equalStrings(tg.Tokens(), []string{"systemd", "libsystemd0"}) {
		t.Errorf("[AC-063] tokens %v", tg.Tokens())
	}
}

func TestFamilies_PD_AC063_NewPackageOfAFamilyBlocksIt(t *testing.T) {
	rows := "systemd\tamd64\t1\tinstall\tinstalled\n"
	plan := summaryClean + upLine("systemd", "1", "2") + "Inst libsystemd-shared (2 Debian:stable [amd64])\nConf libsystemd-shared (2 Debian:stable [amd64])\n"
	state, p, changes := familyFixture(t, rows, plan)
	_, err := selectedTarget(targetInput{State: state, Plan: p, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, []string{"systemd"})
	r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
	if !equalStrings(r.Names, []string{"libsystemd-shared"}) {
		t.Errorf("[AC-063] names %v, want [libsystemd-shared]", r.Names)
	}
}

func TestFamilies_PD_AC063_ZFSWaitsForTheKernel(t *testing.T) {
	rows := "zfsutils-linux\tamd64\t1\tinstall\tinstalled\nproxmox-kernel-6.8\tall\t1\tinstall\tinstalled\n"
	plan := summaryClean + upLine("zfsutils-linux", "1", "2") + upLine("proxmox-kernel-6.8", "1", "2")
	state, p, changes := familyFixture(t, rows, plan)
	_, err := selectedTarget(targetInput{State: state, Plan: p, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, []string{"zfsutils-linux"})
	r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
	if !hasString(r.Names, "proxmox-kernel-6.8") {
		t.Errorf("[AC-063] names %v must include the kernel package", r.Names)
	}
}

func TestFamilies_PD_AC063_KernelFamilyIsNeverSelectable(t *testing.T) {
	rows := "proxmox-kernel-6.8\tall\t1\tinstall\tinstalled\n"
	state, p, changes := familyFixture(t, rows, summaryClean+upLine("proxmox-kernel-6.8", "1", "2"))
	_, err := selectedTarget(targetInput{State: state, Plan: p, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, []string{"proxmox-kernel-6.8"})
	r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
	if r.Groups[0].Reason != GroupKernelFam {
		t.Errorf("[AC-063] groups %+v, want the kernel family reason", r.Groups)
	}
}

func TestFamilies_PD_AC063_SecurityOnlyLeavesFamiliesOutByName(t *testing.T) {
	rows := "systemd\tamd64\t1\tinstall\tinstalled\nlibsystemd0\tamd64\t1\tinstall\tinstalled\nsec-a\tall\t1\tinstall\tinstalled\nproxmox-kernel-6.8\tall\t1\tinstall\tinstalled\nhold-me\tall\t1\thold\tinstalled\n"
	plan := summaryClean + upLine("systemd", "1", "2") + upLine("sec-a", "1", "2") + upLine("proxmox-kernel-6.8", "1", "2") + upLine("libsystemd0", "1", "2")
	state, p, changes := familyFixture(t, rows, plan)
	counted := newIndexOffers()
	for _, n := range []string{"systemd", "sec-a", "proxmox-kernel-6.8"} {
		if err := counted.add(n, "all", "2"); err != nil {
			t.Fatal(err)
		}
	}
	tg, err := securityTarget(securityInput{targetInput: targetInput{State: state, Plan: p, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}},
		Counted: counted, Dropped: newIndexOffers()})
	if err != nil {
		t.Fatalf("[AC-063] %v", err)
	}
	if !equalStrings(tg.Tokens(), []string{"sec-a"}) {
		t.Errorf("[AC-063] T = %v, want only sec-a", tg.Tokens())
	}
	got := map[string]string{}
	for _, it := range tg.LeftOut.Items {
		got[it.Name] = it.Reason
	}
	for _, n := range []string{"systemd", "proxmox-kernel-6.8"} {
		if got[n] == "" {
			t.Errorf("[AC-063] %s is left out without a reason: %+v", n, tg.LeftOut.Items)
		}
	}
}
