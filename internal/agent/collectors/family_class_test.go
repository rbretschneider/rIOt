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

func TestCompareDebVersion_PD_AC063_ExportedFormMatches(t *testing.T) {
	pairs := [][2]string{{"1.0", "1.0"}, {"1.0-1", "1.0-2"}, {"1:0.9", "2.0"}, {"2.36-9+deb12u15", "2.36-9+rpt2+deb12u14"}, {"1.0~rc1", "1.0"}}
	for _, p := range pairs {
		if got, want := CompareDebVersion(p[0], p[1]), compareDebVersion(p[0], p[1]); got != want {
			t.Errorf("[AC-063] CompareDebVersion(%q, %q) = %d, compareDebVersion says %d", p[0], p[1], got, want)
		}
	}
}
