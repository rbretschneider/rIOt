# QA Report
**Story ID:** AGENT-UPDATE-001
**QA Engineer:** QA Agent (Sonnet 5.5)
**Date:** 2026-12-16
**Branch:** `claude/inspiring-kepler-3dd941` at 530119b, compared with `origin/main` 2ddb02d (merge base, 129 files)
**Verdict:** FAIL (one HIGH defect that breaks FR-031 on Windows, one risk that can fail the e2e job; the rest passes with notes)

Nothing was run that touches this PC's services. No agent, launcher or installer script was started. Scripts were only parsed (`bash -n`, the PowerShell parse test of the repo).

---

## Test Run Summary

Windows, `go test -count=1`, no `-race` (needs CGO).

- Story packages: `internal/launcher` (88 s), `launchproto`, `trustpath`, `startentry`, `internal/agent` (69 s), `models`, `scripts` (126 s), `test/e2e/guard`, `test/e2e/stubserver`, `internal/server/handlers`: all `ok`.
- `go vet` for GOOS linux and darwin on the story packages, and `go vet -tags e2e_selfupdate ./test/...` for linux and darwin: clean. This proves the test files compile on both systems; it does not run them.
- Postgres tests of the story (`device_self_update_pg_test.go`) were skipped here (`RIOT_TEST_PG_URL` not set). They run on the Linux CI job.
- QA tests added: 9, all green, run three times (launcher, trustpath) and twice (agent) with no flake.
- Flaky tests found: none.
- Web: not rerun (main session ran tsc and 2680 tests). The three `*.manual.test.tsx` files and `manualUpdate.test.ts` were read for assertion strength only.

## Linux unchanged (item 3)

- `git diff origin/main..HEAD` over `internal/agent` touches `agent.go`, `commands.go`, `config.go`, `heartbeat.go`, `register.go`, `signed_update_handoff.go`, `updater.go`. Every new branch is behind `a.su.launcher != nil`, which only `initLauncherMode` sets and which returns at once on Linux. `stdinEnded()` returns a nil channel on Linux, so the new `select` case never fires. The registration field is a nil pointer with `omitempty`; the hand-off field `launcher` is `omitempty`.
- One thing is not conditional: `Config.Validate()` and `Limits()` now also handle `update_confirm_minutes` on Linux. Effect: one warning if a Linux operator sets that key out of range. Harmless.
- Existing tests: the only modified test file is `scripts/maintenance_packaging_test.go` (asset list, +3 -1). All `internal/agent` tests pass unmodified.

## AC Coverage Audit

"Would it fail if the AC broke?" was judged by reading each assertion. "CI" means only the macOS or Windows job can prove the rest. Test names are in `internal/launcher` (L), `internal/agent` (A), `internal/trustpath` (T), `scripts` (S), handlers (H), web (W), e2e (E, `test/e2e/selfupdate`).

