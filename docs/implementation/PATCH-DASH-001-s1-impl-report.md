# Implementation Report: PATCH-DASH-001 slice 1 (history rotation, run limit, hold time)

Story ID: PATCH-DASH-001, slice 1
Engineer: Senior Dev Agent
Date: 2026-12-16
Branch: `feat/patch-dash-s1-run-records` (from main at v2.90.0). Nothing pushed, tagged or deployed.
Stack: Go 1.24 module `github.com/DesyncTheThird/rIOt`, standard `testing`, Python `unittest` installer fixtures, POSIX shell installer. Tests run on Windows (go1.26) and in `golang:1.24` and `debian:*-slim` containers.

## Commits

1. `f191e10` test: the version 2 golden, recorded from unmodified v2.90.0 code
2. `f9680e0` fix: hold commands get a 10 s grace (`protocol_extra_test.go` untouched)
3. `94ba444` feat: rotation, run limit, start order
4. `f75ad74` feat: doctor
5. `95ddc7d` config: installer
6. `596755e` docs: README, CHANGELOG, `docs/ops/os-maintenance.md`
7. `015dd03` docs: this report (first version)
8. `7da64b1` test: real previous-helper rollback test (C25, AC-071), the CI step, and this report update (one commit, not split)

## AC table

| AC / condition | Commit | Tests |
|---|---|---|
| Golden of version 1 and 2 (requests, records, commands byte-identical) | f191e10 | `TestExecute_PD_AC027_V2Golden` (still green after every later commit) |
| AC-079 hold time, 1:45 of work | f9680e0 | `TestHoldTime_PD_AC079_WorkTimeFitsSlowestHost` |
| AC-079 / C26 holds put back first, independent of limit and file | 94ba444 | `TestRunLimit_PD_AC079_HoldsPutBackFirst`, `TestStart_PD_AC079_PrerequisiteFailureStopsBeforeTheRequest` |
| AC-065 run limit counts the last 60 min, boundary rules, all modes | 94ba444 | `TestRunLimit_PD_AC065_CountsTheLastSixtyMinutes`, `..._CountsRunsOfEveryMode`, `TestRunLimit_PD_AC065_ThirteenthStartsNoCommand` |
| AC-066 rotation, classes, pins, order, bytes, journal line, temp files | 94ba444 | `TestRotate_PD_AC066_*` (ClassifyRecords, WorkingRepairIsClassP, PlanOrderAndPins, QuietRunsEvictOnlyOnePatchRecord, QuietRunsEvictNoPatchRecord, JournalLinePerDeletion, FreshTempFileSurvives, ByteLimitsAndPins), `TestRotate_PD_AC055_ForeignEntriesAreStillRefused` |
| AC-071 / C25 three old runs still fit | 94ba444 (model), then the commit that adds the real-binary test (see Commits) | `TestRotate_PD_AC071_LimitsLeaveThreeOldRuns` (model of the old rule), `TestRollback_PD_AC071_FullHistoryThreeOldRuns` (real v2.90.0 helper, 28 records, 10455978 bytes, run-limit.json and a leftover running.json in place; three full runs complete) |
| AC-081 parser, resolve table, fault gives 6, missing gives 12, order at start | 94ba444 | `TestRunLimit_PD_AC081_StrictParser`, `..._ResolveTable`, `..._FaultMeansSix`, `..._UnreadableForAnotherAccount`, `TestRunLimit_PD_AC081_StartOrderAndJournal`, `TestRotate_PD_AC081_PlanLimitAboveTwelveRefusesInsteadOfDeletingRecent`, `TestRotate_PD_AC081_LimitAboveTwelveDeletesNothingRecent` |
| AC-081 doctor four states | f75ad74 | `TestDoctor_PD_AC081_FourStates` |
| AC-081 installer (create once, keep, unsafe stops, no file without apt, literal equals default) | 95ddc7d | `test_PD_AC081_created_once_and_kept`, `..._unsafe_setting_stops_before_the_first_change`, `..._no_setting_without_detached_maintenance`, `..._a_bad_setting_on_a_host_without_detached_maintenance_is_not_judged`, `..._installer_literal_is_the_default_of_the_helper`, `TestRunLimit_PD_AC081_InstallerWritesTheDefaultOfTheHelper`, `TestRunLimit_PD_AC081_OneReaderInTheProgramSources` |
| C9 (existing history is read and rotated, never trusted) | 94ba444 | `TestRotate_PD_AC055_ForeignEntriesAreStillRefused` and the MAINT-RECOVERY capacity test |
| C10 (list-age scan) | n/a | Slice 2, not in this slice |

