# QA Report
**Story ID:** PATCH-DASH-001, slice 7 (Server rules)
**QA Engineer:** QA Agent
**Date:** 2026-12-15
**Verdict:** PASS WITH NOTES

---

## Test Run Summary
- `go vet ./...`: clean.
- `go test -count=1 ./...` with a throwaway PostgreSQL 16 (`RIOT_TEST_PG_URL` set): 31 packages ok, 0 failed. Counted with `-json` (tests and subtests): 6784 pass, 0 fail, 19 skipped (skips are not the PG tests).
- Flaky tests found: none (full suite run twice, same result).
- Coverage percentage: not measured.
- Web: no web file changed in this slice, web tests not run. The callers in `web/src` were read instead (below).

## AC Coverage Audit

| AC / condition | Status | Tests | Gap |
|---|---|---|---|
| AC-068 server (single host) | COVERED | `TestSendCommand_PD_AC068_ParamVariants`, QA `..._QA_EscapedAndDuplicateKeys`, `..._QA_AcceptedSpellingsStoreTheKnownKeys` | none after QA additions |
| AC-068 agent | COVERED | `TestAgentOSUpdate_PD_AC068_SameSetRefused`, `TestCheckOSUpdateParams_*` | none |
| AC-068 / C21 bulk-patch | COVERED | `TestBulkPatch_PD_AC068_ClosedBody`, QA `..._QA_JSONEdgeCases` | none |
| AC-069 badge | COVERED | `TestBadgeRun_PD_AC069_*` (G and P), QA `..._QA_LegacyParamsShapesAreFullRuns` | none |
| AC-069 cooldown | COVERED | `TestCooldown_PD_AC069_*` (G and P), QA `..._QA_LegacyRowsAndFutureTimestampsCount` | none |
| SEC-008, SEC-009, SEC-019, C11, C12, C21 | COVERED | as above | |

Each row was checked by mutation (below): breaking the rule makes a named test fail.

## Mutation results (each change made, tests run, change undone; tree clean afterwards)

| # | Mutation | Result | First tests that failed |
|---|---|---|---|
| M1 | server closed-set check in `applyManualOSUpdateAuth` disabled | KILLED | `TestSendCommand_PD_AC068_ParamVariants` |
| M2 | agent check in `handleOSUpdateWithRun` disabled | KILLED | `TestAgentOSUpdate_PD_AC068_SameSetRefused` |
| M3 | top-level key check (`exactTopLevelKeys`) disabled | KILLED | `TestSendCommand_PD_AC068_ParamVariants` |
| M4a | bulk body: extra keys allowed | KILLED | `TestBulkPatch_PD_AC068_ClosedBody` |
| M4b | bulk body: `null` body allowed | KILLED | `TestBulkPatch_PD_AC068_ClosedBody` |
| M4c | bulk body: mode list not checked | KILLED | `TestBulkPatch_PD_AC068_ClosedBody` |
| M4d | bulk body: non-string mode allowed | KILLED | `TestBulkPatch_PD_AC068_ClosedBody` |
| M4e | handler ignores the bulk refusal | KILLED | `TestBulkPatch_PD_AC068_ClosedBody` |
| M5 | badge filter (`NOT IN new modes`) removed | KILLED | `TestBadgeRun_PD_AC069_FailedFullSurvivesNewMode` |
| M6a | cooldown: mode condition removed | KILLED | `TestCooldown_PD_AC069_NothingDoesNotCount` |
| M6b | cooldown: cancelled/expired clause removed | KILLED | `TestCooldown_PD_AC069_NothingDoesNotCount` |
| M6c | cooldown: `refused_` clause removed | KILLED | `..._NothingDoesNotCount`, `..._SixtyRefusedRowsDoNotHideFull` |
| M6d | cooldown: `nothing_to_do` removed | KILLED | `..._NothingDoesNotCount` |
| M6e | cooldown: `security_left_out` removed | KILLED | `..._NothingDoesNotCount` |
| M6f | cooldown: `download_failed` removed | KILLED | `..._NothingDoesNotCount` |
| M6g | cooldown: time condition widened | KILLED | `..._SelectsByDeviceActionAndTime` and 3 more |
| M6h | cooldown: device condition removed | KILLED | `..._SelectsByDeviceActionAndTime` |
| M6i | cooldown: action condition removed | KILLED | `..._SelectsByDeviceActionAndTime` |
| M6j | handler sends on a cooldown query error | KILLED | `TestCooldown_PD_AC069_QueryFailureSendsNothing` |
| M8 | models: server-owned keys accepted from clients | KILLED | `TestCheckOSUpdateParams_PD_AC068_ClosedSet` |
| M9 | models: `packages` allowed with mode full | KILLED | `ParamVariants`, agent test, models tests |
| M10 | models: non-string mode check disabled | SURVIVED, equivalent | A non-string leaves `text` empty, and the empty string is refused as an unknown mode, so behaviour is identical. Not a test gap. |

