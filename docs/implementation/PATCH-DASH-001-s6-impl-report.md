# PATCH-DASH-001 slice 6 (Check now): implementation report

Story ID: PATCH-DASH-001, slice 6
Engineer: Senior Dev Agent (Sonnet 5.5)
Branch: `feat/patch-dash-s6-check-now`, cut from main at 2ddb02d (slices 1 to 5 and 7 merged). Nothing pushed, tagged or deployed.
Detected stack: Go 1.24 (module `github.com/DesyncTheThird/rIOt`, chi v5, pgx v5), React + TypeScript + Tailwind (vitest, Testing Library), PostgreSQL 16, POSIX shell and Python installer fixtures. No new dependency.

## Completed components

| Layer | Files | What |
|---|---|---|
| Models | `internal/models/patch_refusal.go` (+test), `command_policy.go` | `Refused*` codes R1 to R18, `RefusalMessage`, `ActionOSCheckUpdates` (host-locked, dedupe-critical) |
| Helper | `internal/maintenance/planbudget.go`, `planproto.go`, `planstore_linux.go`, `planstore_other.go`, `plan_worker.go`, `plan_runner_linux.go`, `plan_runner_other.go`, small byte-identical refactors in `rotate.go`, `rotate_linux.go`, `worker.go`, `io_linux.go` | Request v3 `check`, records in `/var/lib/riot-maintenance-plan`, one strict refresh, own allow function (`CheckCommandAllowed`) |
| Helper entry | `cmd/riot-maintenance/main_linux.go` | start order, `--capabilities` prints `request-versions=1,2,3`, seams for tests |
| Agent | `internal/agent/patch_actions.go`, `extra_updaters.go`, `maintenance.go`, `commands.go`, `command_lifecycle.go`, `doctor.go`, `doctor_plan.go` | `executeCheckNow`, observer that never detaches, recovery after a restart, blocker rule, doctor line |
| Server | `internal/server/updatesview/{availability,view}.go`, `handlers/{patch_actions,commands}.go`, `db/command_repo.go`, `testutil/mocks.go`, `events/generator.go` | one decider (`ComputeActions`) for page and endpoint, 10-minute rule on server-owned status |
| Installer | `scripts/install.sh`, `scripts/test_install_maintenance.py`, `.github/workflows/ci.yml` | new directory (root:riot 0750, only where detached maintenance is supported), previous-helper step runs the new test |
| Dashboard | `web/src/components/updates/{UpdateActions,DeviceUpdates}.tsx`, `web/src/utils/patchActions.ts`, `web/src/api/{client,demo-client,demo-data}.ts`, `web/src/components/ui/labels.ts` | Check now button, plain-words refusals, demo states, labels |
| Docs | `README.md`, `CHANGELOG.md`, `docs/ops/os-maintenance.md` | Check now section, the new directory, capabilities, operator steps |

## Commits

| Commit | Content |
|---|---|
| 114b767 | models: action constant, refusal codes |
| 4bd342d | helper package: request, record, worker, plan store |
| dc1f389 | helper start order and capabilities |
| fa1a429 | agent: run, report, blocker |
| db70c41 | server: endpoint, shared decider, limit |
| 9f6a807 | agent: recovery, lifecycle sites, doctor |
| a4579ba | installer, previous-helper test, CI |
| d53c883 | dashboard |
| aed5f08 | README, CHANGELOG, ops guide |
| cf7b753 | installer fixes (directory only on detached hosts), AC-055 test |

## Test summary (acceptance criteria and conditions)

Test names carry `_PD_AC0nn_` (Go) or `[PATCH-DASH-001 AC-0nn]` (web). Counts are of named tests whose name or message carries the AC.

