package maintenance

import (
	"sort"
	"strings"
)

// Coupled families (PATCH-DASH-001 AD-013, SEC-003, SEC-015).
//
// A family is a set of packages that vendors release and test together. Not
// every link between them is a declared dependency, so apt alone does not stop a
// partial upgrade. Security only and Patch selected therefore move a family as
// a whole or not at all. The table is closed and ordered; the first match wins.
// It never feeds a hold: collectors.ClassifyPackage stays as it is (SEC-004).

// Class names of collectors.ClassifyPackage. maintenance cannot import
// collectors (a cycle), so the classifier is injected and these two strings are
// pinned to the collectors constants by a test in that package.
const (
	PackageClassKernel = "kernel"
	PackageClassGPU    = "gpu_driver"
)

// Family is one row of the table.
type Family struct {
	ID     string
	Label  string
	Kernel bool
	// Stem is set for the DKMS family only: one family per module.
	Stem string
}

// Key identifies a family, the DKMS ones by their stem.
func (f Family) Key() string {
	if f.Stem != "" {
		return f.ID + ":" + f.Stem
	}
	return f.ID
}

var (
	famProxmoxVE     = Family{ID: "proxmox_ve", Label: "Proxmox VE"}
	famProxmoxKernel = Family{ID: "proxmox_kernel", Label: "Proxmox kernel", Kernel: true}
	famRPiKernel     = Family{ID: "rpi_kernel", Label: "Raspberry Pi kernel and firmware", Kernel: true}
	famBootLoader    = Family{ID: "boot_loader", Label: "Boot loader"}
	famSystemd       = Family{ID: "systemd", Label: "systemd"}
	famZFS           = Family{ID: "zfs", Label: "ZFS"}
	famCeph          = Family{ID: "ceph", Label: "Ceph"}
	famGPU           = Family{ID: "gpu", Label: "GPU driver"}
)

type familyRow struct {
	family   Family
	prefixes []string
	exact    []string
	// Only on a Proxmox VE host (row 7).
	pveOnlyPrefixes []string
	pveOnlyExact    []string
	// Row 9 matches by a function.
	match func(name string) bool
}

func (r familyRow) matches(name string, proxmoxVE bool) bool {
	if r.match != nil && r.match(name) {
		return true
	}
	if hasAnyPrefix(name, r.prefixes) || inList(name, r.exact) {
		return true
	}
	return proxmoxVE && (hasAnyPrefix(name, r.pveOnlyPrefixes) || inList(name, r.pveOnlyExact))
}

func hasAnyPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func inList(name string, list []string) bool {
	for _, s := range list {
		if name == s {
			return true
		}
	}
	return false
}

func isGPUFamilyName(name string) bool {
	if hasAnyPrefix(name, []string{"libnvidia-container", "nvidia-container-"}) || name == "nvidia-docker2" {
		return false
	}
	return strings.Contains(name, "nvidia")
}

// familyTable is ADD AD-013 in order. Rows 1 to 9; row 10 (DKMS) needs the
// modules of the host and is applied by familySet.
var familyTable = []familyRow{
	{family: famProxmoxVE, exact: []string{"proxmox-kernel-helper", "librados2-perl"}},
	{family: famProxmoxKernel,
		prefixes: []string{"proxmox-kernel-", "proxmox-headers-", "pve-kernel-", "pve-headers-"},
		exact:    []string{"proxmox-default-kernel", "proxmox-default-headers", "pve-headers"}},
	{family: famRPiKernel,
		prefixes: []string{"raspberrypi-kernel", "libraspberrypi"},
		exact:    []string{"raspberrypi-bootloader", "raspi-firmware", "rpi-eeprom"}},
	{family: famBootLoader, prefixes: []string{"grub", "shim-"}, exact: []string{"proxmox-grub"}},
	{family: famSystemd,
		prefixes: []string{"systemd", "libsystemd", "libudev"},
		exact:    []string{"udev", "libpam-systemd", "libnss-systemd", "libnss-resolve", "libnss-myhostname", "libnss-mymachines"}},
	{family: famZFS,
		prefixes: []string{"zfs", "libzfs", "libzpool", "libnvpair", "libuutil", "spl-"},
		exact:    []string{"spl", "python3-pyzfs", "libpam-zfs"}},
	{family: famProxmoxVE,
		prefixes: []string{"pve-", "libpve-", "proxmox-", "libproxmox-", "corosync", "libcorosync", "libknet", "libnozzle", "libqb"},
		exact: []string{"qemu-server", "lxc-pve", "lxcfs", "novnc-pve", "spiceterm", "vncterm",
			"libcfg7", "libcmap4", "libcpg4", "libquorum5", "libvotequorum8"},
		pveOnlyPrefixes: []string{"frr", "swtpm", "liblvm2cmd", "libdevmapper", "sg3-utils", "libsgutils2", "librrd"},
		pveOnlyExact: []string{"ifupdown2", "libtpms0", "ksm-control-daemon", "lvm2", "dmsetup", "dmeventd",
			"apparmor", "libapparmor1", "rrdcached", "libcrypt-openssl-rsa-perl"}},
	{family: famCeph,
		prefixes: []string{"ceph", "librados", "librbd", "librgw", "libcephfs", "python3-ceph", "radosgw", "rbd-"},
		exact:    []string{"python3-rados", "python3-rbd", "python3-rgw", "libsqlite3-mod-ceph"}},
	{family: famGPU,
		prefixes: []string{"amdgpu", "rocm", "libcuda", "libnvcuvid"},
		exact:    []string{"rock-dkms"},
		match:    isGPUFamilyName},
}

