package db

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Added by QA Engineer. PATCH-DASH-001 AD-008, SEC-009: rows that were queued or
// stored before the upgrade, with params shapes no slice-7 caller writes any more.
// Skips unless RIOT_TEST_PG_URL names a test database.

// insertRawParams stores one os_update whose params column is the given JSON text.
func (e *pgEnv) insertRawParams(id, device, params, status, step string, offset time.Duration) {
	e.T.Helper()
	e.insertRaw(rawCommand{ID: id, DeviceID: device, Action: "os_update", Status: status, Params: params, CreatedAt: pgNow.Add(offset)})
	e.Exec(`UPDATE commands SET step=$2 WHERE id=$1`, id, step)
}

// Covers AC-069. A row from an older server or client counts as a full run for
// the badge, whatever shape its params have, so it can still hold a failure.
func TestBadgeRun_PD_AC069_QA_LegacyParamsShapesAreFullRuns(t *testing.T) {
	shapes := map[string]string{
		"json null":            `null`,
		"empty mode":           `{"mode":""}`,
		"null mode":            `{"mode":null}`,
		"numeric mode":         `{"mode":5}`,
		"capital Mode":         `{"Mode":"security_only"}`,
		"capital value":        `{"mode":"Security_Only"}`,
		"unknown mode":         `{"mode":"nonsense"}`,
		"padded new mode":      `{"mode":"security_only "}`,
		"packages without mode": `{"packages":["curl"]}`,
	}
	for name, params := range shapes {
		t.Run("[AC-069] "+name, func(t *testing.T) {
			env := newPGEnv(t, 0)
			env.seedDevice("dev-1")
			ctx := withDeadline(t, 30*time.Second)
			env.insertRawParams("legacy", "dev-1", params, "failed", "", -2*time.Hour)
			env.insertOSUpdate("later-new", "dev-1", "security_only", "succeeded", "installed", -time.Hour)

			got, err := env.repo().LatestFinishedOSUpdates(ctx)

			require.NoError(t, err)
			assert.Equal(t, "legacy", got["dev-1"].ID, "[AC-069] the legacy row is a full run and keeps the failure")
		})
	}
}

// Covers AC-069. The same legacy rows keep the cooldown, exactly as the old
// last-ten-commands loop did, and a future timestamp still counts.
func TestCooldown_PD_AC069_QA_LegacyRowsAndFutureTimestampsCount(t *testing.T) {
	shapes := map[string]string{
		"json null":     `null`,
		"empty array":   `[]`,
		"empty mode":    `{"mode":""}`,
		"null mode":     `{"mode":null}`,
		"numeric mode":  `{"mode":5}`,
		"capital value": `{"mode":"Security_Only"}`,
	}
	for name, params := range shapes {
		t.Run("[AC-069] harmless-looking row with params "+name+" counts", func(t *testing.T) {
			env := newPGEnv(t, 0)
			env.seedDevice("dev-1")
			ctx := withDeadline(t, 30*time.Second)
			env.insertRawParams("c1", "dev-1", params, "succeeded", "nothing_to_do", -5*time.Minute)

			active, err := env.repo().OSUpdateCooldownActive(ctx, "dev-1", pgNow.Add(-time.Hour))

			require.NoError(t, err)
			assert.True(t, active, "[AC-069] only the two new modes can be skipped, whatever step an agent reports")
		})
	}

	t.Run("[AC-069] a command stamped in the future counts, as it did", func(t *testing.T) {
		env := newPGEnv(t, 0)
		env.seedDevice("dev-1")
		ctx := withDeadline(t, 30*time.Second)
		env.insertOSUpdate("c1", "dev-1", "full", "succeeded", "", 3*time.Hour)

		active, err := env.repo().OSUpdateCooldownActive(ctx, "dev-1", pgNow.Add(-time.Hour))

		require.NoError(t, err)
		assert.True(t, active)
	})

	t.Run("[AC-069] a cooldown of zero minutes ignores a run stamped at the same instant", func(t *testing.T) {
		env := newPGEnv(t, 0)
		env.seedDevice("dev-1")
		ctx := withDeadline(t, 30*time.Second)
		env.insertOSUpdate("c1", "dev-1", "full", "succeeded", "", 0)

		active, err := env.repo().OSUpdateCooldownActive(ctx, "dev-1", pgNow)

		require.NoError(t, err)
		assert.False(t, active, "created_at > since is strict, as now.Sub(created) < 0 was")
	})

	t.Run("[AC-069] every status of a full run counts", func(t *testing.T) {
		for _, status := range []string{"queued", "dispatched", "running", "succeeded", "failed", "timed_out", "cancelled", "expired"} {
			env := newPGEnv(t, 0)
			env.seedDevice("dev-1")
			ctx := withDeadline(t, 30*time.Second)
			env.insertOSUpdate("c1", "dev-1", "full", status, "", -time.Minute)

			active, err := env.repo().OSUpdateCooldownActive(ctx, "dev-1", pgNow.Add(-time.Hour))

			require.NoError(t, err, status)
			assert.True(t, active, "[AC-069] a full run in status %s counts", status)
		}
	})

	t.Run("[AC-069] a failed query returns an error, not false", func(t *testing.T) {
		env := newPGEnv(t, 0)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		active, err := env.repo().OSUpdateCooldownActive(ctx, "dev-1", pgNow)

		assert.Error(t, err, "the handler sends nothing on an error")
		assert.False(t, active)
	})
}