| AC | Status | Tests | Gap / pending CI |
|---|---|---|---|
| 001 | COVERED | L `TestUpdateAC001_*`, A `TestManagedAC001_*`, `TestManagedAC023_Watcher*` | E phase 2 (CI). Real-clock settle only in CI. |
| 002 | COVERED | L `TestUpdateAC002_*` (changed file, changed between accept and swap), A `TestManagedAC002_*` | E phase 3 (CI) |
| 003 | COVERED | L `TestUpdateAC003_*`, A `TestManagedAC002_*` ("another key") | E (CI) |
| 004 | COVERED | L `TestUpdateAC004_FourCasesFourTokens`, A `TestManagedAC002_*` | none |
| 005 | COVERED | T `TestTrustPathAC005_*`, L `TestUpdateAC005_*` (both), A `TestManagedAC005_*` | Real macOS `ls -lde` and real DACL on the runner: CI. Windows DACL read ran here on user folders only. |
| 006 | COVERED | L `TestUpdateAC006_*` (older, same, unreadable, mismatch), `TestEmbeddedAC006_*` | none |
| 007 | COVERED | L `TestUpdateAC007_*` (64 MiB+1, ENOSPC at write, copy error, folder listing), A `TestManagedAC002_*` ("download over the limit") | Agent-side ENOSPC only a classifier test |
| 008 | COVERED | L `TestUpdateAC008_*` (ready and trial), A `TestManagedAC008_*` | none |
| 009 | COVERED | L `TestUpdateAC009_*` (exit 0 and 1) | E (CI). Windows exit-0 case is not run in CI (no graceful signal); accepted by dev. |
| 010 | PENDING CI | E `phaseProcess` | No unit proof possible. Job object and launchd group kill only in CI. |
| 011 | COVERED | L `TestUpdateAC011_*` (x2), A `TestManagedAC011_*` | E (CI) |
| 012 | COVERED | L `TestUpdateAC012_*` | E checks the 1 minute bound with real clocks (CI) |
| 013 | COVERED | L `TestUpdateAC013_*` | none |
| 014 | COVERED | L `TestUpdateAC014_*` (both) | none |
| 015 | COVERED | L `TestUpdateAC015_*`, `TestTrialAC015_*` | none |
| 016 | COVERED (unit) | L `TestTrialAC016_*` (both), QA `TestQA_NFR005_*` | E (CI) |
| 017 | COVERED, one weak assertion | L `TestCrashAC017_*` (about 40 fault points, good and bad, then new engine) | The "starts are not reset" assertion counts processes that exited with code 1; killed processes have code 0, so it would pass even if starts were reset. QA `TestQA_NFR005_*` closes this. |
| 018 | COVERED | L `TestUpdateAC018_*` (pause at most 61 s, no other swap) | none |
| 019 | COVERED | L `TestUpdateAC019_*` | none |
| 020 | COVERED | A `TestManagedAC020_*`, `TestManagedAC024_*` | E (CI) |
| 021 | PARTIAL, fixed by QA | A `TestManagedAC021_*`. The launcher half (commit clears the memory) had no test. | QA `TestQA_AC021_*` added |
| 022 | COVERED | L `TestUpdateAC022_*` | E hashes config and id file (CI) |
| 023 | COVERED | A `TestManagedAC023_*` (3 tests) | none |
| 024 | COVERED | A `TestManagedAC024_*` (3 checks, new Agent between, plus a different token reported) | none |
| 025 | COVERED, weak | A `TestManagedAC025_*` | "one log line" is asserted through the `logged` flag, not the log |
| 026 | COVERED | models, A `TestLauncherModeAC026_*`, H `TestAC026_*` | PG round trip pending CI (skipped here) |
| 027 | COVERED | H `TestAC027_*` (3 + 2, only manual), W `FleetOverview.manual`, `AgentManagement.manual` | none |
| 028 | COVERED | W `DeviceDetail.manual`, `FleetOverview.manual`, `AgentManagement.manual`, `manualUpdate.test.ts` | none |
| 029 | COVERED | H `TestAC029_*` (422, body, no row, offline, other actions untouched, 409 kept) | none |
| 030 | PENDING CI | E `phaseUninstall` (fresh install) | Fresh install creates its own folders, so D-01 does not apply; D-02 (time) does. |
| 031 | PENDING CI, **expected red on Windows** | E `phaseInstall` | See D-01 |
| 032 | PENDING CI, **expected red on Windows** | E `phaseInstall` (bad launcher, crash first agent) | See D-01 |
| 033 | PARTIAL | S `AC033_Stamps*`, E (CI) | Static text only for the unstamped script; four changed files and changed script only in E |
| 034 | PENDING CI | E (kill with `pkill -9`, rerun) | Windows: see D-01 |
| 035 | PARTIAL | S `AC035_Refusals*` (text), E (CI) | Missing rights proved on macOS only |
| 036 | PENDING CI | E (9.0.1 to 9.0.2 upgrade) | none |
| 037 | COVERED | A `TestLauncherModeAC037_*`, `TestProtoAC037_*`, `TestManagedAC037_*` | none |
| 038 | COVERED (unit) | L `TestUninstallAC038_*` (idle, trial, entry fails), QA `TestQA_FR037_*` (ready) | E idle and trial (CI) |
| 039 | COVERED | Whole `internal/agent` suite and `scripts` suite pass; no existing test changed except the asset list | none |
| 040 | COVERED | L `TestLogsAC040_*` (50 MiB with restarts, failed rotation, over-long line) | none |
| 041 | COVERED | A `TestLauncherModeAC041_*`, H `TestAC041_*` | none |
| 042 | PENDING CI | E `checkMacSignature` (macOS arm64 only) | Nothing to run here |
| 043 | COVERED | `guard_test.go` (each missing case, hosted runner, test key) | none |
| 044 | COVERED | S `SelfUpdateDocs_*` (static) | Checks words, not truth |

