package collectors

import (
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// The plan library (internal/maintenance) must not import this package, so its
// family rules take the class function as a parameter and name the classes by
// string. This test pins both to the real classifier (PATCH-DASH-001 condition
// C7, AD-013).

func TestClassify_PD_AC063_ClassNamesMatchTheLibrary(t *testing.T) {
	if ClassKernel != maintenance.PackageClassKernel || ClassGPUDriver != maintenance.PackageClassGPU {
		t.Fatalf("[AC-063][C7] class names differ: collectors %q/%q, maintenance %q/%q",
			ClassKernel, ClassGPUDriver, maintenance.PackageClassKernel, maintenance.PackageClassGPU)
	}
}

func TestClassify_PD_AC063_FamilyNamesKeepTheirClass(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"linux-image-6.12.0-amd64", maintenance.PackageClassKernel},
		{"linux-headers-amd64", maintenance.PackageClassKernel},
		{"zfs-dkms", maintenance.PackageClassKernel},
		{"nvidia-driver", maintenance.PackageClassGPU},
		{"curl", ""},
		{"libc6", ""},
		{"systemd", ""},
		{"zfsutils-linux", ""},
		{"grub-pc", ""},
	}
	for _, tc := range cases {
		if got := ClassifyPackage(tc.name); got != tc.want {
			t.Errorf("[AC-063][C7] ClassifyPackage(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestClassify_PD_AC063_EveryFamilyPackageIsClassifiedOrFamilyMember(t *testing.T) {
	for _, name := range []string{"proxmox-kernel-6.8", "proxmox-headers-6.8", "pve-kernel-5.15", "raspberrypi-kernel", "libraspberrypi0"} {
		f, ok := maintenance.FamilyOf(name, false)
		if !ok || !f.Kernel {
			t.Errorf("[AC-063] %s must be in a kernel family: %+v ok=%v", name, f, ok)
		}
	}
}

// The results were recorded with `dpkg --compare-versions` (dpkg 1.22 on Debian
// trixie) for every pair below, so the test no longer compares the function with
// itself: a wrong order in CompareDebVersion fails here.
func TestCompareDebVersion_PD_AC063_MatchesDpkgOrder(t *testing.T) {
	table := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0}, {"1.0-1", "1.0-2", -1}, {"1:0.9", "2.0", 1},
		{"2.36-9+deb12u15", "2.36-9+rpt2+deb12u14", -1}, {"1.0~rc1", "1.0", -1}, {"1.0~rc1", "1.0~rc2", -1},
		{"1.0~~", "1.0~", -1}, {"1.0", "1.0+b1", -1}, {"1.0-1", "1.0-1+b1", -1}, {"1.0+b1", "1.0+b2", -1},
		{"0:1.0", "1.0", 0}, {"1:1.0", "2:0.1", -1}, {"1.0a", "1.0", 1}, {"1.0", "1.0a", -1},
		{"1.0.1", "1.0.10", -1}, {"1.10", "1.9", 1}, {"1.0-1ubuntu1", "1.0-1", 1}, {"1.0-1~bpo12+1", "1.0-1", -1},
		{"1.0-1", "1.0-1~bpo12+1", 1}, {"2.0", "10.0", -1}, {"1.0-0", "1.0", 0}, {"1.0.0", "1.0", 1},
		{"1.0-1-1", "1.0-1", 1}, {"1:2.36-9+deb12u15", "2:1.0", -1}, {"5.10.0-1", "5.10.0-1+rpt1", -1},
		{"1.0-1.1", "1.0-1", 1}, {"1.0-1.1", "1.0-1.2", -1}, {"9", "10", -1}, {"00", "0", 0}, {"1.00", "1.0", 0},
		{"0.0.0~git20240101", "0.0.0", -1},
	}
	for _, c := range table {
		if got := CompareDebVersion(c.a, c.b); got != c.want {
			t.Errorf("[AC-063] CompareDebVersion(%q, %q) = %d, dpkg says %d", c.a, c.b, got, c.want)
		}
		if got := CompareDebVersion(c.b, c.a); got != -c.want {
			t.Errorf("[AC-063] CompareDebVersion(%q, %q) = %d, dpkg says %d (reversed)", c.b, c.a, got, -c.want)
		}
	}
}
