package launcher

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// scenario runs one update from the first request to its end. The fault hook
// of the first engine ends it at the n-th hit (a crash); then a new engine
// continues on the same folders.
type crashRun struct {
	h       *harness
	hits    []string
	crashAt int // 1-based hit number, 0 = no crash
	crashed bool
	good    bool
}

func (c *crashRun) fault(point string) error {
	c.hits = append(c.hits, point)
	if c.crashAt > 0 && len(c.hits) == c.crashAt {
		c.crashed = true
		return errCrash
	}
	return nil
}

// settle ticks until the launcher is idle with a result, or fails.
func (c *crashRun) settle() {
	h := c.h
	for i := 0; i < 3000; i++ {
		h.clock.Advance(2 * time.Second)
		if err := h.eng.Tick(); err != nil {
			require.ErrorIs(h.t, err, errCrash, "only the simulated crash may fail a tick")
			return
		}
		st := h.eng.st
		if st.State == launchproto.StateIdle && st.Last != nil && !exists(h.layout.IncomingPath) {
			return
		}
	}
	h.t.Fatalf("the update did not end (state %s)", h.eng.st.State)
}

func runCrashScenario(t *testing.T, good bool, crashAt int) (*crashRun, string, string) {
	h := newHarness(t)
	c := &crashRun{h: h, crashAt: crashAt, good: good}
	oldSha := h.writeCurrent(oldV)
	newSha := sha(agentBytes(t, newV))
	if good {
		h.autoConfirmStarts()
	} else {
		h.crashNew()
		// old agent confirms nothing and runs; new one dies at once
	}
	require.NoError(t, h.eng.Recover())
	h.tick() // old agent running
	h.eng.fault = c.fault
	old := h.lastProc()
	h.stage(release{version: newV})
	old.exit(0)
	// Phase 1: the first engine, until the crash or the end.
	c.settle()
	if c.crashed {
		// Phase 2: the launcher process starts again. Every child died with it.
		for _, p := range h.procs {
			if !p.done {
				p.done = true
			}
		}
		h.newEngine()
		h.eng.fault = c.fault // counting goes on, but crashAt is passed
		require.NoError(t, h.eng.Recover(), "recovery after a crash at %d (%s)", crashAt, c.hits[crashAt-1])
		c.settle()
	}
	return c, oldSha, newSha
}

func TestCrashAC017_FaultAfterEveryStepThenANewLauncher(t *testing.T) {
	for _, good := range []bool{true, false} {
		name := map[bool]string{true: "good version", false: "bad version"}[good]
		ref, _, _ := runCrashScenario(t, good, 0)
		total := len(ref.hits)
		require.Greater(t, total, 8, "the scenario must cover many steps")
		for i := 1; i <= total; i++ {
			point := ref.hits[i-1]
			t.Run(fmt.Sprintf("%s/%02d-%s", strings.ReplaceAll(name, " ", "-"), i, point), func(t *testing.T) {
				c, oldSha, newSha := runCrashScenario(t, good, i)
				h := c.h
				cur := hashOrEmpty(h.layout.AgentPath)
				assert.Contains(t, []string{oldSha, newSha}, cur, "a complete agent is present")
				st := h.state()
				assert.Equal(t, launchproto.StateIdle, st.State, "one end state is reached")
				require.NotNil(t, st.Last)
				if good {
					assert.Equal(t, launchproto.ResultInstalled, st.Last.State, "a good version ends confirmed")
					assert.Equal(t, newSha, cur)
				} else {
					assert.Equal(t, launchproto.ResultError, st.Last.State, "a bad version ends rolled back")
					assert.Equal(t, oldSha, cur)
				}
				// the status file shows the same end
				var s maintenance.UpdateStatus
				require.NoError(t, launchproto.ReadJSON(h.layout.StatePath(launchproto.FileStatus), &s))
				assert.Equal(t, st.Last.State, s.State, "status.json shows the last result")
				assert.Equal(t, newSha, s.SHA256)
				// starts used are not reset by a restart: at most three of the bad version
				if !good {
					bad := 0
					for _, sp := range h.specs {
						_ = sp
					}
					for _, p := range h.procs {
						if p.code == 1 && p.done {
							bad++
						}
					}
					assert.LessOrEqual(t, bad, launchproto.MaxStarts, "starts are counted across restarts")
				}
				// nothing is left over
				_, err := os.Stat(h.layout.IncomingPath)
				assert.True(t, os.IsNotExist(err), "no incoming file remains")
				assert.NoDirExists(t, h.layout.StagedDir)
			})
		}
	}
}

func TestCrashAC017_UnreadableStateKeepsTheCurrentAgentRunning(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	require.NoError(t, os.WriteFile(h.layout.StatePath(launchproto.FileLauncher), []byte("{broken"), 0o600))
	require.NoError(t, h.eng.Recover())
	assert.FileExists(t, h.layout.StatePath(launchproto.FileLauncherBad), "one copy of the unreadable file is kept")
	h.tick()
	assert.Len(t, h.procs, 1, "the current agent runs")
	assert.Equal(t, launchproto.StateIdle, h.eng.st.State)
}

func TestCrashAC017_MissingCurrentIsRestoredFromPrevious(t *testing.T) {
	h := newHarness(t)
	sum := sha(agentBytes(t, oldV))
	require.NoError(t, os.WriteFile(h.layout.PreviousPath, agentBytes(t, oldV), 0o755))
	require.NoError(t, h.eng.Recover())
	assert.Equal(t, sum, hashOrEmpty(h.layout.AgentPath))
}
