# Implementation Report: PATCH-DASH-001, slice 4 (Server data)

Story ID: PATCH-DASH-001 (slice 4)
Engineer: Senior Dev Agent (Go backend; no frontend, no migration)
Date: 2026-12-15
Detected stack: Go 1.x module `github.com/DesyncTheThird/rIOt`, chi v5, pgx v5, PostgreSQL 16, testify. No new dependency.
Branch: `feat/patch-dash-s4-server-data` (contains slice 3, DEVICE-OS-001 and slice 7). No slice 3 file was edited.

## Completed Components

| File | Action | Notes |
|------|--------|-------|
| `internal/server/updatesview/state.go` | new | `ComputeState` (AD-010): Known / Can't tell (reasons) / Not supported; boundaries inclusive |
| `internal/server/updatesview/availability.go` | new | `ComputeActions`: refusal order R5, R4, R2, R3, R1, R7; Check now once per 10 min |
| `internal/server/updatesview/view.go` | new | `Build`: the one builder (AD-009); items with `count`/`security_count`; response budgets |
| `internal/server/handlers/updates_ingest.go` | new | `limitUpdatesSection` (AD-011): never rejects |
| `internal/server/handlers/fleet_updates.go` | new | `GET /api/v1/fleet/updates`, `?device=` |
| `internal/server/handlers/handlers.go` | edit | one call to `limitUpdatesSection` in `Telemetry`, before storage, size check and broadcast |
| `internal/server/router.go` | edit | route in the admin-session group, after patch-status |
| `internal/server/db/interfaces.go` | edit | `GetFleetUpdateInputs`, `RecentUpdateCommands`, their types |
| `internal/server/db/telemetry_repo.go` | edit | `fleetUpdateInputsSQL`, `GetFleetUpdateInputs` |
| `internal/server/db/command_repo.go` | edit | `RecentUpdateCommands` |
| `internal/testutil/mocks.go` | edit | mock fields and methods for the two new repository methods |
| `CHANGELOG.md`, `README.md` | edit | Unreleased entries, API table row |
| tests | new | see below |

## Query plan, bound and size

One statement, run once per request. For every device, and for each of the two sections (updates, docker), a LATERAL subquery reads the newest snapshots of that device in `timestamp DESC` order through `idx_telemetry_device_time` (partition index `telemetry_snapshots_legacy_device_time` in the tests), at most 200 of them (`LIMIT 200` written into the text so the planner sees it), and takes the first one that has the section. A snapshot trimmed by the storage quota therefore falls back to the last one that has it. The allowlisted projection (package rows, held lists, up to 200 outdated containers, counts) is cut in SQL with `left()` and `LIMIT`; nothing else of a snapshot reaches Go. Windows and macOS hosts are not looked at for packages, hosts without Docker not for containers.

Measured with `EXPLAIN (ANALYZE)` (tests `PlanOpensOneSnapshot...` and `PlanBoundsAHostThatNeverReports...`, plan printed in the run log):
- Newest snapshot has the section: one index row read and one section opened per host and section (20 hosts with 3,000 snapshots each: 20 loops), no Seq Scan on `telemetry_snapshots`, 3 ms execution.
- Host that never reports updates: costs the lookback of 200 rows, never more (10 such hosts: 2,000 section extractions); a Windows host costs none.
- 50 hosts x 200 items with 40 snapshots each: about 200-270 ms in the test, limit 1 s.

Honest note: the data column of each opened snapshot is still detoasted by PostgreSQL (the same pattern as `GetFleetContainerLeaderboard`). Only the projection is sent to Go, and the section is extracted once per looked-at row (`OFFSET 0` barrier).

Size bound of the answer (test `AC056_SizeBound...`, measured worst case: every host at the limits, 200 rows per host, long texts):
- 11 hosts: 9,804,889 bytes. 500 hosts: 18,766,820 bytes.
- The ADD estimated "about 14 MB"; the measured worst case for 500 hosts is higher, so the test limit is 20 MB. Without the budget it was 225 MB for 500 hosts.
- Budgets over all hosts (`Build`): 20,000 package rows (ADD) and 5,000 containers (added, see deviations). The rest is folded into "N more packages" / counts, so tile sums stay right.
- Typical case (50 hosts x 200 items) is far smaller than the worst case.

## Test Summary

