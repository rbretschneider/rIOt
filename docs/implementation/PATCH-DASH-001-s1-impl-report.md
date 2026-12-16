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

## AC table

| AC / condition | Commit | Tests |
|---|---|---|
| Golden of version 1 and 2 (requests, records, commands byte-identical) | f191e10 | `TestExecute_PD_AC027_V2Golden` (still green after every later commit) |
| AC-079 hold time, 1:45 of work | f9680e0 | `TestHoldTime_PD_AC079_WorkTimeFitsSlowestHost` |
| AC-079 / C26 holds put back first, independent of limit and file | 94ba444 | `TestRunLimit_PD_AC079_HoldsPutBackFirst`, `TestStart_PD_AC079_PrerequisiteFailureStopsBeforeTheRequest` |
| AC-065 run limit counts the last 60 min, boundary rules, all modes | 94ba444 | `TestRunLimit_PD_AC065_CountsTheLastSixtyMinutes`, `..._CountsRunsOfEveryMode`, `TestRunLimit_PD_AC065_ThirteenthStartsNoCommand` |
| AC-066 rotation, classes, pins, order, bytes, journal line, temp files | 94ba444 | `TestRotate_PD_AC066_*` (ClassifyRecords, WorkingRepairIsClassP, PlanOrderAndPins, QuietRunsEvictOnlyOnePatchRecord, QuietRunsEvictNoPatchRecord, JournalLinePerDeletion, FreshTempFileSurvives, ByteLimitsAndPins), `TestRotate_PD_AC055_ForeignEntriesAreStillRefused` |
| AC-071 three old runs still fit (C25, model of the previous helper's rule) | 94ba444 | `TestRotate_PD_AC071_LimitsLeaveThreeOldRuns` |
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
8. CI: the "previous helper build" for C8/C25 in `.github/workflows/ci.yml` was not in the brief and is NOT added. AC-071 is covered by a model of the old capacity rule (`TestRotate_PD_AC071_LimitsLeaveThreeOldRuns`), not by a real previous-release binary. This is a gap for the architect to rule on.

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
