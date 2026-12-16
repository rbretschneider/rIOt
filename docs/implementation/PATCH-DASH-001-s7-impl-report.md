# Implementation Report

Story ID: PATCH-DASH-001, slice 7 (Server rules)
Engineer: Senior Dev Agent
Stack: Go 1.24 (chi v5, pgx v5), PostgreSQL 16 for the P tests. No web change, so no web tests.

## Completed Components

| File | Action | Notes |
|---|---|---|
| `internal/models/os_update_params.go` | CREATE (not in ADD 4) | `CheckOSUpdateParams(params, serverOwned)`, mode list and constants; one function for server and agent |
| `internal/models/os_update_params_test.go` | CREATE | |
| `internal/server/handlers/os_update_auth.go` | MODIFY | Closed-set check; `exactTopLevelKeys` |
| `internal/server/handlers/commands.go` | MODIFY | Body read once; top-level keys checked for `os_update` only |
| `internal/server/handlers/fleet.go` | MODIFY | `bulkPatchMode`; 400 `invalid_request` |
| `internal/server/handlers/auto_update.go` | MODIFY | Cooldown by one SQL query; failure sends nothing |
| `internal/server/db/command_repo.go`, `interfaces.go` | MODIFY | Badge condition; `OSUpdateCooldownActive` |
| `internal/testutil/mocks.go` | MODIFY | Mock mirrors both queries |
| `internal/agent/commands.go` | MODIFY | Same closed set, as a precheck failure, before the platform check |
| Tests | CREATE | `internal/server/handlers/os_update_params_test.go`, `internal/agent/os_update_params_test.go`, `internal/server/db/command_repo_os_update_rules_pg_test.go` |
| `CHANGELOG.md`, `README.md` | MODIFY | Unreleased entries; two API table rows |

## Condition to test

| Condition / AC | Test | Env |
|---|---|---|
| C11, AC-068 server | `TestSendCommand_PD_AC068_ParamVariants` (19 bodies: `Mode`, `MODE`, `Packages`, numeric/null/unknown/empty mode, unknown keys, mode outside params, top-level keys) | G |
| C11, AC-068 agent | `TestAgentOSUpdate_PD_AC068_SameSetRefused`; `TestCheckOSUpdateParams_PD_AC068_ClosedSet`, `..._SameSetRefusedForTheAgent` | G |
| C21, SEC-019 | `TestBulkPatch_PD_AC068_ClosedBody` (17 bodies, 400 `invalid_request`, no command of any kind) | G |
| Callers keep working | `TestSendCommand_PD_AC068_TodaysCallersKeepWorking` (DeviceDetail bodies, SecurityScoreModal `security` and `full`, older client without mode or params, `confirm_host`); `TestBulkPatch_PD_AC068_TodaysCallersKeepWorking` (FleetOverview `{"mode":"full"}`, `{}`, `{"mode":""}`, security, repair); `TestCheckAutoPatch_PD_AC068_DispatchedParamsPassTheAgentCheck`; `TestCheckOSUpdateParams_PD_AC068_TodaysShapesPass` (what an older or current server sends to an agent) | G |
| Other actions untouched | `TestSendCommand_PD_AC068_ClosedSetIsScopedToOSUpdate` | G |
| C12 badge | `TestBadgeRun_PD_AC069_FailedFullSurvivesNewMode` (G in handlers via mock, P in db); `TestBadgeRun_PD_AC069_FullSecurityAndRepairStillReplaceEachOther` | G, P |
| C12 cooldown, nothing | `TestCooldown_PD_AC069_NothingDoesNotCount` (G and P): nothing_to_do, security_left_out, refused_, download_failed, cancelled, expired of new modes do not count; installed, installed_left_out, install_failed and every `full`/`security`/`repair` row count | G, P |
| C12 cooldown, 60 refused | `TestCooldown_PD_AC069_SixtyRefusedRowsDoNotHideFull` (P), `..._SixtyRefusedRowsDoNotHideFullInHandler` (G) | G, P |
| Cooldown window and scope | `TestCooldown_PD_AC069_WindowIsTheConfiguredCooldown`, `..._SelectsByDeviceActionAndTime`, `..._QueryFailureSendsNothing` | G, P |

## Test Run Output

Run with a throwaway `postgres:16-alpine` on 127.0.0.1:55441 (stopped afterwards).

```
go vet ./...                       (no output)
go test ./... (RIOT_TEST_PG_URL set)   31 packages ok, 0 failed
  new tests passing (incl. subtests): models 60, agent 17, handlers 84, db PD_AC069 20
  internal/server/db with PG: 110 passed; without PG: 89 skipped
go test ./internal/server/db/ -run "PD_AC069|LatestFinished" -v   all PASS
```

Before any change: `go build ./... && go test ./...` was green.

## Deviations from ADD

1. New file `internal/models/os_update_params.go` (+ test): not in ADD Section 4. One shared function keeps server and agent from drifting ("the agent applies the same rules"). `command_policy.go` was left alone because slice 6 edits it.
2. Not built, because no new mode exists: the second badge query ("newest finished new-mode run shown as an additional item"), `prepareParams` budget exclusion in `commands/service.go`, `planExtras`, the agent's reboot-decision rule. The SQL conditions for `security_only` and `selected` are in place and tested with rows inserted directly. These belong to slices 9 and 10.
3. `{"mode":""}` on the single-host route is refused (empty is not in the closed list); `bulk-patch` accepts it as `full`, as AD-008 says.
4. Top-level key check runs only for `os_update`, so other actions keep accepting extra keys.
5. The agent check runs before the "Linux only" check, so refusals are the same on every platform and testable on Windows.

## Notes for QA

- A request that worked before and is now 400: any `os_update` with an extra key, a case-variant key, `mode: ""`, or a top-level `mode`. Any `bulk-patch` body other than `{}` or a lone `mode`.
- A newer agent behind an older server refuses what the older server forwarded unchecked (same set).
- `security_left_out` is in the cooldown skip list although no mode produces it yet.
