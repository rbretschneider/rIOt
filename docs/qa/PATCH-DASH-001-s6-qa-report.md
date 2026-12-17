# QA Report
**Story ID:** PATCH-DASH-001, slice 6 "Check now" (PR 63, branch `feat/patch-dash-s6-check-now`, commit ef934ad)
**QA Engineer:** QA Agent
**Date:** 2026-12-16
**Verdict:** FAIL

---

## Verdict in two sentences

Measured against the FRD and ADD as they stand now (amended 2026-12-16, commit c14ea50 on the docs branch, made after the last implementation commit), slice 6 is behind the spec in four places (QA6-D1 to D4) and has one crash (QA6-D5). Measured against the text the slice was built from, it is sound: every test is green, every AC has a test that would fail if it broke, and the gaps that remain are test gaps, for which QA wrote the missing tests.

The FRD amendment matters for the question about FR-046. The old FR-046 said a refused Check does not count towards the 10 minutes. The amended FR-046 and DR-13 say the opposite: the server counts a Check the agent or root refused, and only a cancelled, expired or server-refused one does not. The implementation counts the agent-refused Check, so it matches the amended text on that point. What it gets wrong is the other half of the same amendment: the server counts from the creation of the command and not from its end (QA6-D1).

## Test Run Summary

| Run | Result |
|---|---|
| Windows, `go test -count=1 ./...` | PASS, 32 packages ok, none failed |
| Linux amd64 `-race`, root: `internal/maintenance`, `cmd/riot-maintenance`, `cmd/riot-agent-apply` | PASS (153 s, 10 s, 2 s) |
| Linux amd64 `-race`, root: `internal/agent` | PASS (887 s) |
| Linux amd64 `-race`, uid 1000: the same four packages | PASS (maintenance 50 s, cmd 1 s, apply 22 s, agent 591 s) |
| Web: `tsc --noEmit`, `npm run test:run`, `npm run build` | PASS, 150 files, 2666 tests; build only warns about chunk size |
| Installer fixtures, debian bookworm-slim (mawk, awk switched with update-alternatives) | PASS, 108 tests OK |
| Installer fixtures, debian trixie-slim (mawk) | PASS, 108 tests OK |
| Real apt list-age fixtures (`TestApt_`, cmd package), bookworm and trixie | PASS, includes 5 QA fixtures on each |
| Real apt plan library fixtures (`TestApt_`, maintenance package), bookworm | PASS (the two expected skips for apt 2.6, 44 minutes) |
| Real apt plan library fixtures, trixie | NOT RUN (stopped on purpose after 24 s to save time; slice 8 code, which this change does not edit) |
| Apt recovery and no-removal fixture script | PASS |
| Previous helper step of `ci.yml`, real helper built from tag v2.90.0, bookworm | PASS: `FullHistoryThreeOldRuns`, `PreviousHelperNeverSeesARealCheckRecord`, `RunHoldCommandUsesTheShortGrace` |
| PostgreSQL 16 on tmpfs, `-tags=integration ./internal/server/db ./internal/server/partition ./internal/server/storage` | PASS |
| PR CI (`gh pr checks 63`, read once at the end) | lint, test-go, test-go-integration, test-maintenance-boundary, test-web all pass. No Docker Hub refusal. |

Flaky tests: none seen in one run of each. The race run on Windows was not done (needs CGO); Linux `-race` covers it.

Not run: the production `riot-agent` was never executed; no live host, no ssh. Trixie plan library fixtures (above). Fixtures with a real full disk (see QA6-N3): only a soft file size limit was tried.

## AC Coverage Audit

"Mutation" means a one-line change to the implementation, run against the developer's tests. A test is counted only if such a change breaks it.

