package agent

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// PATCH-DASH-001 AD-006: doctor shows the run limit in force in one of four
// states. It reads the setting through the same reader as the helper.
func TestDoctor_PD_AC081_FourStates(t *testing.T) {
	show := func(limit maintenance.RunLimit) string {
		return captureStdout(func() { reportRunLimit(limit) })
	}
	t.Run("[AC-081] a valid file is a pass with the value and the path", func(t *testing.T) {
		out := show(maintenance.RunLimit{Value: 9, Origin: maintenance.RunLimitFromFile})
		assert.Contains(t, out, "Maintenance Run Limit")
		assert.Contains(t, out, "\033[32m✓\033[0m at most 9 maintenance runs per hour (/etc/riot-maintenance/run-limit.json)")
		assert.NotContains(t, out, "!", "a valid setting is not a warning:\n"+out)
	})
	t.Run("[AC-081] a missing file is a pass that says it is the default and that install.sh creates it", func(t *testing.T) {
		out := show(maintenance.RunLimit{Value: 12, Origin: maintenance.RunLimitFromDefault})
		assert.Contains(t, out, "\033[32m✓\033[0m at most 12 maintenance runs per hour (default, no file at /etc/riot-maintenance/run-limit.json)")
		assert.Contains(t, out, "install.sh")
		assert.NotContains(t, out, "!", out)
	})
	t.Run("[AC-081] a fault is a warning with the reason, the value 6 and the allowed range", func(t *testing.T) {
		out := show(maintenance.RunLimit{Value: 6, Origin: maintenance.RunLimitFromFault, Fault: errors.New("max_runs_per_hour 30 is outside 6 to 24")})
		assert.Contains(t, out, "\033[33m!\033[0m")
		assert.Contains(t, out, "max_runs_per_hour 30 is outside 6 to 24")
		assert.Contains(t, out, "6 maintenance runs per hour apply")
		assert.Contains(t, out, "allowed: 6 to 24")
		assert.NotContains(t, out, "✓", out)
	})
	t.Run("[AC-081] a setting this account cannot read is a warning that points to running doctor as root", func(t *testing.T) {
		out := show(maintenance.RunLimit{Origin: maintenance.RunLimitUnreadable, Fault: os.ErrPermission})
		assert.Contains(t, out, "\033[33m!\033[0m")
		assert.Contains(t, out, "run doctor as root")
		assert.NotContains(t, out, "maintenance runs per hour apply", "it must not claim a value it cannot know:\n"+out)
	})
	t.Run("[AC-081] doctor shows the limit only on a host with detached maintenance and reads it with the helper's reader", func(t *testing.T) {
		src, err := os.ReadFile("doctor.go")
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(src), "\r\n", "\n")
		assert.Contains(t, text, "if runtime.GOOS == \"linux\" && commandExists(\"apt-get\") {\n\t\treportRunLimit(maintenance.ReadRunLimit())")
	})
}