| AC / condition | Tests | Where |
|---|---|---|
| AC-025 (FR-026, no confirmation for Check now) | web: sends once, no dialog, no second send while running | `web/src/components/updates/UpdateActions.test.tsx` |
| AC-026 (FR-027, refusals R1 to R8 as 4xx, none create a command) | handler refusal table and codes (R1 403, R7 429 with `Retry-After`, others 422), exact keys, refusal text table; web: button disabled with the reason, keyboard reachable, text not HTML, endpoint refusal shown; demo shows every state | `handlers/patch_actions_test.go`, `models/patch_refusal_test.go`, `UpdateActions.test.tsx`, `web/src/api/demoFleetUpdates.test.ts` |
| AC-038 (FR-044, lists refreshed and nothing else) | worker runs exactly the one refresh; agent success maps to `refreshed`; lifecycle and recovery; handler accepts only empty params; automatic patching sends only `full` | `plan_worker_test.go`, `planstore_linux_test.go`, `main_plan_linux_test.go`, `agent/patch_actions_test.go`, `patch_actions_lifecycle_test.go`, `handlers/patch_actions_test.go`, `auto_patch_check_test.go` |
| AC-039 (FR-045, FR-046: patching off, 10-minute rule on server and root) | agent refuses with patching off; server window counts rows by creation time and ignores the agent step; root counts toward the run limit; PG test of the window | `agent/patch_actions_test.go`, `handlers/fleet_updates_test.go`, `handlers/patch_actions_test.go`, `db/telemetry_updates_pg_test.go`, `plan_worker_test.go`, `planstore_linux_test.go` |
| AC-040 (FR-047, failed list gives failure, age not reset) | worker marks a refresh with an error as failed and writes no stamp; agent reports `refresh_failed` | `plan_worker_test.go`, `agent/patch_actions_test.go` |
| AC-041 (FR-048, automatic patching sentence) | web: sentence shown only when automatic patching is on | `UpdateActions.test.tsx` |
| AC-051 | agent version/helper mixes | `agent/patch_actions_test.go` |
| AC-053 | duplicate id in either directory refuses; doctor reports the new directory; installer creates it, keeps its content, refuses link/foreign owner/group-writable/file, adds no sudo line, and is absent without detached maintenance | `planstore_linux_test.go`, `doctor_plan_test.go`, `scripts/test_install_maintenance.py` (`test_PD_AC053_*`) |
| AC-055 (NFR-005, many Checks take no room from patch records) | 35 Checks then `full` still starts, old directory untouched | `TestPlanStore_PD_AC055_ManyChecksNeverTakeRoomFromPatchRecords` |
| AC-065 (R18, run limit) | counts in both directories, never errors, bounded at 256 names | `main_plan_linux_test.go`, `main_start_linux_test.go`, `plan_worker_test.go`, `planstore_linux_test.go`, `agent/patch_actions_test.go`, `patch_refusal_test.go` |
| AC-070 | allow function of the plan worker | `plan_worker_test.go` |
| AC-071 (previous helper) | real v2.90.0 helper builds, answers `request-versions=1,2`, runs `full` beside real Check records, never touches the new directory (byte-for-byte) | `rollback_linux_test.go` (`TestRollback_PD_AC071_PreviousHelperNeverSeesARealCheckRecord`), `ci.yml` previous-helper step |
| AC-078 (C20, damage in the new directory never stops full/security/repair) | damaged, missing, wrong-rights and link cases; interrupted run archived | `planstore_linux_test.go`, `plan_worker_test.go`, `main_plan_linux_test.go` |
| AC-079 (interrupted Check blocks nothing) | blocker rule, restart recovery | `plan_worker_test.go`, `agent/patch_actions_test.go`, `main_start_linux_test.go` |
| AC-081 (rotation bounds) | at most 29 records / 8 MiB, a journal line per removal | `planstore_linux_test.go`, `main_start_linux_test.go` |

## Bounds (every wait, buffer, list, file and retry)

- Helper time: 0:10 prerequisites + 5:00 refresh + 0:15 stop + 0:15 finish = 5:40 against 6:00 root budget, the agent's 9 min, the unit's 35 min; server deadline 15 min, queue 30 min.
- Records: class P 15 / 4 MiB, class N 12 / 2.5 MiB, at most 29 records and 8 MiB after a run; Check output 24 KiB, record 192 KiB; run-count reader reads at most 256 names; temp-file sweep 1,024 per run.
- Agent: observer ends on timeout, shutdown, or 10 idle polls; no retry; capability answer cut by a cancelled context is not cached; answers cached 10 minutes otherwise.
- Server: one Check per host in 10 minutes; Check window query bounded by time and status; text from agent and apt is length-bounded and rendered as text.
- No new sudoers line, no new dependency, no migration.

## Deviations and decisions for architect review

1. `parseCapabilities` is unchanged (still two lines); only the helper text changed to `request-versions=1,2,3`. The brief said "change it together"; the parser needed no change.
2. Server window: an attempt that the agent refused still counts toward the 10 minutes, because the server ignores every agent-reported step (point 6 of the brief). FR-046 says a refused Check "does not count"; this reads that as refused by the server. Changed PG test expectations accordingly (see below). **Architect: confirm.**
3. Step `refresh_failed` for a failed or interrupted refresh is my own name; the ADD names no step for it.
4. The plan worker has its own allow function and runner; `CommandAllowed` is untouched because slice 8's `plan_unwired_*` tests require the old one not to know the strict refresh.
5. The observer never detaches (a detached Check would hold the host key); recovery after an agent restart is `recoverCheckCommand`.
6. The directory `/var/lib/riot-maintenance-plan` is not in the installer's backup list (it holds nothing worth restoring); it is created only where detached maintenance is supported, and checked before the first change wherever it exists.
7. EX7 sudo call-site guard gained `patch_actions.go|runDetachedCheck: 1` (the same fixed `systemctl start --no-block riot-maintenance.service`; no new sudoers line).
8. Pre-existing: `go vet` for GOOS=linux GOARCH=arm reports a type mismatch in `internal/server/storage/headroom_linux.go` (server code, not built for arm; not touched).