## SEC conditions

| SEC | Status | Proof | Gap |
|---|---|---|---|
| 001 | PARTIAL | T `SEC001_*`, L `TestCLISEC001_*`, S order test (text) | The three attacks of the review (folder created by a user, folder with inherited default permissions, planted `install-backup`) have no behaviour test, not even in E. See D-01: the inherited-default case is refused, which is what breaks the move. |
| 002 | PARTIAL | S `SEC002_*` (text: `#!/bin/bash -p`, fixed PATH, `curl -q`, absolute programs, one call at the end) | The test the review names (a fake `curl`/`shasum` first in PATH is never run) does not exist. Text only. |
| 003 | PARTIAL | S `SEC003_*` (text) | No test with `TMPDIR`/`TEMP` of another user or a file changed after the copy |
| 004 | COVERED | L `TestCLISEC004_*` (user-writable folder and link: never copied) | none |
| 005 | COVERED | L `TestUpdateSEC005_*` (4 tests: ENOSPC at every state write, start count not storable, wrong hash of previous, no previous) | none |
| 006 | COVERED | L `TestLogsSEC006_*`, T parser | none |
| 007 | COVERED | T `SEC007_*`, QA `TestQA_SEC007_*`; real `chmod +a` case is in CI only (darwin test file) | pending CI for the real `ls` |
| 008 | PARTIAL | S `SEC008_*` (text), E output search for the key | No sampling of process arguments (the test the review names). PowerShell `Assert-SafeValue` lets a trailing LF through (D-06). |
| 009 | COVERED | S `TestReleaseGate_SEC009*` (a test-key build fails the gate, order, permissions) | `agent-binaries` uses `setup-go` with its default cache (D-05) |
| 010 | COVERED | L `TestEmbeddedSEC010_*` | none |
| 011 | COVERED | L `TestConfigSEC011_*`; `fault` and `skipVersionCheck` are unexported | none |
| 012 | COVERED | L `TestUninstallSEC012_*`, S `SEC012_*` (text) | none |

## Bounds (item 4)

| Bound | Where | Result |
|---|---|---|
| Agent file 64 MiB; list and signature 1 MiB | agent `maxDownloadBytes`, `maxMetaFileSize`; launcher `MaxAgentBytes`, `MaxMetaBytes` (both enforced before and while reading) | Met, tested |
| State files 64 KiB | `launchproto.ReadJSON` | Met |
| Files on disk | one current, one previous, one incoming; `.tmp`, staged dir, `launcher.json.bad` (one copy) cleaned | Met. Transient: staged copy and incoming copy exist together during accept (about one second); NFR-003 says "at most one staged". Info only. |
| Attempts 3, across restarts | `MaxStarts`, stored before each start | Met (QA `TestQA_NFR005_*`) |
| Pause 1 to 60 s | `afterExit` | Met (AC-018) |
| Confirmation 2 to 7 min, settle 60 s | agent clamp and `ClampConfirmSeconds` 120..420 | Met. Late confirmation that cannot settle in time is rolled back as `not_stable` (QA `TestQA_FR014_*`) |
| Waiting | hand-over 120 s, launcher answer 30 s, watcher 10 min, tick 1 s | Met |
| Logs 5 MiB + one old file, each | `RotatingLog` | Met, tested with 50 MiB and restarts |
| Script 15 minutes (NFR-006) | macOS 4 downloads x 300 s + idle wait 8 min + trial wait 8 min | **Not bounded** (D-07) |

## Test quality findings

