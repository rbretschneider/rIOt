package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/extraupd"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer. PATCH-DASH-001 slice 3, capability cache (AD-010).
// Each test counts how often the helper's --capabilities answer is asked for.

// Covers AC-052
func TestHelperCapabilities_PD_AC052_QA_HowOftenTheHelperIsStarted(t *testing.T) {
	apt := func() *models.UpdateInfo { return &models.UpdateInfo{PackageManager: "apt"} }

	t.Run("[AC-052] a missing helper is asked once per ten minutes, and the answer is []", func(t *testing.T) {
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		clk := newFakeClock()
		rig.a.clk = clk
		rig.client.capabilities = func(context.Context) ([]byte, error) {
			rig.capCalls.Add(1)
			return nil, helperAnswerError{errors.New("helper missing")}
		}
		for i := 0; i < 5; i++ {
			info := apt()
			rig.a.stampPatchActions(context.Background(), info)
			require.NotNil(t, info.PatchActions)
			assert.Empty(t, *info.PatchActions)
		}
		assert.EqualValues(t, 1, rig.capCalls.Load(), "five reports, one probe: a failed answer is cached too")
		clk.Advance(extraFactsTTL)
		rig.a.stampPatchActions(context.Background(), apt())
		assert.EqualValues(t, 2, rig.capCalls.Load())
	})

	t.Run("[AC-052] a helper installed after a miss is noticed at once by its stat signature", func(t *testing.T) {
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		rig.a.clk = newFakeClock()
		rig.client.capabilities = func(context.Context) ([]byte, error) { rig.capCalls.Add(1); return nil, errors.New("missing") }
		rig.a.stampPatchActions(context.Background(), apt())
		rig.sig = "absent|absent|absent->installed"
		rig.a.stampPatchActions(context.Background(), apt())
		assert.EqualValues(t, 2, rig.capCalls.Load())
	})

	t.Run("[AC-052] an empty signature disables the cache: the helper is started on every report", func(t *testing.T) {
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		rig.a.clk = newFakeClock()
		rig.sig = ""
		for i := 0; i < 4; i++ {
			rig.a.stampPatchActions(context.Background(), apt())
		}
		assert.EqualValues(t, 4, rig.capCalls.Load(), "documented: signature() == \"\" means no cache; on Linux it is empty only when Lstat has no Stat_t")
	})

	t.Run("[AC-052] a nil signature seam also disables the cache", func(t *testing.T) {
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		rig.a.clk = newFakeClock()
		rig.client.signature = nil
		rig.a.stampPatchActions(context.Background(), apt())
		rig.a.stampPatchActions(context.Background(), apt())
		assert.EqualValues(t, 2, rig.capCalls.Load())
	})

	t.Run("[AC-052] a probe cut by a cancelled context is not kept: the next report asks again", func(t *testing.T) {
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		clk := newFakeClock()
		rig.a.clk = clk
		rig.client.capabilities = func(ctx context.Context) ([]byte, error) {
			rig.capCalls.Add(1)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return capsText("1,2,3,4,5"), nil
		}
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		cut := apt()
		rig.a.stampPatchActions(cancelled, cut)
		assert.Equal(t, models.PatchActionList{"check", "security_only"}, *cut.PatchActions, "a cut question has no answer: root decides again, so this agent lists what it can send")
		info := apt()
		rig.a.stampPatchActions(context.Background(), info)
		assert.EqualValues(t, 2, rig.capCalls.Load(), "a working helper must not stay hidden for ten minutes because one question was cut")
		assert.Equal(t, models.PatchActionList{"check", "security_only"}, *info.PatchActions)
	})

	t.Run("[AC-052] an empty answer is unreadable and reports []", func(t *testing.T) {
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		rig.client.capabilities = func(context.Context) ([]byte, error) { return []byte{}, nil }
		info := apt()
		rig.a.stampPatchActions(context.Background(), info)
		assert.Empty(t, *info.PatchActions)
	})

	t.Run("[AC-052] the report claims one probe per host, also on a host with an extra updater", func(t *testing.T) {
		rig := newExtraRig(t, t.TempDir(), enabledCommands())
		rig.a.clk = newFakeClock()
		list := []models.ExtraUpdater{{ID: "dietpi"}}
		rig.a.stampExtraReadiness(context.Background(), list)
		rig.a.stampPatchActions(context.Background(), apt())
		assert.EqualValues(t, 1, rig.capCalls.Load(), "extraRootFacts takes its answer from helperCapabilities: one question for both")
	})

	t.Run("[AC-052] the patch_actions probe never starts a package manager or reads the policy", func(t *testing.T) {
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		rig.a.clk = newFakeClock()
		policyRead := false
		rig.client.rootPolicy = func() ([]byte, error) { policyRead = true; return extraupd.EncodePolicy(nil), nil }
		rig.client.unitShow = func(context.Context) (string, error) { t.Fatal("unitShow must not run"); return "", nil }
		rig.a.stampPatchActions(context.Background(), apt())
		assert.False(t, policyRead)
		assert.Empty(t, rig.runnerCommands)
	})
}

// Covers AC-052
func TestDerivePatchActions_PD_AC052_QA_HostileCapabilityAnswers(t *testing.T) {
	cases := map[string]string{
		"extra line":      "request-versions=1,2,3\nextra-updaters=dietpi\nfuture=1\n",
		"version 0":       "request-versions=0,3\nextra-updaters=\n",
		"version 10":      "request-versions=1,10\nextra-updaters=\n",
		"duplicate":       "request-versions=3,3\nextra-updaters=\n",
		"negative":        "request-versions=-3\nextra-updaters=\n",
		"spaces":          "request-versions=1, 3\nextra-updaters=\n",
		"swapped keys":    "extra-updaters=\nrequest-versions=1,3\n",
		"oversize answer": "request-versions=" + string(make([]byte, 300)) + "\nextra-updaters=\n",
	}
	for name, text := range cases {
		t.Run("[AC-052] "+name+" never lists an action even if the agent sent everything", func(t *testing.T) {
			caps, ok := parseCapabilities(text)
			got := derivePatchActions(allSent(), caps, ok)
			if ok {
				// A parsable answer may list 3; only then is "check" legal.
				for _, a := range got {
					assert.Contains(t, []string{"check", "security_only", "selected", "agent_security_only"}, a)
				}
				return
			}
			assert.Equal(t, []string{}, got)
		})
	}

	t.Run("[AC-052] the shipped table lists only the actions that code sends", func(t *testing.T) {
		for _, entry := range patchActionTable {
			assert.Equal(t, entry.action == "check" || entry.action == "security_only", entry.agentSends, entry.action)
		}
		caps, ok := parseCapabilities("request-versions=1,2,3,4,5\nextra-updaters=dietpi\n")
		require.True(t, ok)
		assert.Equal(t, []string{"check", "security_only"}, derivePatchActions(patchActionTable, caps, ok))
	})
}

var _ = time.Second
