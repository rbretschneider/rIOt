package collectors

import (
	"testing"

	"github.com/shirou/gopsutil/v3/disk"
)

func TestSkipPartition(t *testing.T) {
	cases := []struct {
		name string
		p    disk.PartitionStat
		want bool
	}{
		{"macOS devfs", disk.PartitionStat{Mountpoint: "/dev", Fstype: "devfs"}, true},
		{"macOS auto_home", disk.PartitionStat{Mountpoint: "/System/Volumes/Data/home", Fstype: "autofs"}, true},
		{"read-only simulator runtime", disk.PartitionStat{
			Mountpoint: "/Library/Developer/CoreSimulator/Volumes/iOS_22G86", Fstype: "apfs",
			Opts: []string{"ro", "nosuid", "local"},
		}, true},
		{"snap", disk.PartitionStat{Mountpoint: "/snap/core/1", Fstype: "squashfs"}, true},
		{"proc", disk.PartitionStat{Mountpoint: "/proc", Fstype: "proc"}, true},
		{"macOS data volume", disk.PartitionStat{
			Mountpoint: "/System/Volumes/Data", Fstype: "apfs", Opts: []string{"rw", "local"},
		}, false},
		{"linux root", disk.PartitionStat{Mountpoint: "/", Fstype: "ext4", Opts: []string{"rw", "relatime"}}, false},
		{"mergerfs pool", disk.PartitionStat{Mountpoint: "/srv/pool", Fstype: "fuse.mergerfs", Opts: []string{"rw"}}, false},
		{"root mounted with errors=remount-ro", disk.PartitionStat{
			Mountpoint: "/", Fstype: "ext4", Opts: []string{"rw", "errors=remount-ro"},
		}, false},
	}
	for _, c := range cases {
		if got := SkipPartition(c.p); got != c.want {
			t.Errorf("%s: SkipPartition = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestIsNetworkFS(t *testing.T) {
	if !IsNetworkFS("nfs4") || !IsNetworkFS("smbfs") || IsNetworkFS("apfs") {
		t.Fatal("IsNetworkFS misclassified a filesystem")
	}
}