- The launcher unit tests are strong: real executables with embedded versions, a fake clock and fake processes, fault injection at about 40 points. The crash matrix is the best test of the story.
- The script tests are static text checks. They prove that the right words are in the file; they cannot show that the script behaves. Everything behavioural about SEC-001/002/003/008 and AC-033/035 is left to the e2e job, which does not contain the attacks named in the security review.
- AC-017 starts assertion is weak (see table). AC-025 asserts a flag.
- e2e reading as a runner (item 2):
  - Wrong paths: none found. `go test ... | tee e2e.log` runs with `bash -eo pipefail`, so a failure is not hidden. The `SKIP` and `--- PASS: TestSelfUpdate ` checks are correct. The guard prints SKIP and exits 0, and the second grep catches it.
  - Races: `killScripts` on macOS uses `pkill -9 -f install-macos.sh`, a real kill (no trap, no restore), as intended. After the kill the second run either finishes cleanup or restores; both paths end in exit 0 and the assertions hold for both. In this scenario the release agent equals the installed one, so `stage` answers `same` and no trial runs, so this phase is quick.
  - Time: see D-02.
  - `w.stub.Publish` is keyed by version, and 9.0.3 is published twice (a bad-launcher fixture in phase 1, the real one in phase 2). The later `Publish` replaces the earlier, so this works only because phase 2 rebuilds it; keep that in mind if the phases are reordered.

## Adversarial findings

Tests were written where a probe could be expressed as a test (see below). Probes that held and need no action: uninstall in state ready (QA test), a request with a `v`-prefixed version (dropped, nothing changes), launcher restarts during a trial (starts counted), a late confirmation, a failed version retried by command, extra macOS access list shapes (tab, upper case, trailing words, deny then allow, missing entry number: all unsafe or ignored as designed), a second request in ready and trial, a log folder that is a link.

## Defects, ranked

### D-01 HIGH: the Windows move is refused for the default permissions of an existing data folder
- Where: `internal/trustpath/winrights.go:56-63` (own-folder rule), `internal/launcher/trust.go:13-16` (`DataRoot` is a required own folder), `scripts/install-windows.ps1:870` (`Invoke-Check $true` before anything), `test/e2e/selfupdate/ops_windows_test.go` `installOldLayout`/`rootWriteFile` (`os.MkdirAll`).
- Scenario: README (section Windows) tells the operator to create `%PROGRAMDATA%\riot\agent.yaml` by hand. There is no Windows installer today. A folder made that way inherits from `C:\ProgramData` the entry `BUILTIN\Users:(CI)(WD,AD,WEA,WA)` (the security review measured it). It is not inherit-only on the child, so `EvalACE(own=true, ...)` returns an error (QA `TestQA_SEC001_*` pins this). `riot-launcher check --before-install` exits 4, the script exits 4 "Nothing was changed", and tells the operator to fix the folder themselves with no command. Every hand-installed Windows device is blocked from the one-time move (FR-031, AC-031). Files the old SYSTEM agent created as subfolders have the same entry. The e2e job builds "today's layout" exactly this way, so phase 1 of the Windows job (AC-031, AC-032, AC-034) is expected to fail with exit 4 (pending CI, but the rule is plain from the code).
- Fix: keep SEC-001 for a folder owned by a user (owner check) but give the operator a way through for a folder owned by SYSTEM or Administrators whose only fault is inherited rights. Either an explicit opt-in switch (`-ResetDataPermissions`) that sets the protected DACL on that folder and its direct entries and prints what it did, or at least print the exact `icacls` command in the exit-4 text and the README. The e2e must then use the same step. Decide with the owner; do not weaken the own-folder rule silently.

### D-02 MEDIUM: the e2e job probably does not fit its limits
- Where: `.github/workflows/e2e-selfupdate.yml` (`-timeout 40m`, `timeout-minutes: 45`), `test/e2e/selfupdate/selfupdate_test.go` comment ("well below 25 minutes").
- Scenario: fixed waits that cannot be shortened, per system: 6 good updates x 60 s settle, about 14 automatic checks x 30 s start delay (plus restart time), 2 silent trials x 120 s, 2 uninstalls x 2 min watch, about 3 min of sleeps = about 27 min. On top: about 20 builds with no cache (first build 1 to 2 min), 16 script runs, and 2 s polling. Nominal total is 40 to 45 min, with the 40 minute test timeout and about 5 minutes of earlier steps inside the 45 minute job. `go test -timeout` kills the whole run, which loses every later phase. This is an estimate; only a run shows it.
- Fix: set `-timeout 60m` and `timeout-minutes: 75`, or split the six phases into two jobs per system (each installs from scratch with `wipe`). Print the per-phase time (already logged) and tune after the first run.