## Test runs

- Windows `go build ./...` and `go test -count=1 ./...`: all packages ok (including `internal/agent` 49 s, `scripts` 57 s).
- `golang:1.24` linux/amd64, `-race`, as root, `./internal/maintenance ./cmd/riot-maintenance ./cmd/riot-agent-apply ./internal/agent`: ok x4. Repeated for `./internal/maintenance ./cmd/riot-maintenance` after the last code fix: ok.
- Same four packages with `-race` as uid 1000: ok x4.
- `go vet` for linux amd64, arm64 and arm over `internal/maintenance`, `cmd/riot-maintenance`, `cmd/riot-agent-apply`, `internal/agent`, `scripts`: clean. (The arm vet found a real 32-bit error in `rotate_linux.go`, `Mtim.Sec` is int32; fixed with int64 conversions before the commit.)
- Installer fixtures with mawk (CI command): `debian:bookworm-slim` Ran 103 tests, OK; `debian:trixie-slim` Ran 103 tests, OK.
- Apt fixtures `TestApt_` (`-tags aptfixture`, `--network none`) on bookworm and trixie: PASS on both.
- `gofmt -l` clean on new files. CRLF files keep CRLF; `git diff --stat` shows only the intended lines.

## Deviations from the ADD (architect review)

1. `OpenStoreAt(path, gid)` is exported from `internal/maintenance`, a test seam beside `AcquireLockAt`, so `cmd/riot-maintenance` tests can drive `start` against a temp directory. Not in ADD section 4.
2. New test files not listed in ADD: `cmd/riot-maintenance/main_start_linux_test.go`, `internal/agent/doctor_runlimit_test.go`, `scripts/run_limit_installer_test.go`.
3. `ErrHistoryFull` text changed to "maintenance history has no room: only records of the last 60 minutes or of the previous run could be removed", because the old text (32 records or 16 MiB) no longer describes the gate.
4. Temp-file sweep writes no journal line on success, only on failure (`logSweepFailure`). The ADD asks for one line per deleted record; temp files are not records.
5. `secure_file "$RUN_LIMIT"` sits where `MAINT_SUPPORTED=true` is set, not in the shared policy loop, so a host without detached maintenance never judges the file.
6. Order at start: on the recovery path (unfinished record, holds released) prerequisites precede recovery, as before, and the setting is never read. On the normal path the run limit is checked before prerequisites, then the request is read.
7. Rotation applies to the existing `/var/lib/riot-maintenance` only (the new directory belongs to a later slice).
8. (Resolved after the first handback.) The CI build of the previous helper is added: step "Previous helper against the worst-case history" in `test-maintenance-boundary`, tag pinned in the step's `PREVIOUS_HELPER_TAG: v2.90.0` (the only place), 6 minute step timeout. The test fails in CI when the binary or the container is missing (`RIOT_REQUIRE_PREVIOUS_HELPER=1`) and skips elsewhere with a message. The plain `go test ./internal/maintenance` steps set neither variable and skip before touching anything.

## Changed existing assertions

- `internal/maintenance/io_linux_test.go`, "[MAINT-RECOVERY AC-010] history capacity fails closed ...": renamed to "... without deleting a record of the last hour". 13 quiet records are admitted (12 may remain at a start), the next Begin returns `ErrHistoryFull`, final count `HistoryQuietRecords+2`. Reason: the gate is now the rotation, not the 32 record count.
- `scripts/test_install_maintenance.py` `assert_nothing_recorded`: `/etc/riot-maintenance` may now exist but holds nothing except `run-limit.json`. Reason: the installer creates it on every apt host.
- `scripts/test_install_maintenance.py` `test_EU_AC029_opt_in_growth_is_bounded`: an opt-in no longer adds the directory `/etc/riot-maintenance` (it already exists); the backup count of kept paths goes from 4 to 5 (the setting file is now there).

## Operator actions

- Per apt host: re-run the new release's `install.sh` as root. It installs the new helper and creates `/etc/riot-maintenance/run-limit.json` (`{"version":1,"max_runs_per_hour":12}`) if missing. An agent-only update changes nothing.
- To change the limit: root edits that file (6 to 24). An existing file is never rewritten by the installer. An unsafe file (link, foreign owner, writable) stops the installer; fix it, then re-run.
- Check `riot-agent doctor` after the re-run (as root to see the value when the service account cannot read it).
- A host near the old 32 records is rotated down by the first start of the new helper; each deletion is a journal line (lost on restart on memory-journal hosts; the line carries the sha256).