// FamilyOf returns the family of a package name by rows 1 to 9. proxmoxVE is true
// when pve-manager is installed: the server passes it from the host's platform,
// root sees it in the state query. DKMS modules (row 10) depend on the modules
// of the host and are found by familySet.
func FamilyOf(name string, proxmoxVE bool) (Family, bool) {
	for _, row := range familyTable {
		if row.matches(name, proxmoxVE) {
			return row.family, true
		}
	}
	return Family{}, false
}

// familySet is the family lookup for one host and one plan: rows 1 to 9 plus one
// DKMS family for each module S that is installed or in F as S-dkms.
type familySet struct {
	proxmoxVE bool
	stems     []string
}

// newFamilySet collects the DKMS stems from the installed packages and from the
// changes of F.
func newFamilySet(state *dpkgState, changes []PlanChange) *familySet {
	fs := &familySet{proxmoxVE: state.ProxmoxVE()}
	seen := map[string]bool{}
	add := func(name string) {
		stem, ok := strings.CutSuffix(name, "-dkms")
		if ok && len(stem) >= 3 && !seen[stem] {
			seen[stem] = true
			fs.stems = append(fs.stems, stem)
		}
	}
	for _, p := range state.Installed() {
		add(p.Name)
	}
	for _, c := range changes {
		add(c.Name)
	}
	// The longest stem wins, so overlapping modules never share a package.
	sort.Slice(fs.stems, func(i, j int) bool {
		if len(fs.stems[i]) != len(fs.stems[j]) {
			return len(fs.stems[i]) > len(fs.stems[j])
		}
		return fs.stems[i] < fs.stems[j]
	})
	return fs
}

// ProxmoxVE reports whether the Proxmox-only names apply.
func (fs *familySet) ProxmoxVE() bool { return fs.proxmoxVE }

// Of returns the family of a package: rows 1 to 9, then the DKMS row.
func (fs *familySet) Of(name string) (Family, bool) {
	if f, ok := FamilyOf(name, fs.proxmoxVE); ok {
		return f, true
	}
	for _, stem := range fs.stems {
		if name == stem+"-dkms" || name == stem || strings.HasPrefix(name, stem+"-") || strings.HasPrefix(name, "lib"+stem) {
			return Family{ID: "dkms", Label: "DKMS module " + stem, Stem: stem}, true
		}
	}
	return Family{}, false
}

// pinVerdict is the second answer of "proof that a member is current": does a pin
// hide a newer version from apt? (AD-013, S8-03)
type pinVerdict int

const (
	// pinUnknown means nothing decided. It only ever refuses.
	pinUnknown pinVerdict = iota
	// pinNone means no pin hides a newer version of the member.
	pinNone
	// pinPinned means a pin keeps the member back.
	pinPinned
)

// pinOracle gives the second answer for one installed member that F does not
// change and whose first answer was "nothing newer". A nil oracle is "not known".
type pinOracle interface {
	member(p installedPackage) pinVerdict
}

