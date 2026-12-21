package collectors

import (
	"context"
	"strings"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/shirou/gopsutil/v3/disk"
)

type DiskCollector struct{}

func (c *DiskCollector) Name() string { return "disk" }

func (c *DiskCollector) Collect(ctx context.Context) (interface{}, error) {
	info := &models.DiskInfo{}

	// Collect all mount points (all=true) so FUSE-based pools like
	// fuse.mergerfs are included. SkipPartition filters out virtual/pseudo
	// and read-only filesystems; deduplicate by mount point.
	seen := make(map[string]bool)
	partitions, err := disk.PartitionsWithContext(ctx, true)
	if err == nil {
		for _, p := range partitions {
			if SkipPartition(p) || seen[p.Mountpoint] {
				continue
			}
			usage, err := disk.UsageWithContext(ctx, p.Mountpoint)
			if err != nil || usage.Total == 0 {
				continue
			}
			seen[p.Mountpoint] = true
			info.Filesystems = append(info.Filesystems, models.Filesystem{
				MountPoint:     p.Mountpoint,
				Device:         p.Device,
				FSType:         p.Fstype,
				TotalGB:        float64(usage.Total) / 1024 / 1024 / 1024,
				UsedGB:         float64(usage.Used) / 1024 / 1024 / 1024,
				FreeGB:         float64(usage.Free) / 1024 / 1024 / 1024,
				UsagePercent:   usage.UsedPercent,
				MountOptions:   strings.Join(p.Opts, ","),
				IsNetworkMount: IsNetworkFS(p.Fstype),
				IsPool:         models.IsPoolFilesystem(p.Fstype, p.Device),
			})
		}
	}

	// Block devices (IOCounters gives us device names)
	ioCounters, err := disk.IOCountersWithContext(ctx)
	if err == nil {
		for name := range ioCounters {
			info.BlockDevices = append(info.BlockDevices, models.BlockDevice{
				Name: name,
			})
		}
	}

	return info, nil
}

// pseudoFS lists virtual filesystems that never hold user data. devfs is the
// macOS/BSD /dev; autofs covers macOS "map auto_home" style automounts.
var pseudoFS = map[string]bool{
	"tmpfs": true, "devtmpfs": true, "devfs": true, "sysfs": true, "proc": true,
	"devpts": true, "securityfs": true, "cgroup": true, "cgroup2": true,
	"pstore": true, "debugfs": true, "tracefs": true, "configfs": true,
	"fusectl": true, "mqueue": true, "hugetlbfs": true, "binfmt_misc": true,
	"autofs": true, "efivarfs": true, "ramfs": true, "overlay": true,
	"nsfs": true, "fuse.lxcfs": true, "fuse.gvfsd-fuse": true, "squashfs": true,
}

var networkFS = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb": true, "smbfs": true,
	"sshfs": true, "fuse.sshfs": true,
}

// IsNetworkFS reports whether fstype is a network filesystem.
func IsNetworkFS(fstype string) bool { return networkFS[fstype] }

// SkipPartition reports whether a partition should be left out of disk
// reporting and disk-usage alerts: pseudo filesystems, kernel mount trees,
// and read-only mounts (macOS simulator runtimes, snaps, ISO images), which
// are full by design and can never be filled further.
func SkipPartition(p disk.PartitionStat) bool {
	if pseudoFS[p.Fstype] {
		return true
	}
	for _, prefix := range []string{"/proc", "/sys", "/dev", "/run/lock", "/snap/"} {
		if strings.HasPrefix(p.Mountpoint, prefix) {
			return true
		}
	}
	for _, opt := range p.Opts {
		if opt == "ro" {
			return true
		}
	}
	return false
}