## Notes for QA / uncertainties

- Limits above 12 may refuse early (history keeps at most 12 quiet or 15 patch records from the last hour). Probe a limit of 24 with 16 recent patch runs.
- Class N detection treats any doubt as class P; probe odd apt summaries (other languages, no summary line).
- Journal line text for a faulty setting: `run limit setting /etc/riot-maintenance/run-limit.json is faulty: <reason>; 6 runs per hour apply`.
- A real systemd start of the new helper after a previous-release helper was not run (no systemctl in the plain Go container, no live host). That is the part of C25 not proven by a binary.
- Two containers named `riot_s8b_fix_*` were running on this PC during the work; they are not mine and were left alone. All `riot_s1_*` containers are gone.

## C25 / AC-071 rollback test (added after the first handback)

- `internal/maintenance/rollback_linux_test.go`: `TestRollback_PD_AC071_FullHistoryThreeOldRuns`.
- The previous helper is the real binary built from tag v2.90.0, unchanged. It cannot be pointed at other tools (fixed paths `/usr/bin/apt-get`, `/usr/bin/apt-mark`, `/usr/bin/dpkg`, `/usr/bin/dpkg-query`, `/usr/bin/systemctl`, `/var/lib/riot-maintenance`, `/var/lib/riot/maintenance-request.json`). The test therefore replaces those tools with harmless stand-ins inside a disposable root Docker container, and refuses to run elsewhere (needs root, `/.dockerenv` and `RIOT_PREVIOUS_HELPER`).
- The new code leaves the worst case through its own `Store` (`OpenStoreAt`, `Begin`, `Finish`): 15 patch records at 6 MiB, 12 quiet records at 2 MiB and the run's own record at the largest allowed size. No deletion happened (asserted). Result: 28 records, 10,455,978 bytes (limit 10,485,760).
- `run-limit.json` (default) is in `/etc/riot-maintenance`; a damaged `running.json` is in `/var/lib/riot-maintenance-plan` (the new directory the old helper never reads; inside the old directory the old helper would refuse it, which is why the ADD keeps them apart).
- Then three real `full` runs of the old helper. Each exits 0, writes its archive, outcome `success`.
- The limits 28 and 10 MiB DO leave room for three old runs. A fourth old run would also start (31 records, under 32); the old helper refuses at 32 records or when records plus 2 MiB exceed 16 MiB.

Output (bookworm-slim, static test binary, `--network none`):

```
=== RUN   TestRollback_PD_AC071_FullHistoryThreeOldRuns
    rollback_linux_test.go:186: history left by the new code: 28 records, 10455978 bytes (limit after a run: 28 records, 10485760 bytes)
    rollback_linux_test.go:230: after old run 1: 29 records, 10456654 bytes, outcome success
    rollback_linux_test.go:230: after old run 2: 30 records, 10457330 bytes, outcome success
    rollback_linux_test.go:230: after old run 3: 31 records, 10458006 bytes, outcome success
--- PASS: TestRollback_PD_AC071_FullHistoryThreeOldRuns (16.72s)
PASS
```

Same PASS on `trixie-slim` (16.76 s). With `RIOT_REQUIRE_PREVIOUS_HELPER=1` and a missing binary: FAIL. Without the variables: SKIP with a message.

CI cost: about 16 s for the test run plus the one-off build of the old helper and of the test binary (estimated 1 to 2 minutes on a runner with the module cache warm), plus pulling `debian:bookworm-slim` (already pulled by the installer step). Estimated 2 to 3 minutes added to `test-maintenance-boundary`, which has a 15 minute job limit; this could not be measured on a real runner here. The step has its own `timeout-minutes: 6`.

## Round 2: closing the security review and the QA report (ADD eighth version, commit 2b3f821)

Commits, in order (none rewritten): `abf158c` (the two reports, as they came), `8c534a1` S1-06, `87a74e2` S1-03 and S1-04, `29f7095` S1-02, `8ab28ed` tests (QA D1, D2, N1, edge cases, CI step), `1148aa2` docs (S1-01, S1-05, SEC-023, D3).