### D-03 MEDIUM: a killed Windows script can leave the task disabled
- Where: `scripts/install-windows.ps1:420-424` (`Stop-Entry` runs `schtasks /DISABLE`), `:798-801`.
- Scenario: the operator runs the script over RDP or a remote shell, the session drops after `Stop-Entry` and before `Install-Task` (up to 45 s with the wait loop). `finally` does not run on a forced end. The task stays disabled across a reboot. No agent runs until the script is run again (it then restores or finishes). macOS has no such window because the plist stays on disk.
- Fix: do not disable. End the task, then write the new task in the same step. Or register a one-off re-enable before disabling. Add this case to the e2e kill test.

### D-04 LOW: spurious "failed" and "available" events when a newer release is seen during a trial
- Where: `internal/agent/managed_update.go:251-285` and `:104-106`. `prepareManaged` returns a plain `errors.New("another update is in progress")`, which has no token, so `known && mem.Token == tok` is never true and nothing is remembered.
- Scenario: the new agent's first check (30 s after start) finds an even newer release while the launcher is in `trial`: one `available` and one warning `failed: another update is in progress` event, again at every check during the trial. QA `TestQA_BR003_*` logs 3 and 3 after 3 checks; `RIOT_QA_DEFECTS=1` runs the assertion that fails today.
- Fix: in `managedAutoUpdate`, `if busy(m.layout) { return }` before the `available` event.

### D-05 LOW: the release job restores the default Go cache
- Where: `.github/workflows/release.yml:101-103` (`setup-go` with no `cache: false`), against the job comment and SEC-009 item 2 ("no cache from the test jobs").
- Effect: only compiled packages can be restored (a test key enters at link time), so no key can reach a release this way, but the stated rule is not met. Fix: `cache: false` in `agent-binaries`.

### D-06 LOW: PowerShell lets a trailing line feed through the safe-value check
- Where: `scripts/install-windows.ps1:124` (`'^[\x21-\x7E]+$'`). In .NET `$` also matches before a final `\n`. Checked in PowerShell here: `"abc`n" -match` that pattern is True. SEC-008 item 3 asks to refuse control characters.
- Effect: `-Key "k`n"` writes a quoted value that spans two lines; the YAML is invalid, the agent does not start, the trial fails, the former agent returns. Self-inflicted, no injection. The macOS script is correct. Fix: `\z` instead of `$`.

### D-07 LOW: the script is not bounded to 15 minutes
- Where: `scripts/install-macos.sh:57-58,299-302,655-661` and `install-windows.ps1:49,336,740`. Four downloads of up to 300 s each, plus an 8 minute idle wait, plus an 8 minute trial wait. NFR-006 says 15 minutes. Fix: one overall deadline checked before each wait.

### D-08 LOW: unmanaged command message when `auto_update` is off
- Where: `internal/agent/commands.go` (`handleTriggerUpdate`: the switch is checked before the launcher branch). An unmanaged macOS or Windows agent with `auto_update: false` answers "auto-update disabled by agent config", not the manual update text of FR-022. QA `TestQA_FR022_*` pins the order.

### Informational
- ADD 6.1 says the folder path in `RIOT_LAUNCHER_DETAIL` is logged, not sent. `handleManagedUpdate` sends it in the command error (`update refused: unsafe_folder (<path>)`). AC-005 requires the folder to be named, so the FRD and the ADD disagree; the code follows the FRD.
- `wait --healthy` returns at the first confirmation, not at the commit. If a script is killed and re-run during a trial, `Resume-Interrupted` may delete the old agent and the backup while the trial still runs. The launcher keeps its own previous copy, so only the narrow case "the old agent was refused by SEC-004, and the new one then fails" has no way back.
- Branch base in the FRD and ADD (9e4a224) is old; the branch is on top of 2ddb02d. Migration 000037 is free on `origin/main`; recheck at merge time.

## Tests Added by QA