| AC | Test files | Tests | Status |
|----|------------|-------|--------|
| AC-003/004 (states and Can't-tell reasons) | `updatesview/state_test.go` | in the 47 of the package | pass |
| AC-005/006 (list age, future list time, boundaries) | `updatesview/state_test.go`, `db/telemetry_updates_pg_test.go` | pass | pass |
| AC-007/008/009 (no data, Not supported, Nothing to update only when Known) | `state_test.go`, `view_test.go`, `fleet_updates_test.go`, pg test | pass | pass |
| AC-010 (old agent: absent stays absent; auto-patch flag) | `view_test.go`, `fleet_updates_test.go`, pg test | pass | pass |
| AC-011 (limits at ingest and in SQL) | `handlers/updates_ingest_test.go`, `db/telemetry_updates_pg_test.go` | pass | pass |
| AC-012/013/014 (one answer per host, counting, summaries) | `view_test.go`, `fleet_updates_test.go`, pg test | pass | pass |
| AC-015/016 (containers; only allowlisted data read) | `view_test.go`, `fleet_updates_test.go`, pg test | pass | pass |
| AC-017/018/019 (errors give 500, no partial numbers; 404) | `fleet_updates_test.go` | pass | pass |
| AC-026 (session gate) | `router_fleet_updates_test.go` | 2 | pass |
| AC-035/037/039 (availability, refusal order, Check now 10 min) | `availability_test.go`, `fleet_updates_test.go`, pg test | pass | pass |
| AC-054 (reboot/release/extra/agent items count 1) | `view_test.go` | pass | pass |
| AC-056 (size and speed bounds, query plan) | `fleet_updates_test.go`, `db/telemetry_updates_pg_test.go` | pass | pass |
| AC-072/073 (OS from device row; Repair suggested after a failed run) | `view_test.go`, `fleet_updates_test.go`, pg test | pass | pass |

New test counts: updatesview 47, handlers (UpdatesIngest + FleetUpdates) 21, db PostgreSQL 17, router 2. Total 87 new tests, 0 failing.

### Test Run Output

Full suite with PostgreSQL (`RIOT_TEST_PG_URL` to a throwaway `postgres:16-alpine` on port 55444, stopped afterwards) and `go vet ./...` (clean). `gofmt -l` on all new files: clean.

```
ok  	github.com/DesyncTheThird/rIOt/cmd/riot-signer	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/agent	53.426s
ok  	github.com/DesyncTheThird/rIOt/internal/agent/collectors	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/extraupd	2.523s
ok  	github.com/DesyncTheThird/rIOt/internal/logbudget	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/maintenance	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/models	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/redact	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/releasekey	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/resilient	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server	1.554s
ok  	github.com/DesyncTheThird/rIOt/internal/server/auth	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server/ca	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server/commands	1.328s
ok  	github.com/DesyncTheThird/rIOt/internal/server/db	167.031s
ok  	github.com/DesyncTheThird/rIOt/internal/server/events	0.703s
ok  	github.com/DesyncTheThird/rIOt/internal/server/expect	1.993s
ok  	github.com/DesyncTheThird/rIOt/internal/server/handlers	11.618s
ok  	github.com/DesyncTheThird/rIOt/internal/server/ingest	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server/middleware	1.025s
ok  	github.com/DesyncTheThird/rIOt/internal/server/notify	0.932s
ok  	github.com/DesyncTheThird/rIOt/internal/server/oidc	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server/partition	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server/probes	0.934s
ok  	github.com/DesyncTheThird/rIOt/internal/server/quota	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server/scoring	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server/storage	0.381s
ok  	github.com/DesyncTheThird/rIOt/internal/server/summary	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server/updates	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server/updatesview	(cached)
ok  	github.com/DesyncTheThird/rIOt/internal/server/websocket	0.814s
ok  	github.com/DesyncTheThird/rIOt/scripts	(cached)
```

## Example answer of `GET /api/v1/fleet/updates`

Invented hosts, produced by `updatesview.Build` with a fixed clock (2026-12-15 12:00 UTC) and a newer agent release 2.91.0. It shows a Known host with every item type (alpha), a Known host with only an agent item (bravo; `up_to_date` is false because the agent item counts), a Can't tell host (charlie: old report, lists unknown, so only summaries) and a Not supported, offline host (delta). Notes for the web slice: `held` and `selectable` are per item; `not_selectable_reason` is `held` or `reboot_class`; item `count` and `security_count` are what the tile sums; `reasons` is always an array; `updates_at` and `lists_refreshed_at` are `null` when unknown; the `actions` refusals shown here are the real ones for hosts whose helper reports no patch actions yet (R3), an agent that is too old (R2) and an offline host (R5).

```json
{
  "generated_at": "2026-12-15T12:00:00Z",
  "hosts": [
    {
      "device_id": "dev-alpha",
      "hostname": "alpha",
      "status": "online",
      "os_family": "linux",
      "os_name": "Debian GNU/Linux 13",
      "package_state": "known",
      "reasons": [],
      "up_to_date": false,
      "updates_at": "2026-12-15T11:59:00Z",
      "lists_refreshed_at": "2026-12-15T11:00:00Z",
      "package_manager": "apt",
      "auto_patch": true,
      "repair_suggested": false,
      "containers_unchecked": 2,
      "actions": {
        "security_only": {
          "available": false,
          "code": "refused_helper_too_old",
          "message": "The maintenance helper on this host is too old. Re-run install.sh as root on this host."
        },
        "selected": {
          "available": false,
          "code": "refused_helper_too_old",
          "message": "The maintenance helper on this host is too old. Re-run install.sh as root on this host."
        },
        "check": {
          "available": false,
          "code": "refused_helper_too_old",
          "message": "The maintenance helper on this host is too old. Re-run install.sh as root on this host."
        }
      },
      "items": [
        {
          "id": "pkg:openssl",
          "type": "package",
          "name": "openssl",
          "installed": "3.0.1-1",
          "available": "3.0.2-1",
          "source": "stable-security",
          "security": "yes",
          "held": false,
          "summary": false,
          "lists_out_of_date": false,
          "selectable": true,
          "count": 1,
          "security_count": 1
        },
        {
          "id": "pkg:linux-image-amd64",
          "type": "package",
          "name": "linux-image-amd64",
          "installed": "6.12.0",
          "available": "6.12.1",
          "source": "stable-security",
          "security": "yes",
          "class": "kernel",
          "held": false,
          "summary": false,
          "lists_out_of_date": false,
          "selectable": false,
          "not_selectable_reason": "reboot_class",
          "count": 1,
          "security_count": 1
        },
        {
          "id": "pkg:curl",
          "type": "package",
          "name": "curl",
          "installed": "8.0-1",
          "available": "8.1-1",
          "source": "stable",
          "security": "no",
          "held": false,
          "summary": false,
          "lists_out_of_date": false,
          "selectable": true,
          "count": 1,
          "security_count": 0
        },
        {
          "id": "pkg:nginx",
          "type": "package",
          "name": "nginx",
          "installed": "1.26-1",
          "available": "1.26-2",
          "source": "stable",
          "security": "no",
          "held": true,
          "summary": false,
          "lists_out_of_date": false,
          "selectable": false,
          "not_selectable_reason": "held",
          "count": 1,
          "security_count": 0
        },
        {
          "id": "reboot",
          "type": "reboot",
          "name": "Reboot required",
          "security": "no",
          "held": false,
          "summary": false,
          "lists_out_of_date": false,
          "selectable": false,
          "count": 1,
          "security_count": 0
        },
        {
          "id": "release",
          "type": "release",
          "name": "Debian 14",
          "available": "Debian 14",
          "security": "no",
          "held": false,
          "summary": false,
          "lists_out_of_date": false,
          "selectable": false,
          "count": 1,
          "security_count": 0
        },
        {
          "id": "container:c1",
          "type": "container",
          "name": "web",
          "source": "registry.example/web:1",
          "security": "no",
          "held": false,
          "summary": false,
          "lists_out_of_date": false,
          "selectable": false,
          "count": 1,
          "security_count": 0
        },
        {
          "id": "agent",
          "type": "agent",
          "name": "rIOt agent",
          "installed": "2.90.0",
          "available": "2.91.0",
          "security": "no",
          "held": false,
          "summary": false,
          "lists_out_of_date": false,
          "selectable": false,
          "count": 1,
          "security_count": 0
        }
      ]
    },
    {
      "device_id": "dev-bravo",
      "hostname": "bravo",
      "status": "online",
      "os_family": "linux",
      "os_name": "Ubuntu 24.04",
      "package_state": "known",
      "reasons": [],
      "up_to_date": false,
      "updates_at": "2026-12-15T09:00:00Z",
      "lists_refreshed_at": "2026-12-15T09:00:00Z",
      "package_manager": "apt",
      "auto_patch": false,
      "repair_suggested": false,
      "containers_unchecked": 0,
      "actions": {
        "security_only": {
          "available": false,
          "code": "refused_agent_too_old",
          "message": "The agent must be updated to use this action."
        },
        "selected": {
          "available": false,
          "code": "refused_agent_too_old",
          "message": "The agent must be updated to use this action."
        },
        "check": {
          "available": false,
          "code": "refused_agent_too_old",
          "message": "The agent must be updated to use this action."
        }
      },
      "items": [
        {
          "id": "agent",
          "type": "agent",
          "name": "rIOt agent",
          "installed": "2.80.0",
          "available": "2.91.0",
          "security": "no",
          "held": false,
          "summary": false,
          "lists_out_of_date": false,
          "selectable": false,
          "count": 1,
          "security_count": 0
        }
      ]
    },
    {
      "device_id": "dev-charlie",
      "hostname": "charlie",
      "status": "online",
      "os_family": "linux",
      "os_name": "Debian GNU/Linux 12",
      "package_state": "cant_tell",
      "reasons": [
        "report_old",
        "lists_unknown",
        "list_age_unknown"
      ],
      "up_to_date": false,
      "updates_at": "2026-12-13T10:00:00Z",
      "lists_refreshed_at": null,
      "package_manager": "apt",
      "auto_patch": false,
      "repair_suggested": false,
      "containers_unchecked": 0,
      "actions": {
        "security_only": {
          "available": false,
          "code": "refused_agent_too_old",
          "message": "The agent must be updated to use this action."
        },
        "selected": {
          "available": false,
          "code": "refused_agent_too_old",
          "message": "The agent must be updated to use this action."
        },
        "check": {
          "available": false,
          "code": "refused_agent_too_old",
          "message": "The agent must be updated to use this action."
        }
      },
      "items": [
        {
          "id": "summary:more",
          "type": "package",
          "name": "12 more packages",
          "security": "unknown",
          "held": false,
          "summary": true,
          "lists_out_of_date": false,
          "selectable": false,
          "count": 12,
          "security_count": 0
        },
        {
          "id": "summary:security",
          "type": "package",
          "name": "3 security updates; this agent does not say which",
          "security": "yes",
          "held": false,
          "summary": true,
          "lists_out_of_date": false,
          "selectable": false,
          "count": 0,
          "security_count": 3
        },
        {
          "id": "agent",
          "type": "agent",
          "name": "rIOt agent",
          "installed": "2.70.0",
          "available": "2.91.0",
          "security": "no",
          "held": false,
          "summary": false,
          "lists_out_of_date": false,
          "selectable": false,
          "count": 1,
          "security_count": 0
        }
      ]
    },
    {
      "device_id": "dev-delta",
      "hostname": "delta",
      "status": "offline",
      "os_family": "windows",
      "os_name": "Windows 11",
      "package_state": "not_supported",
      "reasons": [],
      "up_to_date": false,
      "updates_at": null,
      "lists_refreshed_at": null,
      "package_manager": "",
      "auto_patch": false,
      "repair_suggested": false,
      "containers_unchecked": 0,
      "actions": {
        "security_only": {
          "available": false,
          "code": "refused_offline",
          "message": "This host is offline."
        },
        "selected": {
          "available": false,
          "code": "refused_offline",
          "message": "This host is offline."
        },
        "check": {
          "available": false,
          "code": "refused_offline",
          "message": "This host is offline."
        }
      },
      "items": []
    }
  ]
}```

## Deviations from ADD (architect review)

1. Response budgets in `Build`: 20,000 package rows over all hosts (ADD AD-011) and an added 5,000-container budget (the ADD has only the per-host 200). Reason: without them 500 worst-case hosts gave 225 MB.
2. Measured worst-case size is 18.8 MB for 500 hosts (ADD estimate about 14 MB); the test bound is 20 MB. 11 hosts: 9.8 MB. The architect should confirm 20 MB is acceptable or lower the per-host limits.
3. Availability in this slice covers host-level refusals only (R5, R4, R2, R3, R1, R7). `available: true` means no host-level refusal; request-level refusals (R6, R8, R10, R17) belong to slices 6, 9 and 10. Today `patch_actions` is empty on every agent, so R3 applies.
4. `os_check_updates` is a local literal in `command_repo.go` (slice 6 does not exist yet). Slice 6 should replace it with a model constant.
5. Container `update_reason` is not projected (the contract has no field for it).
6. Server-side `securityFirst` reorder before `models.UpdateInfo.LimitReported` (slice 3 function), so security rows survive the 1,000-row cut; plus extra count clamps and text cleaning beyond `LimitReported` (counts into [0, pending], `class` limited to kernel/gpu_driver, texts to 64 characters where short, at most 8 reboot reasons).
7. A report without `updates_at` is treated as no report; a stored report that cannot be decoded is logged and also counts as no report, so one host never hides the others (changed in review; at first it made the whole request a 500).
8. Files outside ADD Section 4: new test file `internal/server/router_fleet_updates_test.go`, test-support fields in `internal/testutil/mocks.go`.
9. "Checked recently. Try again in N minutes." follows the FRD, with "1 minute" in the singular (changed in review).
10. Family labels (`family`, `kernel_family`) are left out: slice 8. No migration (000037 not used), no new dependency. The worktree mixes LF and CRLF files; edits preserved each file's endings.

## Notes for QA

- DB tests need `RIOT_TEST_PG_URL`; without it they skip. All new SQL was run against PostgreSQL 16.
- Probe: a host whose newest snapshot was trimmed by the quota (falls back, and `updates_at` is the older snapshot's time); a snapshot dated more than 5 minutes ahead (ignored); an apt host with a report older than 24 h (Can't tell, summaries only); Check now at exactly 10:00 and 9:59 after the last.
- Slice 3 files untouched. Observation for slice 3: `LimitReported` cuts at the first 1,000 kept rows with no security preference, which is why the server reorders first.
- `up_to_date` is false for a Known host that has only an agent or container item, as the items count.