| Item | Change | Tests |
|---|---|---|
| S1-03 | `InRunWindow`: recent means `now - 60 min < t < now + 60 min`, one function for the run limit and the protection. Order of deletion unchanged | `TestRunWindow_PD_AC065_BothSidesOfTheClock`, `TestRunLimit_PD_AC065_ClockBackKeepsTheLimit`, `TestRunLimit_PD_AC065_FarClockNeverStopsPatching` (56 years back, records 10 years ahead, 28 dense records with the clock 5 h back and an attempt every 10 min), `TestRotate_PD_AC066_AheadOfTheClockIsProtected`. Turned around: `TestRunLimit_PD_AC065_CountsTheLastSixtyMinutes` (future subtest) and the future-count subtest of `TestRunLimit_PD_AC065_CountsRunsOfEveryMode` |
| S1-04 | `ClassifyRecord`: `[upgrade]` at most once and never in `repair`; a whole-line zero summary in it; every `A upgraded, B newly installed` line anywhere must be that line; no `N not fully installed or removed.` | `TestClassify_PD_AC066_EverySummaryLineCounts` (19 cases) |
| S1-02 | One listing function `listNames`, batches of 256. 256 non-temp names pass (current.json and update.json count), 257 refuse "operator review". 1,024 temp names remembered, the rest skipped, never a refusal. `LatestExtraStart` uses it | `TestRotate_PD_AC066_ManyTempFilesHealThemselves` (8 subtests). The "directory listing is bounded" subtest now uses record names |
| S1-06 | `Worker.recordTime`: later of clock and `started_at` for every `updated_at` and `finished_at` (worker.go 6 places, extra.go 2; no others exist). Own commit. Goldens v1 and v2 unchanged | `TestRecover_PD_AC079_RecordAheadOfTheClockIsClosed`, `TestExecute_PD_AC079_ClockStepsBackDuringARun` |
| QA D1 | Adopted as `TestHold_PD_AC079_RunHoldCommandUsesTheShortGrace`. Shortened from 25 s (35 s with the old split) to 15 s: 30 s left, the work ends at 15 s with the short grace and at 10 s with the package-run split, and the stand-in exits at SIGTERM instead of waiting out the grace. It replaces `/usr/bin/apt-mark`, so it runs only as root in a Docker container with `RIOT_REPLACE_APT_TOOLS=1`; the CI rollback step sets it and runs it | |
| QA edge cases | Adopted: `TestRunLimit_PD_AC065_EmptyHistoryCountsNothing`, `..._ExactSixtyMinutesThroughTheStore`, `TestRotate_PD_AC066_UnreadableRecordsDeleteNothing`, `..._ClockJumps`, `..._FullDiskDuringRotation` (skips without `RIOT_SMALL_FS`; passes in `--tmpfs /small:size=96k`, not run in CI). Not adopted: the odd-summary test, replaced by the S1-04 table | |
| QA D2 | `cmd/riot-maintenance` tests copy two real archives instead of making 12 to 28 real starts (`seedRuns`), and keep their directory in `/dev/shm` when it is a tmpfs. Product code is unchanged, syncs included | package time below |
| QA D3, N1 | Doctor says "install.sh run as root creates it on a host where it sets up detached maintenance"; README, CHANGELOG and the guide say the same. The dead assertion is removed | `TestDoctor_PD_AC081_FourStates` still passes |
| Docs | Ops guide section rewritten as the ADD words it: quiet runs remove at most one patch record; `riot` can make a run count as patch; journal in memory means a compromised agent can remove the trace of its own runs; look for `.record-*` before going back (command in the guide); 16 and 13 for the early refusal at a limit above 12; what a clock jump does | |

### Breaking each of items 1, 3 and 4 once (in a copy, linux/amd64, root)

| Break | Result |
|---|---|
| S1-03: `InRunWindow` back to "not in the future and less than 60 minutes old" | 5 test functions fail: `TestRunWindow_PD_AC065_BothSidesOfTheClock` (59:59 ahead, 60:00 ahead minus 1 ns), `TestRunLimit_PD_AC065_ClockBackKeepsTheLimit`, `TestRotate_PD_AC066_AheadOfTheClockIsProtected`, `TestRunLimit_PD_AC065_CountsTheLastSixtyMinutes`, `TestRunLimit_PD_AC065_CountsRunsOfEveryMode` |
| S1-02: temp names counted into the 256 and refused | `TestRotate_PD_AC066_ManyTempFilesHealThemselves` fails in 6 of 8 subtests |
| S1-06: `recordTime` always returns the clock | `TestRecover_PD_AC079_RecordAheadOfTheClockIsClosed` (all 6 ahead cases) and `TestExecute_PD_AC079_ClockStepsBackDuringARun` (both) fail; the goldens still pass, as they must |

### Round 2 runs

