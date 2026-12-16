//go:build linux

package maintenance

import (
	"context"
	"testing"
	"time"
)

// Covers AC-080 (S8-14)
func TestSection_PD_AC080_LinuxHostRefusesALockedCommandWithoutDescriptors(t *testing.T) {
	cmd := HostCommand{path: "/bin/true", limits: CommandLimits{Timeout: time.Second, Grace: time.Second}, sealed: true, locked: true}
	if _, err := NewLinuxHost().Run(context.Background(), cmd); err == nil {
		t.Errorf("[AC-080][S8-14] the host ran a locked command that carries no lock descriptor")
	}
	// The same command is refused when only some descriptors are there.
	files, err := (&fakeLocks{t: t, short: true}).ChildFiles()
	if err != nil {
		t.Fatal(err)
	}
	cmd.files = files
	if _, err := NewLinuxHost().Run(context.Background(), cmd); err == nil {
		t.Errorf("[AC-080][S8-14] the host ran a locked command with two of three descriptors")
	}
}