| File | Test | Covers |
|---|---|---|
| `internal/launcher/launcher_qa_test.go` | `TestQA_AC021_CommandRetryOfAFailedVersionIsClearedByTheCommit` | AC-021 (launcher half) |
| same | `TestQA_NFR005_LauncherRestartsDuringATrialUseUpTheStarts` | AC-016, AC-017 starts, NFR-005, D-04 |
| same | `TestQA_FR014_LateConfirmationDoesNotFitTheSettleTime` | FR-014, NFR-006 |
| same | `TestQA_FR037_UninstallWhileTheUpdateIsReadyNeverSwaps` | FR-037, SEC-012 |
| same | `TestQA_FR006_RequestWithAPrefixedVersionIsDroppedAndNothingChanges` | FR-006 |
| `internal/trustpath/trustpath_qa_test.go` | `TestQA_SEC001_HandMadeProgramDataChildIsRefusedByTheOwnFolderRule` | D-01 |
| same | `TestQA_SEC007_MoreAccessListShapes` | SEC-007 |
| `internal/agent/managed_qa_test.go` | `TestQA_BR003_CheckDuringATrialStagesNothing` (assertion for D-04 behind `RIOT_QA_DEFECTS=1`) | BR-003, D-04 |
| same | `TestQA_FR022_UnmanagedCommandMessageDependsOnAutoUpdateSwitch` | D-08 |

## Deviations from the ADD
- Rollback is a rename of `previous` (SEC-005), not a copy (ADD 5 step 16). Intended; after a rollback no previous file exists until the next swap, so FR-015 "one previous agent kept" holds only after a commit.
- `proc_unix.go`/`lock_unix.go` instead of `_darwin`/`_other`. Same content.
- `scripts/assert-release-build.sh` and `.gitattributes` were added. Fine.

## Deviations from the FRD
- FR-031 on Windows for the default layout (D-01).
- NFR-006 "script ends within 15 minutes" (D-07).
- FR-022 wording when `auto_update` is off (D-08).
- BR-003 during a trial (D-04).

## Pending CI (the main session reads these)

macOS and Windows `test-cross-platform` jobs: `internal/launcher`, `launchproto`, `trustpath` (including the real `ls -lde` test in `acl_darwin_test.go`), `startentry`, and on macOS `internal/agent` (continue-on-error, unproven there). The new tests of this report run in these jobs too.

e2e jobs, per AC: 001 and 002 and 003 and 005 (real folders), 009 (macOS exit 0 only), 010, 011, 012 (1 minute bound), 016, 020, 022, 030, 031, 032, 034, 035 (rights: macOS only), 036, 038, 042 (macOS arm64 only), and the NFR-002 key search. Also: the Windows DACL creation call and `schtasks` XML acceptance, PowerShell 5.1 behaviour beyond parsing, launchd process group kill, Job object kill. Expected red on Windows: phase 1 (D-01). Risk of timeout on both: D-02.

Linux CI: Postgres tests of migration 000037 and the manual rule (`device_self_update_pg_test.go`), the rest of the Linux-only agent tests.

## Verdict Rationale

All 44 ACs have a test or a named CI scenario; no AC is MISSING, and AC-021 was filled by QA. Local tests are green. The verdict is still **FAIL**, because D-01 means that today's Windows layout cannot be moved (FR-031) and the Windows e2e is expected to prove exactly that, and because D-02 can fail both e2e jobs on time alone. Both are decided by CI, but the code reading is clear enough to fix first.

## Action Required

1. D-01: decide the way through for an existing Windows data folder (opt-in reset or exact `icacls` text), implement it in `install-windows.ps1`, the exit-4 message and README, and make the e2e use it. Add a behaviour test for the three SEC-001 attacks (pre-created folder owned by a user, inherited default permissions, planted `install-backup`), at least in the e2e.
2. D-02: raise the e2e timeouts or split the job; keep the per-phase timing output.
3. D-03: remove the `/DISABLE` window in `Stop-Entry` or make it self-healing; add a kill test.
4. D-04 to D-08: small fixes listed above (D-04 and D-06 are one-liners).
5. Add behaviour tests for SEC-002 (fake `curl` in PATH) and SEC-008 (sampling process arguments) in the e2e, as the security review requires; the static tests do not prove them.