// familyEval is what completeness is measured against.
type familyEval struct {
	State *dpkgState
	// Plan is F; its summary and kept-back block prove which unmoved members are
	// current.
	Plan *simPlan
	// Changes are the resolved lines of F.
	Changes []PlanChange
	// InT holds the instances ("name:arch") of the upgrades the action would
	// install, before any family is taken out.
	InT map[string]bool
	// Class is collectors.ClassifyPackage.
	Class func(name string) string
	Set   *familySet
	// Pins answers the second question about pins. Absent evidence is a refusal.
	Pins pinOracle
}

// familyReport says whether a family may move, and if not, which packages stand
// in the way. The lists are tokens or names, sorted.
type familyReport struct {
	Family   Family
	Held     []string
	KeptBack []string
	Pinned   []string
	Unproven []string
	Missing  []string
}

// Complete is true when nothing stands in the way.
func (r familyReport) Complete() bool {
	return len(r.Held)+len(r.KeptBack)+len(r.Pinned)+len(r.Unproven)+len(r.Missing) == 0
}

// Groups lists the reasons in the order a message names them: held members
// first, then kept-back ones, then pinned ones, then those that could not be
// checked, then the changes the action does not make.
func (r familyReport) Groups() []RefusalGroup {
	var out []RefusalGroup
	for _, g := range []RefusalGroup{
		{GroupHeld, r.Held}, {GroupKeptBack, r.KeptBack}, {GroupPinned, r.Pinned},
		{GroupUnproven, r.Unproven}, {GroupMissing, r.Missing},
	} {
		if len(g.Names) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// evaluateFamily applies the two completeness rules of AD-013:
//
//  1. every change of F that belongs to the family, an upgrade or a new package,
//     is in T. A package of class kernel or GPU, and a new package, is never in
//     T, so a family that needs one is never complete;
//  2. every installed member that F does not change is proven current. A held
//     member is named whatever the proof says, a kept-back one is named, and one
//     that apt's text does not prove current counts as not provable. Apt's text
//     is only the first answer: a pin can hide a newer version, so a member that
//     the text calls current needs the second answer of the pin oracle too.
//
// The ZFS family adds one rule: it is also incomplete when F changes a package of
// class kernel or of a kernel family, or when an installed one is held, kept back
// or not proven current, because the module may sit inside the kernel package.
func evaluateFamily(in familyEval, fam Family) familyReport {
	rep := familyReport{Family: fam}
	// An instance is moving when F changes exactly that instance. A change to or
	// from "all" replaces the installed instance, so it is keyed by the old one.
	moving := map[string]bool{}
	for _, c := range in.Changes {
		if c.Kind != ChangeRemove {
			moving[c.Name+":"+c.Arch] = true
		}
	}
	inFamily := func(name string) bool {
		f, ok := in.Set.Of(name)
		return ok && f.Key() == fam.Key()
	}
	kernelish := func(name string) bool {
		if in.Class(name) == PackageClassKernel {
			return true
		}
		f, ok := in.Set.Of(name)
		return ok && f.Kernel
	}
	member := func(name string) bool {
		return inFamily(name) || (fam.ID == "zfs" && kernelish(name))
	}
	for _, c := range in.Changes {
		if c.Kind == ChangeRemove || !member(c.Name) {
			continue
		}
		if c.Kind != ChangeUpgrade || in.Class(c.Name) != "" || !in.InT[c.Name+":"+c.Arch] {
			rep.Missing = append(rep.Missing, c.Token)
		}
	}
	for _, p := range in.State.Installed() {
		if !member(p.Name) || moving[p.Name+":"+p.Arch] {
			continue
		}
		if p.Held {
			rep.Held = append(rep.Held, p.Name)
			continue
		}
		switch in.Plan.proof(in.State, p.Name, p.Arch) {
		case proofKeptBack:
			rep.KeptBack = append(rep.KeptBack, p.Name)
		case proofUnknown:
			rep.Unproven = append(rep.Unproven, p.Name)
		default:
			verdict := pinUnknown
			if in.Pins != nil {
				verdict = in.Pins.member(p)
			}
			switch verdict {
			case pinPinned:
				rep.Pinned = append(rep.Pinned, p.Name)
			case pinUnknown:
				rep.Unproven = append(rep.Unproven, p.Name)
			}
		}
	}
	rep.Held, rep.KeptBack, rep.Pinned = sortedUnique(rep.Held), sortedUnique(rep.KeptBack), sortedUnique(rep.Pinned)
	rep.Unproven, rep.Missing = sortedUnique(rep.Unproven), sortedUnique(rep.Missing)
	return rep
}