Two first attempts at M1/M3/M9 did not compile (my sed quoting); they were redone and the compile failures are not counted as kills.

## Test Quality Findings
- The author's tests alone kill M1 to M9 (the QA tests add boundaries, they were not needed to kill these). Tests assert on the HTTP code, the `invalid_request` code and "no command row", not on internals.
- The G cooldown tests use a mock whose SQL-like logic is a second copy of the query. The P tests run the real query, so the pair is sound. The handler-level mock could drift from the SQL; the P tests are the guard.
- Pre-existing and out of scope: a `params` column holding a JSON array makes `scanCommands` fail for the whole badge query ("cannot unmarshal array"). The app never writes an array, so it is not reachable today.

## Adversarial Findings

### D1. `bulk-patch` request body is not bounded (Medium, non-blocking)

**Fixed after QA:** 4 KiB limit, `TestBulkPatch_PD_AC068_BodyIsBounded`.
- File: `internal/server/handlers/fleet.go`, `BulkPatchDevices` (line 307) calls `bulkPatchMode(r.Body)` (line 276), which decodes `r.Body` directly. There is no `http.MaxBytesReader` on this route, in the router (`internal/server/router.go:329`) or in the global middleware chain (`globalMiddleware`, `router.go:31`).
- Reproduce (probe, not committed): post a 64 MiB body `{"mode":"xxxx...x"}` straight to `h.BulkPatchDevices` with a counting reader. Result: 400, and 67,108,875 bytes were read and held in memory (`map[string]json.RawMessage`). The only bound is the server's `ReadTimeout` of 15 s (`server.go:332`) and the admin session.
- The pre-slice code also decoded unbounded, so this is not a regression, but ADD AD-008 makes this body "the widest effect" and the slice rewrote the reader. Correct: `r.Body = http.MaxBytesReader(w, r.Body, 4<<10)` before decoding (the longest valid body is a few dozen bytes).
- `SendCommand` is bounded: `internal/server/handlers/commands.go:37` (`http.MaxBytesReader(w, r.Body, 128<<10)`) runs before the `io.ReadAll` at line 45. QA test `"body over the 128 KiB cap"` confirms a 140 KB body gives 400 and no command.
- Not auth-reachable by anyone but an admin session (the route sits in the `adminAuth` group).

### D2. Data after the JSON object is ignored (Low, documentation only)

**Fixed after QA:** both routes answer 400 for text after the object. The QA case that pinned the old behaviour now expects the refusal.
- Both routes decode the first JSON value and ignore the rest. `{"mode":"full"}{"mode":"x"}` and `{}garbage` on `bulk-patch` are accepted and run as full, and the same on `SendCommand`. A client cannot gain anything by it (only the first object counts, and it is checked), but a typo after a valid `{}` would still patch the fleet. Suggest `decoder.More()` or a second `Decode` expecting `io.EOF` in both places if "closed body" is meant literally. QA test `"data after the object is never read"` pins today's behaviour.

### D3. Rows queued before the upgrade (Low)
- A command stored by the old server with `{"mode":""}` (the old single-host route accepted it as full) is now refused by the new agent as a precheck failure (`invalid os_update parameters`). Same for stored unknown or case-variant keys. Fail-closed: nothing is patched, the command ends failed and the operator retries. Disclosed by the author for the server route (deviation 3); the agent half and queued rows are the same effect.
- Queued rows with empty, null or missing mode are still treated as full by the badge and cooldown (QA PG test, 5 shapes including `null` params and `{"mode":""}`).