- Windows `go build ./...` and `go test -count=1 ./...`: all packages ok.
- `golang:1.24` linux/amd64, `-race`, root: `internal/maintenance` 9.9 s, `cmd/riot-maintenance` 5.3 s, `cmd/riot-agent-apply` 1.1 s, `internal/agent` 43 s: ok. uid 1000, `-race`: 4.8 s, 1.0 s, 1.1 s, 43 s: ok.
- `cmd/riot-maintenance` as root with `-race` and the container's own disk for `TMPDIR` (not tmpfs): ok, 2.2 s (QA: 642 s). On a disk where a start costs about 3.6 s (this PC's Docker Desktop overlay, measured: `TestRunLimit_PD_AC065_ClockBackKeepsTheLimit` took 10.8 s with its 3 real starts before `/dev/shm` was used) and with no tmpfs `/dev/shm`, the package would still take about 2 minutes: 3 template starts per rig with real starts, plus about 42 in the 7-hour clock simulation.
- `go vet` linux amd64, arm64, arm: clean.
- Installer fixtures, mawk, `debian:bookworm-slim`: Ran 103 tests, OK (276 s). `debian:trixie-slim`: Ran 103 tests, OK (293 s).
- `TestApt_` fixtures bookworm and trixie: PASS.
- The CI rollback step as written, both releases: `TestHold_PD_AC079_RunHoldCommandUsesTheShortGrace` PASS (SIGTERM 15.0 s after the start, 15.02 s) and `TestRollback_PD_AC071_FullHistoryThreeOldRuns` PASS (28 records, 10455978 bytes, 29/30/31 records after the old runs). The step's added time is about 15 s more.
- Full disk test in `--tmpfs /small:size=96k` with `RIOT_SMALL_FS`: PASS.

### What differs from the instructions

- The D2 tests also keep their directory in `/dev/shm`. The instruction said to seed more cheaply, which is done (`seedRuns`); the RAM-backed directory is an addition, because the 7-hour clock simulation needs about 40 real starts. It changes where the disk is, not what the product code does.
- The simulation runs one step size (10 minutes, 7 hours) instead of also trying 3 minutes: a second size would have cost another 100 real starts on a slow disk.
- `TestRunLimit_PD_AC065_FarClockNeverStopsPatching`: with an attempt every 10 minutes no attempt is refused at all, because the rotation deletes the seeded records that are far ahead as soon as the first admitted runs fill a class, before the clock reaches them. The longest gap is the step itself. The test therefore proves the ADD's bound but not that a block was ever entered; `ClockBackKeepsTheLimit` is the test that enters a block.
- Scratch files of this round are in a subdirectory (`.../scratchpad/s1b`); the earlier scratch files of this task are in the parent directory.

## Round 3 (last short round)

- S1-08: `docs/ops/os-maintenance.md` now names the two exceptions to "cannot happen" and "within the hour": very large records, and a clock that went back (then less than a day). README and CHANGELOG did not carry the claim.
- S1-09: `Store.checkUpdateFile` reads `update.json` once more when the opened file has link count 0 (`readSafeAtHook`, seam `Store.afterOpenUpdate`); any other fault refuses as before. Test `TestRotate_PD_AC066_UpdateFileReplacedWhileReadGetsOneMoreTry`: replaced once passes (2 opens), twice refuses (exactly 2 opens), another fault refuses at once (1 open), `Begin` takes the same path.
- S1-10: the full-disk test skips without `/.dockerenv`, fails before writing unless `RIOT_SMALL_FS` is a tmpfs of at most 1 MiB, and removes its filler with `t.Cleanup`. Passes with `--tmpfs /small:size=96k`.
- S1-07: rule unchanged; the sentence in the ops guide and in the `ClassifyRecord` and test comments now names the exception (a root package script on a host whose apt prints no summary line).
- QA tests adopted: `TestRunLimit_PD_AC065_ClockBlockIsEnteredAndEnds` (`cmd/riot-maintenance/main_block_linux_test.go`; both blocks entered, longest gaps 1h1m and 1h17m) and `TestRotate_PD_AC066_ListingBoundsAreTheNumbersOfTheADD` (`internal/maintenance/listing_bounds_test.go`). The 4 h 40 min assertion is removed from the 28-dense-records simulation, which now asserts only that patching is admitted.
- Hold test lower edge is 12 s (the old 10 s split still fails it).
- Run: Windows `go test -count=1 ./...` ok; `-race` root and uid 1000, `internal/maintenance` and `cmd/riot-maintenance` ok; vet amd64, arm64, arm clean; CI rollback step on bookworm: hold test PASS (15.0 s), rollback PASS (28 records, 10,455,978 bytes, then 29/30/31).