## Existing assertions changed

- `command_policy_test.go`: dedupe-critical list from 4 to 5 entries (adds `os_check_updates`).
- `handlers/fleet_updates_test.go`: the refused/cancelled window test rewritten for the server-owned rule.
- `db/telemetry_updates_pg_test.go`: dev-3 now contains the CheckAt minus one minute row.
- `agent/patch_actions_data_test.go`: table renamed `..._ThisAgentSendsOnlyCheckNow`; the stamp test expects `["check"]`; doctor texts updated.
- `agent/patch_actions_qa_test.go`: cancelled-context test now asserts the failure is NOT cached; shipped-table test expects `check` only.
- `agent/safety_ex7_test.go`: call-site map as in deviation 7.
- `cmd/riot-maintenance/main_start_linux_test.go`, `main_extra_linux_test.go`: rig wraps the request in an `Inbox`; capabilities text `1,2,3`.

## Version mixes

| Server | Agent | Helper | Result |
|---|---|---|---|
| new | new | new | Check now offered and works |
| new | new | old (`1,2`) | refused R3 "helper too old, re-run install.sh as root" |
| new | old | any | refused R2 "agent must be updated" (no installer message) |
| old | any | any | server rejects the unknown action; page does not show the button |
| any | new | new, directory missing | the helper cannot write a record: refused with the helper's own message; installer creates it |
| rollback | new | previous v2.90.0 | runs `full` as before; never sees the new directory (test with the real binary) |

## Operator steps

1. Update the server, then agents (agent update alone fixes "agent too old").
2. On each apt host, re-run `install.sh` as root once: creates `/var/lib/riot-maintenance-plan` and installs the new helper. No sudoers change.
3. Nothing else; no `collector.enabled` change (no new collector).

## Meeting points with slice 8 (branch `feat/patch-dash-s8-plan-library`)

- `capabilitiesText` unwired test expects `1,2`; update at merge.
- `PlanRefuse*` strings versus `models.Refused*`: compare; slice 8 `PlanRefuseRefreshFailed = "refused_refresh_failed"`.
- `ci.yml` and `CHANGELOG.md` trivial conflicts.
- Identifiers: this branch has `checkRefreshArgs` and `CheckCommandAllowed`; no `StrictRefreshCommand` was copied.
- Slice 8 requires `ParseRequest` of v3 to stay refused; it does.

## Uncertainties

- Deviation 2 (refused-by-agent attempts count toward the window).
- The `refresh_failed` step name.
- The installer was verified in the disposable fixtures only (no systemd as PID 1).

## Test run output

| Run | Result |
|---|---|
| `go test -count=1 ./...` (Windows) | all packages ok, no failure |
| PostgreSQL as CI (`postgres:16`, integration tag, `./internal/server/db ./internal/server/partition ./internal/server/storage`) | ok (db 65 s). On Docker Desktop with the data on the container disk the db package ran out of the 10-minute default timeout (migrations per test); the passing run used tmpfs data, `fsync=off` and `-timeout 40m`. Code and tests are identical |
| `-race`, root, `internal/maintenance` `cmd/riot-maintenance` `cmd/riot-agent-apply` | ok (343 s, 15 s, 9 s) |
| `-race`, root, `internal/agent` | ok (1446 s under heavy load; the 10-minute default timed out twice while three containers ran at once, so it was re-run alone with `-timeout 40m`) |
| `-race`, uid 1000, same four packages | ok (17 s, 1 s, 20 s, 1052 s) |
| New AC-055 test, `-race`, root | ok |
| `go vet` linux amd64, arm64 | clean; arm: only the existing `internal/server/storage/headroom_linux.go` mismatch; darwin build of `internal/maintenance` and `internal/agent` ok |
| Installer fixtures, mawk, `debian:bookworm-slim` | Ran 108, OK |
| Installer fixtures, mawk, `debian:trixie-slim` | Ran 108, OK |
| Apt recovery fixture (bookworm) | passes (the fixture's final line shows the AC-004 evidence); run through a CR-stripped copy because the Windows checkout has CRLF |
| List-age fixtures `TestApt_` on bookworm and trixie | PASS on both |
| Previous helper (real v2.90.0 built from the tag) on bookworm | PASS, including `TestRollback_PD_AC071_PreviousHelperNeverSeesARealCheckRecord` |
| web: `npx tsc --noEmit`, `npm run test:run`, `npm run build` | clean; 150 files, 2,663 tests (before the 3 added demo tests, which passed in their own run); build ok |
