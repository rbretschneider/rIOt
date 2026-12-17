# Implementation Report: PATCH-DASH-001 slice 9, Security only

Story ID: PATCH-DASH-001 (slice 9, ADD 12.1 row 9)
Engineer: Senior Dev Agent
Date: 2026-12-16
Branch: `feat/patch-dash-s9-security-only` (cut from `c89c546`), local commits only.
Detected stack: Go 1.24+ module `github.com/DesyncTheThird/rIOt` (chi, pgx, golang-migrate), React + TypeScript + Tailwind (Vite, vitest, Testing Library), GitHub Actions CI.

## Completed components

| Layer | Files | Notes |
|---|---|---|
| Shared models | `internal/models/os_update_params.go`, `patch_steps.go` (new), `telemetry.go` | `security_only` joins `OSUpdateModes`; new modes accept no reboot, extra-updater or budget key; step names; the marker `agent_security_only` |
| Plan library | `internal/maintenance/planbudget.go`, `planproto.go`, `plansupport.go` (new), `section.go` | Request version 4; record fields; budget math in one place; `ConfirmsInstall`, sanitising, bounded output |
| Worker | `internal/maintenance/planrun/worker.go`, `steps.go` (new package) | The only user of the library. `installed` is written in one place (`markInstalled`) from a `*VerifiedInstall` of the same open section |
| Helper | `cmd/riot-maintenance/main_linux.go` | `request-versions=1,2,3,4`; `security_only` goes to the worker, `check` keeps `PlanWorker` |
| Agent | `internal/agent/security_only.go` (new), `extra_updaters.go`, `patch_actions.go`, `commands.go`, `reboot_auth.go`, `command_lifecycle.go` | Closed params, refusals R1, R3, R4, R18, detached run, result mapping, recovery, marker |
| Server | `commands/service.go`, `updatesview/availability.go`, `handlers/patch_actions.go`, `handlers/commands.go`, `handlers/fleet.go` | Accepts exactly `{mode: security_only}`; names the old side; bulk patch refuses new modes. No query changed |
| Dashboard | `web/src/utils/patchActions.ts`, `components/updates/UpdateActions.tsx`, `components/docker/CommandProgress.tsx`, `api/demo-client.ts` | Security only button with dialog, blocked reason, Repair button, result kinds |
| CI and docs | `.github/workflows/ci.yml`, `README.md`, `CHANGELOG.md`, `docs/ops/os-maintenance.md` | Existing real-apt step extended; previous-helper step extended |

No new sudoers line, dependency or migration. Requests, records and commands of versions 1 to 3 are unchanged. `checkAutoPatch` still sends only `full` (test in the agent and server suites).

## Test summary (AC and conditions)

| AC / condition | Test files | Status |
|---|---|---|
| AC-031 (only security targets installed), AC-033 (none proven only when proven; left out named) | `planrun/worker_test.go`, `plan_s9_test.go`, `planrun/apt_fixture_linux_test.go` (real apt) | pass |
| AC-051/052 (refresh failure refuses, list times put back) | `planrun/worker_test.go`, real apt fixture | pass |
| AC-057, AC-060 to AC-064 (budget, record limits, outputs, result mapping, repair text) | `plan_s9_test.go`, `planrun/worker_test.go`, `internal/agent/security_only_test.go`, `UpdateActions.security.test.tsx` | pass |
| AC-070, AC-075 to AC-080 (stop or crash at every step, pins and families, single writer of installed, no retries or loops) | `planrun/worker_test.go` (kill at every scripted command), real apt fixture (stop at every real command), AST test of `markInstalled` | pass |
| AC-071 (previous helper) | `rollback_linux_test.go` new `PreviousHelperNeverSeesASecurityOnlyRecord`, run with the real v2.90.0 helper | see runs |
| AC-029, AC-035 (button, which side is old) | `handlers/security_only_test.go`, `updatesview/availability_test.go`, web tests | pass |
| Guards (nothing but the worker uses the library; v5 and `packages` refused) | `plan_unwired_test.go`, `plan_unwired_linux_test.go` | pass |

## Bounds (all from `planbudget.go`)

- Time: before the download 13:00 (14:30 with pins; ADD limit 14:45); after the install 3:15; the run ends by itself at 33:55 and is stopped at 33:45, under the 35:00 unit limit; install reserve 15 min; the post-run refresh needs at least 7 min.
- Packages: 110 = min(500, 600 x 35 / (2 x 95)).
- Apt commands: 7, 8 or 9; no retries, no loops.
- Output: 24 KiB (quiet), 64 KiB (other). Record: 192 KiB (quiet), 1 MiB (other). Left-out names: 100; plan items: 500; difference: 100.
- Temp files: only the store's existing `.record-*` files, removed as before. Locks are open file description locks and are free after any exit.

