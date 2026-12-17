package launcher

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
)

// FR-030, FR-031: on a first install or a move the agent file does not exist
// until the first swap. The full check runs before that (install script,
// preflight, swap) and must not call its absence unsafe. An agent file that is
// there is still checked.
func TestTrustCheckFR031_AgentMayBeMissingButIsCheckedWhenPresent(t *testing.T) {
	for _, goos := range []string{"darwin", "windows"} {
		l := launchproto.LayoutIn(goos, t.TempDir())
		assert.NotContains(t, requiredPaths(l), l.AgentPath, goos)
		assert.Contains(t, optionalPaths(l), l.AgentPath, goos)
		assert.Contains(t, requiredPaths(l), l.ProgramDir, goos)
		assert.Contains(t, requiredPaths(l), l.LauncherPath, goos)
	}
}