### Probed and found sound (tests written)
- Escaped keys (`mode`, `Mode`), duplicate keys (last wins in both the struct and the map decode, so the checked value equals the stored value), duplicate `params` (merged, so a typo in either is caught), `params: null` (means `{}`), nested objects/arrays/numbers/null bytes/SQL text in mode and keys, 60 KB keys and values, and case variants of top-level keys: all refused or stored correctly.
- Server-owned keys in other cases (`Extra_Updater_Budget`, `INCLUDE_REBOOT_CLASS`) are dropped silently, as the ADD says, and the stored params pass the agent check.
- Error bodies and the new logs carry no request text (QA tests for both routes; `CheckOSUpdateParams` messages name rules, never values; the cooldown log line has device id and error only).
- Cooldown vs the old behaviour: future timestamps still count; cooldown 0 ignores a same-instant run (strict `>` like `now.Sub(...) < 0`); every status of a full run counts, including cancelled and expired as before; a query error sends nothing and logs; the old "last 10 commands" window is gone, which is the intended fix.
- Other paths that create an `os_update`: only `SendCommand`, `BulkPatchDevices` and `checkAutoPatch` (via `commands.Service.Dispatch`). No requeue, retry, schedule table, MCP or API-key route, installer or agent path creates one (`reinstall_repo.go` and `self_update_repo.go` insert `agent_update` only; `maintenance.go` builds an agent-local payload with no params). `checkAutoPatch` sends `{"mode":"full"}` plus the server-owned `include_reboot_class` and passes the agent check (existing test). `Dispatch` itself has no parameter check, so the rules live at the HTTP edge; today all three callers are covered. A future caller of `Dispatch` would not be checked on the server (the agent still would).
- Web callers: `DeviceDetail` (`osUpdateParams`: mode full, optional `reboot_if_required`, `exclude_extra_updaters`), `SecurityScoreModal` (`security`, `full`), `FleetOverview` via `bulkPatchDevices` (`{"mode":"full"}`). All pass; covered by `..._TodaysCallersKeepWorking`. `sendCommand` adds only `action`, `params` and `confirm_host`.
- Mixed versions: old server with new agent works (agent accepts the server-owned keys). New server with old agent works (the server is stricter). The agent runs its check before the platform check, so refusals do not depend on the OS.

## Tests Added by QA

| File | Covers |
|---|---|
| `internal/server/handlers/os_update_params_qa_test.go` | AC-068 (single host: escapes, duplicates, nesting, long values, 128 KiB cap, no reflected text; bulk-patch: same edge cases) |
| `internal/server/db/command_repo_os_update_rules_qa_pg_test.go` | AC-069 (legacy params shapes for badge and cooldown, future timestamp, cooldown 0, every status, query failure) |

Committed locally as `[PATCH-DASH-001] test: QA edge cases ...`. Nothing pushed.

## Deviations from ADD
1. New file `internal/models/os_update_params.go` (disclosed; reasonable).
2. The second badge query, `prepareParams` budget exclusion, `planExtras` and the agent reboot rule are not built because no new mode exists yet (disclosed; slices 9 and 10). AC-069's "failed Patch everything still shown" is met by the filter; the "additional item" part is not yet testable.
3. `{"mode":""}` on the single-host route is refused; the ADD does not list it as refused, but empty is not in the closed list (disclosed).
4. ADD says a body "without `mode` means `full` only if it is `{}`": met.

## Deviations from FRD
None found.

## Verdict Rationale
PASS WITH NOTES. Every AC is covered by tests that fail when the rule is removed (21 of 22 mutations killed, the survivor is equivalent). All tests are green and no bypass of the rules was found on any creation path. D1 (unbounded `bulk-patch` body) is a real defect on an admin-only route and was already present; it should be fixed before or with the next slice, but it does not let a request start a patch run. D2 and D3 are low.

## Could not be tested
- No live host, no real agent binary, no real apt: agent behaviour was tested through `handleOSUpdateWithRun` with a stub runner on Windows; the Linux-only parts of the agent run were not exercised.
- Web tests and the built dashboard were not run (no web change); the web callers were read, not executed.
- No concurrency test of two rapid bulk-patch requests against the real database (the per-host conflict check is older code and untouched here).
- Real upgrade with a populated database was simulated by inserting legacy rows, not by running the old binary.