## Version mixes

New agent + old helper: R3 helper too old (or R2 for an empty list). Old agent + new helper: the agent sends nothing new; the server reads no marker and says "agent too old". New server + old agent: same. Old server + new agent: ignores the new fields. Old helper after a rollback: never sees a plan record (own directory); proven by the previous-helper test.

## Deviations from the ADD (architect review)

1. Record fields `Step` and `LeftOutNames` are added to the plan record (ADD 5.3 has no step field); the step comes from fields only. The Go field is `LeftOutCount` (json `left_out`) to avoid a name clash with the library type.
2. The marker `agent_security_only` in `patch_actions`, added only when the helper answered with a non-empty list; it is never an action. Needed to tell which side is old (R2 against R3).
3. `Verify` is skipped for an install that timed out or was interrupted, to keep the 33:45 budget; the result is then `verify_failed`, never `installed`.
4. After an agent or service stop, no apt command is started.
5. `CommandProgress` (shared) got an optional `renderResult` prop.
6. The `limit*` constants moved from `section.go` to `planbudget.go`.
7. An os_update recovery marker for a Security only command whose plan record is missing falls to the old recovery path (edge case, no installs happen there).

## Existing assertions changed, and why

- `plan_unwired_test.go`: exemption for the `planrun` directory only; v4 is no longer refused by the old parser test but v5 and `packages` are (new tests); the library file list includes `plansupport.go`.
- `planproto_review_test.go` AC-043: version 4 with `security_only` is accepted, version 4 with `check` is refused.
- `os_update_params_test.go` (models and handlers), `telemetry_patchdash_qa_test.go`: the mode list and the known actions (4) include the new entries.
- `availability_test.go` AC-035: a non-empty list without the marker is "agent too old" (was helper).
- Agent tests (`patch_actions_*`, `safety_ex7_test.go`): listings include `security_only` or the marker; the sudo call-site name changed, the count did not.
- `main_extra_linux_test.go`, `main_plan_linux_test.go`, `plan_unwired_linux_test.go`: capabilities line `1,2,3,4`.

## Test runs

- Windows `go test -count=1 ./...`: all packages ok.
- `go vet ./...` for linux amd64, linux arm64, darwin arm64, and linux amd64 with `-tags aptfixture`: clean.
- Linux `-race -count=1 -timeout 40m` for `./internal/maintenance/...`, `./cmd/riot-maintenance/...`, `./internal/agent/...` in golang:1.26 (linux/amd64): as root all ok (maintenance 201 s, agent 696 s); as uid 1000 all ok (agent 624 s).
- Real apt, new worker fixtures (`planrun.test`, tag `aptfixture`): 6 of 6 passed, 0 skipped, on bookworm (apt 2.6) and trixie (apt 3.0). That includes a stop before every one of the real apt commands of a run, each followed by dpkg audit, `apt-get check`, an empty dpkg journal and free locks.
- Previous helper (real v2.90.0 binary): `FullHistoryThreeOldRuns`, `PreviousHelperNeverSeesARealCheckRecord`, the new `PreviousHelperNeverSeesASecurityOnlyRecord` and the hold grace test passed.
- Web: `tsc` clean, vitest all passed (13 new tests in `UpdateActions.security.test.tsx`), `npm run build` ok.
- Slice 8 real-apt library fixtures (`maintenance.test`): on bookworm the run hit the 24 minute test timeout on this Docker Desktop machine after 14 passes and the two expected skips, with no failure; the log was not a defect of the code. A rerun on trixie with a 110 minute limit was stopped by hand after 8 passes and no failure (about 30 minutes in); the slice 8 fixtures are therefore not proven on trixie on this machine and rely on CI. CI runs these in its existing step unchanged by the slice apart from the added worker binary.
- PostgreSQL tests: not run, no query changed. Installer fixtures: not run, `scripts/` unchanged.

## Notes for QA

- Probe: a host with a held or pinned member of a family; a refresh that fails halfway; a stop of the agent or `riot-maintenance` mid-install (check `dpkg --audit`, locks, `running.json`).
- The first run after `install.sh` is the first time root installs from its own plan: watch it on one host before the fleet.
- Not provable here: a real kernel package install, real network mirrors, an actual systemd stop at 35 min.