| AC | Status | Tests that prove it | Gap, and what QA added |
|---|---|---|---|
| AC-025 (Check now sent at once, no dialog; the dialog for the three patch actions is slice 9) | COVERED | `UpdateActions.test.tsx` AC-025 block | Busy click while sending survived one mutant (`W03`, probably equivalent: the button is disabled by its own pending state). QA added a double click test. |
| AC-026 (refusals R1 to R8, no command; unauthenticated and cross-origin) | COVERED | `handlers/patch_actions_test.go`, `availability_test.go`, `UpdateActions.test.tsx` AC-026, `router_origin_test.go` (no new route, so the generic walk applies) | Server fault paths failed open under mutation (V20, V21): a fault reading the facts did not refuse. QA added tests; both mutants now die. The HTML escaping of a refusal that comes back from the command endpoint was untested (W14); QA added it. Texts for R1 and R3 were pinned by no test (W20, W21); QA added them. |
| AC-038 (lists refreshed, nothing else changes) | COVERED | `plan_worker_test.go`, `main_plan_linux_test.go`, `patch_actions_test.go`, lifecycle tests | There was no test against real apt for Check now. QA added `TestApt_PD_AC038_QA6_CheckNowRefreshesAndChangesNothingElse` (real apt on bookworm and trixie: the package set, holds and marks are the same before and after). The record parser and validator for version 3 had no direct test (15 surviving mutants); QA added `planproto_qa6_test.go`. |
| AC-039 (R1; two limits of 10 minutes) | PARTIAL, see QA6-D1 | `availability_test.go`, `handlers/patch_actions_test.go`, PG `WindowEdge`, `planstore_linux_test.go`, `plan_worker_test.go` | The tests pin the creation-time rule, which the amended spec replaces. The PG test cannot tell "from the end" from "from the creation". The status filter (cancelled, expired do not count) survived a mutant in PG (`sql-no-status-filter`). QA added PG tests for both. |
| AC-040 (one unreachable repository: failure, list age kept) | COVERED | `plan_worker_test.go` with fakes; Docker fixtures from QA | The developer had fakes only. QA added `TestApt_PD_AC040_QA6_...UnreachableRepository...` (4 cases) and a lock-held case, both on real apt, both green. |
| AC-041 (statement where automatic patching is on) | PARTIAL | `UpdateActions.test.tsx` AC-041 | The test checks the first sentence only; the second (`W19`) can change without a failure. Low. |
| AC-051 (no second run after redelivery or restart) | COVERED | `patch_actions_lifecycle_test.go`, `command_lifecycle_test.go` | QA added the restart after the result was queued case. |
| AC-052 (every old/new pairing) | COVERED | `patch_actions_data_test.go`, `rollback_linux_test.go`, installer fixtures, previous helper run | Verified with the real v2.90.0 helper. Old agent with new helper works (the capabilities parser accepts 1..9). |
| AC-053 (sudo rules identical) | COVERED | `scripts/test_install_maintenance.py`, `safety_ex7_test.go` | 108 tests on bookworm and trixie. |
| AC-055 (Check records never take room from patch records) | COVERED | `planstore_linux_test.go` (`ManyChecksNeverTakeRoomFromPatchRecords`), `rotate_linux_test.go` | The two kinds live in separate directories, so this is true by construction; rotation mutants all die (see below). |
| AC-065 (run limit, every start counts, refused included) | COVERED | `runlimit_test.go`, `main_start_linux_test.go`, `patch_actions_test.go` | The agent's "minutes to wait" rounding (`A11`) and the wait for more starts than the limit (`H61`, `H63`) were unpinned. QA added tests; the helper ones die now, `A11` still survives (low, text only). |
| AC-070 (budgets and deadline) | COVERED | `plan_worker_test.go` | Two mutants survived: the 6-minute budget and the deadline were not asserted (`H45`). QA added a deadline test. |
| AC-071 (previous helper) | COVERED | `rollback_linux_test.go` | Run with the real v2.90.0 helper: green. |
| AC-078 (damage in the new directory never stops the old modes; the new actions refuse) | PARTIAL, see QA6-D5 | `planstore_linux_test.go`, `plan_worker_test.go`, `main_plan_linux_test.go` | A short file name panics the helper. QA added the failing test. |
| AC-079 (holds first; an interrupted Check blocks nothing) | COVERED | `main_start_linux_test.go`, `patch_actions_lifecycle_test.go` | Added restart cases (unit still running, another command's `running.json`). |
| AC-081 (run limit setting, installer) | COVERED | `runlimit_*_test.go`, installer fixtures | Not changed by this slice except the new directory. |
| SEC-005, SEC-018 (new directory is private; old modes read it only to count) | COVERED | `rollback_linux_test.go`, `planstore_linux_test.go`, previous helper run | All 29 Linux store mutants die. |
| SEC-024, C26 (an unfinished Check blocks nothing) | COVERED | `main_start_linux_test.go`, `patch_actions_lifecycle_test.go` | |
| C20 (damage never stops the old modes) | COVERED | `TestPlanStore_PD_AC078_DamageNeverStopsExistingModes` | |
| Amended: S6-02, S6-03, S6-04, S6-06, S6-08 (ADD, "Code review of slice 6") | MISSING (not built) | none | See QA6-D1 to D5. |

## Defects

Severity is judged against the current FRD and ADD. Each is reproduced by a test left in the QA scratch copy.

### QA6-D1: the server counts the 10 minutes from the creation of the Check, not from its end (High against the amended spec)
- **Spec:** FR-046 and DR-13 (amended 2026-12-16), ADD AD-007 table, ADD S6-04: the server counts a finished Check from `finished_at`, an unfinished one as ending now, and reads rows from the last 70 minutes. An attempt the agent or root refused counts; a cancelled or expired one does not.
- **Actual:** `RecentUpdateCommands` (`internal/server/db/command_repo.go`) reads `created_at > now - 10 minutes` and the newest such row. The agent-refused part matches the spec. The "from the end" part does not exist.
- **Reproduction:** a Check created 12 minutes ago that ended 2 minutes ago is not in the answer, so the page offers Check now. QA test `TestRecentUpdateCommands_PD_AC039_QA6_AFinishedCheckCountsFromItsEnd` (PostgreSQL) fails with "does not contain dev-1".
- **What the owner sees:** after a Check that waited in the queue or ran long, the button is offered while root's own window is still open. Root refuses with "Checked recently. Try again in N minutes." The owner got a Failed Check, and the attempt counted towards the run limit of the host (12 an hour by default, 6 while the setting is faulty). The ADD states this case as the reason for the amendment.
- **Expected:** the SQL reads `COALESCE(finished_at, updated_at)` for finished rows, treats an unfinished one as now, and looks back 70 minutes. The existing PG test `WindowEdge`, the handler tests and the mock encode the creation rule and need rewriting with it.
- **About the old wording (what the brief for this QA quoted):** with the old FR-046, counting an attempt the agent refused was a deviation: after R1, R3, R4 or R18 the page said "Checked recently" for up to 10 minutes though nothing was checked. The amended spec accepts that on purpose, because the server must not rest its limit on a step the agent reports. QA reversed its own red probe to match; the old probe is no longer a defect.

### QA6-D2: an unanswered capability question is kept for 10 minutes and reads as "helper too old" (Medium against the amended spec)
- **Spec:** ADD S6-02: no answer (5 second limit, signal, cancelled caller, any other start error) is never cached; the last real answer for the same file signature is used; with no earlier answer Check now asks once more and, still without an answer, refuses with step `precheck` and "The maintenance helper did not answer in time. Nothing was refreshed. Try again later."
- **Actual:** `helperCapabilities` (`internal/agent/extra_updaters.go`) keeps every failure except one cut by a cancelled context for `extraFactsTTL`. `executeCheckNow` turns "no answer" into R3 "The maintenance helper on this host is too old. Re-run install.sh as root on this host." The developer's test `RefusalsInTheDesignedOrder` pins that behaviour (a generic error gives R3).
- **Reproduction:** `TestCheckNow_PD_AC026_QA6_ANoAnswerFromTheHelperIsNeverKept`: a first question times out, a second would work; the first run and the run one minute later both refuse with `refused_helper_too_old`.
- **What the owner sees:** after one slow helper start, for up to ten minutes the page says the helper is too old and tells the owner to re-run the installer, which is wrong, and the report lists no `patch_actions`.

### QA6-D3: the observer reports a result when the agent stops (Medium against the amended spec)
- **Spec:** ADD S6-03: if the agent's own context has ended, `observeCheck` returns `Detached`; marker and host key stay; no result is sent; after the restart the record is found. The 9-minute limit still gives `refresh_failed` with reason `timeout`.
- **Actual:** `observeCheck` (`internal/agent/patch_actions.go`) says in its own comment that it never detaches; on a stopping agent it returns an error result with reason `shutdown` and step `refresh_failed`.
- **Reproduction:** `TestCheckNow_PD_AC038_QA6_AStoppingAgentDetachesAndSendsNoResult` fails: got status error, reason shutdown.
- **Effect:** a check that root completes during an agent update or restart is reported as failed, though lists were refreshed.

### QA6-D4: the agent does not check the records directory before it writes the request (Medium against the amended spec)
- **Spec:** ADD S6-06: one read-only function checks the directory (owner root, group of `riot`, mode exactly 0750, at most 256 names, each a valid record) and Check now calls it before it writes the request. Missing gives R3. Unsafe or damaged gives step `precheck`, "The records directory of the new actions needs review by root. Run riot-agent doctor."
- **Actual:** the function does not exist in `maintenance`; `doctor_plan.go` only reports the record count; `executeCheckNow` never looks at the directory.
- **Effect (QA ran it in the fixture tests):** when root refuses before it writes a record (directory missing after a helper update without the installer, directory unusable, run limit the agent could not read), the agent waits about ten polls and then reports `refresh_failed`, "maintenance service ended without a validated terminal result; nothing was installed; inspect the root journal". The implementation report's version table claims "refused with the helper's own message"; that is not so for this case. No test covers it.

### QA6-D5: a short file name in the records directory crashes the helper (Low)
- **Where:** `PlanStore.readHistory` (`internal/maintenance/planstore_linux.go`) computes `name[:len(name)-len(".json")]` before it checks the length of the name. ADD S6-08 names this and asks for `strings.TrimSuffix`.
- **Reproduction:** `TestPlanStore_PD_AC078_QA6_ShortFileNamesRefuseAndNeverPanic`, as root in Docker: a valid root-owned 0640 record in a file named `a`, `abcd` or `.jso` gives `slice bounds out of range [:-4]` and a panic of the helper in `Begin` and in `CheckStarts`. `.json` and `x.json` refuse correctly.
- **Effect:** only the new actions are affected (the old modes do not open this directory) and only root can plant such a file, so the harm is a failed unit instead of the refusal line that names the file. Fail-closed, but ugly and against AC-078 ("refuse").

### Notes (not defects)

- **QA6-N1, the agent-side `refused_` step.** The page text "Checked recently" can follow a Check that the agent refused for another reason. It is the amended design. Dashboard words for this are slice 9 territory (FR-031 asks for a "Refused" outcome word; the result shows the Failed badge and the message).
- **QA6-N2, a server clock stepped back.** The server window has no upper bound: a Check dated 1 hour ahead of the server clock blocks for 70 minutes, one dated a year ahead for a year (`TestComputeActions_PD_AC039_QA6_ACheckStartedFarAheadOfTheClockDoesNotBlockForHours` fails). Root bounds this on its side. A clock that jumps by hours is rare; the amended design (a finished row counts from `finished_at`) has the same property, so a cap of 10 minutes ahead is worth adding while D1 is fixed.
- **QA6-N3, another program holds the apt lists lock.** Real apt fixture: the refresh fails in 0.5 s, the result reads "Failed: the package lists could not be refreshed. Nothing was installed.", apt's own line "Could not get lock ... held by process" is in the output, and the list age is kept. Acceptable; the FRD has no separate R6 text for Check.
- **QA6-N4, disk full.** With a soft file size limit, the start and the end of a Check both end with a clear error and no package change. A real full disk was not tried.
- **QA6-N5, the old helper with the new agent** gives R3 (verified in tests and with the real v2.90.0 helper). **The new helper with an old agent** works. A damaged `running.json` blocks reboot, shutdown, agent update and Check, not the patch modes, and clears after a later old-mode run; this matches the ADD.

## Mutation testing

Method: one change at a time in a copy, the test command of the layer, the file restored after each run; the copy was diffed against the original after every batch. Mutants that did not build are not counted.

| Layer | Mutants | Killed by the developer's tests | Survived | Killed after QA's tests |
|---|---|---|---|---|
| Server (`ComputeActions`, `SendCommand`, events, window) | 38 | 33 | 5 | 4 (V20, V21, V27, V28); V31 stays (the events label, cosmetic) |
| PostgreSQL window SQL | 5 | 4 | 1 (status filter) | 1 (new PG test) |
| Helper, Windows-visible (request, record, worker) | 64 (5 did not build) | 26 | 33 | 23 more die with QA's tests; 10 remain |
| Helper, Linux only (store, rotation, start order, capabilities, production wiring; run in Docker as root) | 36 (6 did not build) | 30 | 0 | none left |
| Agent | 48 (2 invalid) | 31 | 15 | 0 die; all 14 re-tried still survive |
| Dashboard | 28 | 14 | 14 | 5 more die (W12, W14, W16, W20, W21); 9 remain (W03, W10, W19, W22 to W26, W28) |

Surviving mutants and the judgement of each:

- **Helper, parser and validator** (null, exactly three fields, size, UTF-8, `ParseInbox` version 4 routing, `Terminal` without a finish time, duplicate and unknown keys and trailing data in a record, the 6-minute budget guard, quiet output limit): the developer had no direct test of the version 3 parser, the record validator or the record reader. QA wrote them. Ten still survive (null, three fields, size, UTF-8, version 4 routing, `Terminal` without a finish time, trailing data in a record, the mode guard in `Run`, the 6-minute budget, the 24 KiB quiet output size). Eight sit behind a second check (the UUID, the mode string, `Validate`, or the 5-minute refresh limit that is shorter than the budget), so behaviour does not change; they are defence in depth. Two are small real gaps: no test pins the 24 KiB figure, and no test sends a record with data after the object through the file reader.
- **Agent:** `A07` (R18 checked before R1: the order of two refusals), `A11` (round down the wait in minutes), `A15` (hold barrier skipped for Check), `A16` (error writing the request ignored), `A20`, `A22`, `A29` to `A33` (recovery: result already queued, lock, telemetry, start time), `A37`, `A38` (lifecycle marker), `A41`, `A45`. Real but low gaps. `A15` and `A16` are the two worth a test: a Check that starts while a hold operation runs, and a write error that must end the command.
- **Dashboard:** `W24` (the button is on the device page) is covered by no test of the device page; it is a real gap of a small kind, worth one line in `DeviceDetail` tests. `W10`, `W22`, `W23`, `W25`, `W26`, `W28` are small (invalidate on error, retry-after from the client, label text, key per command, activity link, invalidate after the end).
- **Server:** see the audit; V31 (label in the events text) is cosmetic.

## Edge cases asked for

| Case | Result |
|---|---|
| Agent restart in each phase of a check | Before the request: nothing recorded, the command is redelivered and runs once. After the request, unit running: the record is observed and reported once. Unit idle, no record: after ten polls reported as `refresh_failed` (restarted). Result already queued: not reported twice. Tested (QA probes). The amended S6-03 (agent stop) is not built, QA6-D3. |
| Damaged, missing or foreign files in the records directory while a patch run starts | The patch modes never open it (the old helper from v2.90.0 ran three runs; the new one runs the old modes with the directory damaged). The new actions refuse and name the file, except for a short file name, which panics (QA6-D5). |
| 35 checks, then a patch run | 29 records at most, 8 MiB at most, separate directory; the patch run is not refused for room. |
| Clock jump either way | Root: both sides of the window at 9:59 and 10:00; a start three hours ahead is ignored. Server: see QA6-N2. |
| Apt lock held by another process | See QA6-N3. |
| One unreachable repository among several | Fails, names the repository in the output, keeps the list age (real apt, both releases). |
| Output cut or very long | Ten MiB, NUL, invalid UTF-8, multi-byte cut at the limit: the record stays valid and within 24 KiB; the list-age note survives the cut. |
| Disk full | QA6-N4. |
| Old agent with new server and the reverse; old helper with new agent | Old agent: no `patch_actions` key, the server refuses with "the agent must be updated". New agent and old helper: R3. |

## Tests Added by QA (left in the QA scratch copy; none is in the worktree)

Naming follows the repository (`Test<Subject>_PD_AC<nnn>_QA6_<Behaviour>`), each carries an "Added by QA Engineer" or "Covers AC-nnn" comment. They should be adopted into the repository by senior-dev.

| File (repository-relative name) | Tests | Covers | State on this commit |
|---|---|---|---|
| `internal/maintenance/planproto_qa6_test.go` | request parser, inbox routing, record validator, record parser, class and limits, budgets | AC-043 style closed request, AC-038, AC-078, AC-081, AC-070 | green |
| `internal/maintenance/plan_worker_qa6_test.go` | hostile output, list-age note, no command when `Begin` fails, clock steps, allow list, refresh deadline, phase saved first, archive fault, run limit wait, newest start | AC-038, AC-039, AC-040, AC-065, AC-070, AC-078 | green |
| `internal/maintenance/planstore_qa6_linux_test.go` | short file names | AC-078 | RED (D5), root only |
| `cmd/riot-maintenance/plan_check_fixture_qa6_linux_test.go` (tag `aptfixture`) | real apt: refresh changes nothing else; unreachable repository (4 cases); root refuses a second check; lock held; disk full | AC-038, AC-039, AC-040, AC-078 | green on bookworm and trixie |
| `internal/agent/patch_actions_qa6_test.go` | restart cases (unit running, foreign `running.json`, result already queued), run limit boundary | AC-038, AC-051, AC-065, AC-079 | green |
| same file | `ANoAnswerFromTheHelperIsNeverKept`, `AStoppingAgentDetachesAndSendsNoResult` | AC-026, AC-038 (amended S6-02, S6-03) | RED (D2, D3) |
| `internal/server/handlers/patch_actions_qa6_test.go` | an agent-refused check still limits the next; other hosts and patch runs do not; failed and timed out count; a read fault refuses and creates nothing | AC-039, NFR-003 | green |
| `internal/server/updatesview/availability_qa6_test.go` | report without body or time is no report; boundary and words | AC-026, AC-039 | green, plus one RED (N2) |
| `internal/server/db/command_repo_qa6_pg_test.go` | counts from the end; agent-refused counts, cancelled does not | AC-039 | one RED (D1), one green |
| `web/src/components/updates/UpdateActions.qa6.test.tsx` | HTML escaping of the refusal, words of every host refusal, double click, the button returns, result text of a refused command | AC-025, AC-026 | green |

Red tests are meant to fail until the defect is fixed; they are deliberate.

## Deviations from the ADD (as amended)

D1 to D4 and D5 above, and these two small ones: the table row "Check now: a list failed, or the run ended without a usable result gives `refresh_failed`" is met (the step is right) but the message for the case where root refused before it wrote a record is not the root's own text (see D4); `RefusalsInTheDesignedOrder` pins a generic start error as R3, which the amended S6-02 turns into `precheck`.

## Deviations from the FRD (as amended)

FR-046 (D1). Nothing else; FR-044, FR-045, FR-047, FR-048, FR-054, FR-055, FR-059, FR-064, FR-065 and FR-066 are met and tested.

## Changes to existing tests that QA judged

| Test | Change | Judgement |
|---|---|---|
| `fleet_updates_test.go` (window, refused or cancelled) and the PG window test and the mock | refused counts now | Matches the amended FR-046 on refusal; encodes the creation rule that D1 replaces. Both need rewriting with D1. |
| `patch_actions_data_test.go`, `patch_actions_qa_test.go` | the table announces `check`; a failure from a cancelled context is not cached | Legitimate (the second is a first part of S6-02). |
| `command_policy_test.go` (4 to 5 actions), `safety_ex7_test.go` (new sudo call site, same fixed unit), `main_start_linux_test.go` (inbox wrapper), `plan_unwired*` (capabilities `1,2,3`) | | Legitimate. |
| `rollback_linux_test.go` | set-up moved into `rollbackFixture` | Faithful. |
| `scripts/test_install_maintenance.py` `setUp` | `is_dir()` | Legitimate. |

## Verdict Rationale

**FAIL**, for one reason: the contract changed after the code, and the code does not meet the changed contract. The amendment commit says "All of this is built in slice 6". Five items are open: the window from the end (D1), the capability question (D2), the detached observer (D3), the records directory check (D4) and the short name panic (D5).

If the owner decides that the amendment belongs to a follow-up, then against the previous text the slice would be PASS WITH NOTES: no failing tests, every AC covered by a test that dies when the behaviour breaks (after the tests QA added), the Linux, installer, previous-helper, PostgreSQL and CI runs all green, and the notes being N1 to N5 and the surviving mutants.

## Action Required

1. **D1**: in `internal/server/db/command_repo.go` `RecentUpdateCommands`, read rows created in the last 70 minutes that are not cancelled or expired, return the newest `COALESCE(finished_at, updated_at)` of the finished ones and whether an unfinished one exists; set `LastCheckAt` to the request's now for an unfinished one; update the mock in `internal/testutil/mocks.go` the same way. Replace the creation-time PG test with `QA6_AFinishedCheckCountsFromItsEnd`, and keep the rule that cancelled and expired rows do not count. Consider a cap for a row dated in the future (N2).
2. **D2**: build ADD S6-02 in `internal/agent/extra_updaters.go` and `patch_actions.go`: no cache for "no answer", fall back to the last answer for the same signature, `precheck` with the given sentence, one retry for a command, a 60 second pause for reports; change `RefusalsInTheDesignedOrder` for a generic error. Adopt `ANoAnswerFromTheHelperIsNeverKept`.
3. **D3**: build ADD S6-03: `observeCheck` returns `Detached` when the agent's own context ended; keep marker and key; recovery unlocks only when the result is not `Detached`. Adopt `AStoppingAgentDetachesAndSendsNoResult`.
4. **D4**: build ADD S6-06: the exported read-only check of the records directory in `maintenance`, called by Check now before the request, with R3 and `precheck` texts, and used by `doctor`. One test for each fault in the ADD list.
5. **D5**: in `planstore_linux.go` `readHistory`, build the ID with `strings.TrimSuffix(name, ".json")` as ADD S6-08 says. Adopt `ShortFileNamesRefuseAndNeverPanic`.
6. Adopt the green QA tests listed above (the real apt fixtures included, they need the `aptfixture` tag and the CI step that already runs `TestApt_`), and add the two small agent tests for `A15` (hold barrier) and `A16` (write error).
7. After 1 to 5, QA re-runs the full set: Windows, Linux root and uid 1000 with `-race`, the installer fixtures, the previous helper step, PostgreSQL, and the mutants listed here.


---

## Second round (commit de61c5e, judged against the amended ADD 12.4, AD-007, AD-008 and FR-046)

**Verdict: PASS WITH NOTES.** D1 to D5 are closed. Nothing new blocks the merge. The notes are small test gaps and one vacuous test (QA7-N1).

### State of each defect

| Defect | State | Evidence |
|---|---|---|
| QA6-D1 (window from the end) | CLOSED | `RecentUpdateCommands(ctx, now)` reads rows of the last 70 minutes, counts a finished check from `COALESCE(finished_at, updated_at)`, an unfinished one (queued, dispatched, running) as ending now; cancelled and expired do not count; agent-refused attempts count. QA's fresh inputs pass: a check queued 25 minutes and ended 3 minutes ago gives 429 and "7 minutes"; exactly 10:00 after the end is accepted; three unfinished statuses block the page for the whole 10 minutes; an old finished check beside a running one gives "now"; the newest end wins; a finished check 12 minutes old that ended 2 minutes ago counts (real PostgreSQL). Server clock set back by an hour: the end lies an hour ahead, is ignored, the endpoint accepts. Cap exactly 10 minutes (9:59 ahead blocks "20 minutes", 10:00 ahead does not). |
| QA6-D2 (capability answer cached) | CLOSED | Only a real answer is kept (printed text, exited by itself, provably absent). Timeout, signal, cancelled caller and other start errors are not kept; the last real answer for the same signature is used; no answer gives `precheck` with the ADD sentence; reports pause 60 s, a command may always ask. Real `exec.ExitError` cases on Linux. |
| QA6-D3 (observer detaches) | CLOSED | A stop or cancel, also during the unit start, returns Detached (marker and host key stay, no result); a deadline is `refresh_failed` with reason `timeout`; recovery looks a second time when the unit is idle and a second stop keeps the marker. |
| QA6-D4 (directory check) | CLOSED | `InspectPlanDirectory` exists (read-only, the helper's own tests), Check now calls it before the request (Missing gives R3, Unsafe gives the precheck sentence, unreadable and in use leave it to root), `doctor` prints each state with the "not affected" sentence. |
| QA6-D5 (short names) | CLOSED | `TrimSuffix` and one shared `checkPlanEntry` for the store and the inspector. The adopted test passes as root in Docker. |
| QA6-N2 (clock back) | CLOSED | See D1. |

### Adopted tests and changed expectations

- All QA probes were adopted without a weakened assertion (diffed line by line; only names and the helper ID constant changed). The updatesview, handler, helper and agent ones are identical in substance.
- **QA7-N1 (Low, test quality): the adopted D1 database test is vacuous.** `TestRecentUpdateCommands_PD_AC039_AFinishedCheckCountsFromItsEnd` inserts the status `"success"`, a typo that came from QA's own probe; the system status is `"succeeded"`. The row reads as unfinished, ends now and the test passes without reading `finished_at`. The behaviour is covered by `StatusAndEnd` (timed out, failed), and the same scenario with the real status passes (`QA6R2_AFinishedCheckCountsFromItsEndRealStatus`), but the adopted test should use `"succeeded"`.
- The deleted probe (`UnitEndsWithoutRecordIsNotLabelledAsAFailedRefresh`) was a skipped note, and QA's own first report already called it superseded by the amended AD-008 table. Fair.
- The four changed expectations: `TheObserverNeverDetaches` to `DetachesOnlyWhenTheAgentStops` (the ADD reversed the rule): right. "R3 unreadable helper" now uses a provably absent helper (a generic start error is `precheck` by S6-02): right. The capabilities call count 2 to 1 (one shared function): right, and `TenReportsInSixtySecondsAskOnce` pins it. Doctor texts and the window edge test replaced because the rule changed: right; the 70-minute edge is tested on both sides.

### Mutants of the changed lines (copy; restored and diffed after each batch)

| Area | Mutants | Killed | Survived |
|---|---|---|---|
| Server window (future cap both edges, window edge, handlers' clock, mock) | 7 | 3 | 4: R01, R03 (cap edges) and R06 (the page's clock) die with QA tests; R07 (mock only) stays |
| Capability cache and report pause (Windows) | 17 | 13 | 4: R12 (a signal counted as an answer; dies on Linux, see below) and R26 (a command inside the pause; dies with a QA test); R18 (pause not cleared after an answer) and R23 (extra facts keep a caps copy) change nothing a user can see |
| Capability answer classes (Linux, real `exec`) | 5 | 4 | 1 (M50: an absent-looking error while the caller is cancelled; cannot be produced in practice) |
| Detach, recovery, precheck, doctor text (Windows) | 20 | 20 | 0 (3 had to be rebuilt first) |
| Plan directory inspector and shared entry check (Linux root) | 14 (2 did not build) | 8 | 6: M61 and M72 (a permission error read as unreadable instead of unsafe), M62 (no second pass), M65, M66 (redundant guards behind `name != id+".json"` and the ID match), M70 (parse error not checked, caught by the next check) |
| PostgreSQL window SQL | 12 | 10 | 2 (dropping the `FILTER` clause changes nothing visible; `bool_or` to `bool_and` died with a QA test) |
| Dashboard: W03, W10, W19, W22 to W26, W28 | 9 | 5 | 4 (W03 equivalent: the button disables itself; W19 second sentence of the note; W23 label text is not pinned by the label test; W25 key per command). W24 (button on the device page) and W10, W22, W26, W28 now die. |
| Repeats: A15, A16 | 2 | 2 | 0 |

A07 (R18 before R1) and A11 (round the wait down) survived the developer's tests. Both matter, in a small way. A07 decides which sentence the owner reads when two things are wrong at once; A11 would print "1 minute" for 1:30 left, a message that is too short and invites a retry that root refuses. QA wrote tests for both and both mutants die. The developer should adopt them.

### New findings

- **QA7-N1** above (vacuous adopted test, Low).
- **QA7-N2 (Low, test gap):** no test runs `InspectPlanDirectory` as the agent's own non-root account, so M61, M72 (permission errors) and M62 (the second pass for a file that vanishes) are untested. The production agent is not root, so this is its main path.
- **QA7-N3 (Low):** a file the agent cannot read inside a readable directory is reported as unsafe ("needs review by root") and blocks Check now, where the ADD says "not readable for the agent: root decides". Reading it as unreadable would match the ADD. Not reproduced on a real host.
- Nothing else new. gofmt is clean on every changed Go file; `go vet` is clean.

### End to end, by reasoning and tests

- **Agent stopped during a check, restarted, result late:** Detached keeps marker and key, sends nothing; after the restart the finished record is found (or found on the second look), the result is reported once and the key is released. A record that appears between the two looks is found. A second stop keeps the marker. Mutants of each step die.
- **Check queued 25 minutes, then the next:** the server counts from the end, so it blocks at least until root's own window (counted from the start, earlier) has passed; QA's test at 3 minutes after the end gives 7 minutes, at 10:00 it is accepted.
- **Helper slow once, then healthy:** the first command gets `precheck` ("did not answer in time"), nothing is cached, the next command asks again and runs, also inside the 60 s pause (QA test).
- **Server clock back by an hour:** the page and the endpoint accept; root decides.

### Runs on de61c5e

| Run | Result |
|---|---|
| Windows `go test -count=1 ./...` | PASS, 32 packages |
| Linux amd64 `-race` as root: `internal/maintenance`, `cmd/riot-maintenance` | PASS (137 s, 11 s) |
| Linux amd64 `-race` as root: `internal/agent` | PASS (942 s) |
| Linux amd64 `-race` as uid 1000: the same | PASS (19 s, 1 s, 736 s) |
| PostgreSQL 16 on tmpfs: `internal/server/db`, `partition`, `storage` | PASS |
| Web `tsc --noEmit`, `npm run test:run`, `npm run build` | PASS, 151 files, 2678 tests |
| PR CI (read once) | lint, test-go, test-go-integration, test-maintenance-boundary, test-web all pass |

Not run: installer and apt fixtures (CI runs them, as asked); the previous-helper step (unchanged by this round, in CI); the real full disk; the production agent (never executed); no live host.

### QA tests written in this round (scratch copy, not in the worktree)

`internal/server/updatesview/availability_qa6r2_test.go` (future cap exact), `internal/server/handlers/patch_actions_qa6r2_test.go` (unfinished check on the page, queued 25 minutes, clock back), `internal/agent/patch_actions_qa6r2_test.go` (wait rounded up, R1 before R18, a command asks inside the pause), `internal/server/db/command_repo_qa6r2_pg_test.go` (open beside finished, newest end, real status). All pass on de61c5e.

### What blocks the merge

Nothing. Before or soon after: change `"success"` to `"succeeded"` in `command_repo_window_pg_test.go` (QA7-N1), adopt the four QA tests above, and decide on QA7-N2 and N3.
