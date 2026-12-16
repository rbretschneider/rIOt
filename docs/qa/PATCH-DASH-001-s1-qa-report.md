# QA Report: PATCH-DASH-001 slice 1 (history rotation, run limit, hold time)

**Story ID:** PATCH-DASH-001, slice 1
**QA Engineer:** QA Agent (Sonnet 5.5)
**Date:** 2026-12-16
**Branch / commit:** `feat/patch-dash-s1-run-records` at `bff2255`, compared with `origin/main` (`9e4a224`, v2.90.0 code for `internal/maintenance` and `cmd/riot-maintenance`)
**Verdict:** PASS WITH NOTES

No defect blocks the slice. One real test gap (hold grace wiring, D1) and one CI-risk note (D2) are open; both are in "Notes".

---

## 1. Test run summary

All runs on a copy of the commit made with `git archive HEAD` (the worktree itself was not touched). Counts are from `go test -v`: "top" are top-level tests, "sub" are subtests.

| Run | Result | Pass (top / sub) | Fail | Skip (top / sub) | Time |
|---|---|---|---|---|---|
| Windows, `go test -count=1 ./...` (go1.26) | 32 packages ok, 6 without tests, 0 failed | 3154 / 7139 | 0 | 125 / 163 | `internal/agent` 29 s, `scripts` 60 s, `internal/maintenance` 6.5 s |
| golang:1.24 amd64, **root**, `-race`: `internal/maintenance` | ok | 192 / 719 | 0 | 3 / 1 | 103 s |
| same, `cmd/riot-maintenance` | ok | 27 / 34 | 0 | 1 / 0 | **642 s** (see D2) |
| same, `cmd/riot-agent-apply` | ok | 26 / 55 | 0 | 0 / 0 | 9 s |
| same, `internal/agent` | ok | 804 / 997 | 0 | 5 / 0 | 1314 s |
| golang:1.24 amd64, **uid 1000**, `-race` (`/tmp` on tmpfs): `internal/maintenance` | ok | 191 / 637 | 0 | 4 / 77 | 5 s |
| same, `cmd/riot-maintenance` | ok | 25 / 17 | 0 | 3 / 17 | 1 s |
| same, `cmd/riot-agent-apply` | ok | 26 / 54 | 0 | 0 / 1 | 1 s |
| same, `internal/agent` | ok | 804 / 997 | 0 | 5 / 0 | 43 s |
| `go vet` linux/amd64, linux/arm64, linux/arm (GOARM=7): `internal/maintenance`, `cmd/riot-maintenance`, `cmd/riot-agent-apply`, `internal/agent`, `scripts` | clean | | | | |
| Installer fixtures, `debian:bookworm-slim` (mawk, CI command) | `Ran 103 tests ... OK` | 103 | 0 | 0 | 328 s (loaded PC) |
| Installer fixtures, `debian:trixie-slim` | `Ran 103 tests ... OK` | 103 | 0 | 0 | 401 s (loaded PC) |
| `TestApt_` (`-tags aptfixture`, `--network none`) bookworm (apt 2.6) | PASS, 5 tests | 5 | 0 | 0 | 108 s |
| same, trixie (apt 3.0.4) | PASS, 5 tests | 5 | 0 | 0 | 107 s |
| `maintenance-apt-fixture.sh --disposable-container`, bookworm | exit 0 | | | | needs LF line ends (see below) |
| New CI step (previous helper v2.90.0 built from the tag), bookworm | PASS | 1 | 0 | 0 | 29 s test, 43 s wall |
| same, trixie | PASS | 1 | 0 | 0 | 32 s test, 45 s wall |

Notes on the runs:

- The skips are the platform skips of the repository (Windows) and the root-only or non-root-only tests (`TestRunLimit_PD_AC081_UnreadableForAnotherAccount` skips as root and passes as uid 1000; `TestRollback_PD_AC071_...` skips without `RIOT_PREVIOUS_HELPER`).
- A first race run as root timed out twice at Go's default 10 minutes while four of my containers and other agents' containers ran at once (`cmd/riot-maintenance`, then `internal/agent`, both stuck in `fsync`). Reruns with `-timeout 30m` passed. This is the cause of D2.
- The uid 1000 run used `--tmpfs /tmp` to avoid the same cost. Pass or fail does not depend on it; the root-only tests skip there by design.
- `git archive` on this PC converts text files to CRLF (autocrlf). The installer fixtures and the Go tests cope; `maintenance-apt-fixture.sh` does not (`set: pipefail: invalid option name`), so I ran it from a copy with CRLF removed. That is a property of my copy, not of the commit: the blob is LF (`git show HEAD:...`).
- `gofmt -l` on the committed blobs of every changed `.go` file: clean. `git diff --check origin/main...HEAD`: clean.
- No flaky test seen: every test that failed in a run failed only by timeout under load and passed on the clean rerun. Nothing differed between two runs for logic.

### Verified the developer's claims

| Claim in the report | Result |
|---|---|
| Golden v2 was recorded from unmodified v2.90.0 code | **Confirmed.** I copied `golden_v2_test.go` into a checkout of `origin/main` (no change in `internal/maintenance` or `cmd/riot-maintenance` since v2.90.0) and it passes there. `protocol_extra_test.go` and `golden_v1_test.go` are not in the diff. |
| Windows, race root, race uid 1000, vet x3, installer x2, apt fixtures | Confirmed (table above). Installer count 103 (98 on main, +5). |
| Rollback test: 28 records, 10,455,978 bytes, three runs, outcome success | **Confirmed** on bookworm and trixie with a v2.90.0 binary I built myself from `git archive v2.90.0`: same numbers (`29/30/31` records afterwards). |
| `RIOT_REQUIRE_PREVIOUS_HELPER=1` with a missing binary fails; unset skips | Confirmed: variable unset, path missing: FAIL with a message. Not root: SKIP. |
| Old helper really refuses when limits are raised | **Proven** (see mutation M15b below). |
| CI step runs "as written" | Run as written, locally, on both images (the `git fetch` and `git archive` lines need the remote and could not be run; I replaced them with `git archive v2.90.0` from the checkout). |

## 2. AC coverage audit

The "would it fail" column is a result, not an opinion: I broke the code in a copy (section 3) and ran the tests.

| AC / condition | Status | Tests | Gap |
|---|---|---|---|
| AC-027 v1 and v2 unchanged | COVERED | `TestExecute_PD_AC027_V2Golden` (5 cases + request bytes); `golden_v1_test.go`, `protocol_extra_test.go` untouched | Changing a byte of the v2 output (M5) fails 4 tests. The web half of AC-027 (renamed button) is not in this slice. |
| AC-065 run limit, last 60 min, all modes, limits 6/12/24 | COVERED | `internal/maintenance/rotate_linux_test.go:571` `TestRunLimit_PD_AC065_CountsRunsOfEveryMode`; `rotate_test.go:382` `CountsTheLastSixtyMinutes`; `cmd/riot-maintenance/main_start_linux_test.go:148` `ThirteenthStartsNoCommand` | "Both directories" of the ADD applies from slice 6 (new directory); only the existing directory exists now. `>` instead of `>=` (M1), inclusive window (M10) and counting the future (M11) each fail 3 to 8 tests. QA added: empty history, exactly 60:00 and 60:00 minus 1 ns through the Store. |
| AC-066 classes, pins, order, journal line, temp files | COVERED | `rotate_test.go` (`ClassifyRecords`, 24 cases; `PlanOrderAndPins`; `QuietRunsEvictOnlyOnePatchRecord`), `rotate_linux_test.go` (`QuietRunsEvictNoPatchRecord` 40 real runs; `JournalLinePerDeletion`; `FreshTempFileSurvives`; `ByteLimitsAndPins`) | Unprotecting the last hour (M2) fails 9, unpinning the current archive (M2b) 4, deleting before the journal line (M6) 3, ignoring a journal error (M6b) 3, repair not class P (M8) 4, no summary counted quiet (M9) 2, no temp cleanup on a failed write (M12) 2, deleting a fresh temp file (M13) 4. |
| AC-071 / C25 three old runs fit | COVERED | `TestRollback_PD_AC071_FullHistoryThreeOldRuns` (real v2.90.0 binary), `TestRotate_PD_AC071_LimitsLeaveThreeOldRuns` (arithmetic), `TestRotate_PD_AC066_WorkingRepairIsClassP` | Raising `HistoryPatchRecords` 15 to 18 makes the rollback test fail ("previous helper run 2 of 3 failed: maintenance history capacity reached") and 2 arithmetic subtests fail. Not run: a real systemd start of the new helper after an old one (no systemd in the container). |
| AC-079 hold time 1:45, holds first (C26 holds) | PARTIAL as delivered, COVERED with the QA test | `TestHoldTime_PD_AC079_WorkTimeFitsSlowestHost` (pure), `TestRunLimit_PD_AC079_HoldsPutBackFirst`, `TestStart_PD_AC079_PrerequisiteFailureStopsBeforeTheRequest` | D1: reverting `RunHoldCommand` to the old 90 s split (M14) fails **no** test. The pure function is tested; its use is not. QA test below catches it. Limit check before recovery (M3) fails 5; reading the setting before recovery (M3b) 7. |
| AC-081 parser, resolve table, fault gives 6, missing gives 12 | COVERED | `runlimit_test.go` (`StrictParser` 30+ cases, `ResolveTable`), `runlimit_linux_test.go` (`FaultMeansSix`, 17 file shapes), `main_start_linux_test.go` `StartOrderAndJournal` | Fault giving 12 or 24 instead of 6 (M4, M4b): 31 failing tests each. Fault not logged (M17) 2; limit read after prerequisites (M16) 2; "unreadable" meaning 0 (M18) 2; recovery without prerequisites (M15) 3. |
| AC-081 doctor four states | COVERED (with a note) | `TestDoctor_PD_AC081_FourStates` | The wiring check is a grep of `doctor.go` for one line (brittle, implementation test). The four states themselves are asserted on output. |
| AC-081 installer | COVERED | `test_PD_AC081_*` (5), `TestRunLimit_PD_AC081_InstallerWritesTheDefaultOfTheHelper`, `OneReaderInTheProgramSources` | Pass on bookworm and trixie (mawk). |
| C25 (28 records / 10 MiB) | COVERED | see AC-071 | |
| C26 (hold part) | COVERED | see AC-079 | The agent half (`TestBlocker_PD_AC079_UnfinishedCheckBlocksNothing`) is slice 6. |
| C9 (existing history is read, never trusted) | COVERED | `TestRotate_PD_AC055_ForeignEntriesAreStillRefused`; QA added oversized, mode 0644, foreign owner and empty record | A damaged record refuses `CheckRunLimit` and `Begin` and deletes nothing. |

## 3. Proof by breaking the code

Each row is one change in a copy, then the listed tests on linux/amd64 as root. "Caught" means at least one test failed.

| # | Change | Caught by |
|---|---|---|
| M1 | limit `n >= limit` becomes `n > limit` | 8 failing tests, `CountsRunsOfEveryMode` x5, `FaultMeansSix` seventh run |
| M2 | rotation may delete a record of the last 60 minutes | 9 |
| M2b | rotation may delete the archive of `current.json` | 4 |
| M3 | run limit checked before hold recovery | 5 (`HoldsPutBackFirst`, `StartOrderAndJournal`) |
| M3b | setting read before hold recovery | 7 |
| M4 / M4b | a fault gives 12 / 24 instead of 6 | 31 / 31 |
| M5 | one space in the v2 output footer | 4 (`V2Golden`) |
| M6 | record unlinked before the journal line | 3 |
| M6b | journal error ignored, record still deleted | 3 |
| M7 | hold grace 90 s again | 4 |
| M8 / M9 | repair with `[repair]` counted quiet / no summary counted quiet | 4 / 2 |
| M10 / M11 | window inclusive at 60:00 / records dated in the future counted | 3 / 5 |
| M12 / M13 | no removal of a failed write's temp file / a fresh temp file deleted | 2 / 4 |
| M15 / M16 / M17 / M18 | recovery without prerequisites / limit after prerequisites / fault not logged / unreadable means limit 0 | 3 / 2 / 2 / 2 |
| M15b | `HistoryPatchRecords` 15 to 18 | rollback test FAILS with the real old helper, plus arithmetic tests |
| **M14** | **`RunHoldCommand` back to the old split (90 s grace)** | **nothing** (all of `internal/maintenance` passes). The QA test `TestQA_PD_AC079_RunHoldCommandUsesTheShortGrace` fails it ("SIGTERM after 15.0 s; the short grace gives about 25 s") and passes on the real code ("SIGTERM after 25.0 s"). |

## 4. Edges the developer named, and the rest of the list

| Edge | Finding |
|---|---|
| Limit 24 with 16 recent patch runs | Run limit admits, rotation refuses (`ErrHistoryFull`), nothing deleted, no journal line, no record. Existing tests assert it for 16 patch and for 13 quiet records, and that for every limit 6 to 12 the refusal never happens. I did not find a case where it deletes a recent record. As documented. |
| Odd or missing apt summary lines, another locale | QA test with 13 cases: English nothing, held-back packages, CRLF, one or ten upgraded, a new package, German, no summary, leading space, capital U, error text. Everything unexpected is class patch (safe side). The first summary line wins, as the ADD says. In production the helper runs apt with `LANG=C LC_ALL=C` (`FixedEnvironment`), so another locale cannot occur. I ran the real `apt-get ... dist-upgrade` with no network on apt 2.6.2 and apt 3.0.4 (trixie): both print `0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.`, so apt 3 does not turn every no-op run into class patch. |
| Clock back or forward | Back by a day: all 40 records dated in the future, none counts, `CheckRunLimit` admits at limit 6, rotation takes future records first and the 28-record bound holds. Forward: all records old and deletable; pure tests cover it. |
| Run that crashes before its record is archived | `current.json` unfinished goes through recovery before the limit (M3 proves the order); `CheckRunLimit` counts it once, and not twice beside its archive (existing test). |
| Exactly 60 minutes | Not counted at 60:00:00, counted at 60:00 minus 1 ns (QA test through the Store); a run exactly at the boundary starts. Matches README and ADD. |
| Empty history | Admitted at every limit, no journal line (QA test). |
| Unreadable or oversized record | Oversized (2 MiB + 1), mode 0644, owner 1 and an empty record each refuse `CheckRunLimit` and `Begin`, delete nothing, write no journal line (QA test). Same refusal as the old capacity gate: an operator must look. |
| Two starts at the same moment | The lock is `flock(LOCK_EX|LOCK_NB)` taken before the store; the second gets `ErrBusy` before it reads anything (existing `TestLinuxExclusion`). The count and the `Begin` happen under one lock, so no window for a double admit. Not newly tested at `start` level. |
| Full disk during rotation | On a 96 KiB tmpfs filled to the brim: a start that must delete a record gets through or fails cleanly; a start that deletes nothing fails, loses no record, leaves no `.record-` file, and the next start works once space returns (QA test). |
| Hostile text in the setting file | Quoted and cut to 24 bytes in the journal line (existing test). |

## 5. Changed existing assertions

| Change | Verdict |
|---|---|
| `io_linux_test.go` capacity test: 32 records replaced by 13 quiet records, then `ErrHistoryFull`, final count `HistoryQuietRecords+2` | **Justified.** The 32-record gate is gone by design (AD-006). The test still proves "no record of the last hour is deleted and the run is refused", with all records recent. The byte gate is covered by `ByteLimitsAndPins`. |
| `assert_nothing_recorded`: `/etc/riot-maintenance` may exist but holds only `run-limit.json` | **Justified.** The installer now creates the directory on every apt host. Still asserts no policy, no drop-in, no drop-in directory. |
| `test_EU_AC029_opt_in_growth_is_bounded`: opt-in no longer adds the directory (4 paths to 3), backup count 4 to 5 | **Justified.** The directory and the file exist before the opt-in; the backup holds the new file. `test_EU_AC044_non_dietpi_...` is a plain-versus-listed comparison and is unaffected. Neither change hides a regression. |

## 6. Documentation against behaviour

README, CHANGELOG and `docs/ops/os-maintenance.md` agree with the code on: the default 12 and range 6 to 24; missing file or directory 12; every other fault 6 with one journal line; a start at exactly 60:00 allowed; 28 records and 10 MiB after a run; 15 patch and 12 quiet at a start; deletion order; `maintenance history has no room` (string matches `ErrHistoryFull`); three old runs then the old stop at 32 records or 16 MiB; the `history removed ...` line format (matches the regex test); temp files; `install.sh` creating the file once and never rewriting; four doctor states; 10 s grace and 1:45 of work. The old sentence "never automatically expired or deleted" is replaced; no other file still says it (grep). One inaccuracy, Low:

- Doctor (D3) prints "the next install.sh run as root creates it" on any host with `apt-get`, while the installer creates the file only where detached maintenance is supported (systemd, python3 and the rest). On an apt host without it, the promise is false. README and the ops doc say "apt hosts" in the same loose way.

## 7. Defects and notes

No FAIL-level defect. Severity is my judgement.

**D1 (Low to Medium, test gap): nothing tests that `RunHoldCommand` uses the short grace.** Reproduce: in `internal/maintenance/holds_linux.go` replace `_, grace, drain := SplitHoldTime(remaining)` with the old four lines (`grace := TerminationGrace` ... `drain = remaining / 10`); `go test ./internal/maintenance` passes. The ADD (AD-006) accepts a pure-function test, and `SplitHoldTime` is tested well, so the AC is met on paper; but the bug AC-079 exists for (a slow `apt-mark` killed early, holds left off) would come back unseen. QA test written (section 8). Recommend adding it, or a seam that lets the existing test see the SIGTERM time.

**D2 (Medium risk, CI and developer time, not a code defect): `cmd/riot-maintenance` tests are very slow where `fsync` is slow.** On Docker Desktop's overlay disk the package took 642 s with `-race` as root (the AC-065 test alone 354 s: 66 simulated starts, each about 30 `fsync`s). On tmpfs the same package takes 2 s. Twice it hit the default 10 minute `go test` timeout while the PC was busy. On a hosted runner with a fast disk I expect seconds, and the existing CI job (34 to 49 s for this step) leaves room, but I could not measure a hosted runner. The CI step runs with the default timeout; a `-timeout 15m` on that line would turn a slow-disk day into a pass instead of a panic. Developer machines with Docker Desktop will feel it.

**D3 (Low): doctor and docs say "apt hosts", the installer says "detached maintenance supported".** See section 6. Fix: say "where install.sh sets up detached maintenance", or gate doctor the same way.

**N1 (Info): dead assertion** in `main_start_linux_test.go` (`check` helper): `if len(g.runner.calls) != 12*7-0 && len(g.runner.calls) != 12*7 { t.Logf(...) }` can never fail. Delete it or turn it into an assertion.

**N2 (Info): the first apt summary line decides.** A real change printed after a first "0 upgraded" line would stay class quiet (QA test pins the current behaviour). Only apt writes that section before dpkg runs, so I could not construct it from real output.

**N3 (Info): `CheckRunLimit` and `makeRoom` each read and parse the whole history at every start** (at most 28 records and 10 MiB, bounded by `maxHistoryEntries = 256` names). No issue at these bounds.

### CI step: expected time

Baseline from `gh run view` (read only), job `test-maintenance-boundary` on three recent green CI runs of branches cut from current main: 249 s, 276 s and 384 s total (installer fixtures 181 to 294 s, root race step 34 to 49 s, apt list-age 9 to 17 s). Limit 15 minutes. There is no CI run of this branch yet.

Added by this slice: 5 installer tests (about +10 to +30 s over both images), new race tests in the root step (+15 to +60 s on a fast disk), and the new step: one `git fetch` of a tag, `git archive`, a build of the old helper, a test build, and 29 to 32 s for the test (about 45 s with the container start, measured here under load). I estimate 1.5 to 2.5 minutes for the new step. The job should land at about **7 to 10 minutes**, with at least 5 minutes of margin to the 15 minute limit; the step has its own 6 minute limit. The worst case in the baseline (384 s) plus my upper estimate is about 9.5 minutes. This is an estimate: I could not run on a hosted runner.

## 8. Tests added by QA

File: `C:\Users\Ryan\AppData\Local\Temp\claude\s\375937480115\scratchpad\qa_s1_linux_test.go` (package `maintenance`, `//go:build linux`, header "Added by QA Engineer"). **It is not in the worktree**, because I was told to leave the worktree alone; copy it to `internal/maintenance/qa_s1_linux_test.go` to adopt it. It uses the existing helpers (`newHistoryStore`, `writeHistory`, `historyOpts`). All pass on the commit.

| Test | Covers | Needs |
|---|---|---|
| `TestQA_PD_AC065_EmptyHistoryCountsNothing` | AC-065 empty history, every limit | root |
| `TestQA_PD_AC065_ExactSixtyMinutesThroughTheStore` | AC-065 60:00 and 60:00 minus 1 ns | root |
| `TestQA_PD_AC066_UnreadableRecordsDeleteNothing` (4 cases) | C9 oversized, 0644, foreign owner, empty record | root |
| `TestQA_PD_AC066_ClockJumps` (2) | AC-065, AC-066 clock back by a day | root |
| `TestQA_PD_AC066_OddSummaryLines` (13) | AC-066 class decision | none |
| `TestQA_PD_AC066_FullDiskDuringRotation` (2) | AC-066 / SEC-011 full disk | root, `RIOT_QA_SMALLFS=<tmpfs of 96k>` (`docker run --tmpfs /small:rw,size=96k,mode=0755`) |
| `TestQA_PD_AC079_RunHoldCommandUsesTheShortGrace` | AC-079 D1 | root, `RIOT_QA_FAKE_APTMARK=1`, a stand-in `/usr/bin/apt-mark` that records SIGTERM time (script in `qa_run.sh` beside the file); 35 s |

Run as: `docker run --rm --platform linux/amd64 --tmpfs /small:rw,size=96k,mode=0755 -v <copy>:/src:ro -v qa_run.sh:/qa_run.sh:ro -w /src golang:1.24 sh /qa_run.sh`. Result: 7 test functions, all PASS (35 s, nearly all of it in the grace test).

## 9. Deviations

**From the ADD:** the developer's list of eight deviations holds up against the code: `OpenStoreAt` export, three extra test files, new `ErrHistoryFull` text, no journal line on a successful temp sweep, `secure_file` inside the `MAINT_SUPPORTED` branch, recovery path reads no setting (this is the ADD order), rotation on the existing directory only, the CI step. I found none the report left out. I agree with all eight; none changes behaviour the FRD asks for.

**From the FRD (FR-059, FR-066, DR-19, DR-20, DR-23):** none found. FR-059 (one limit per host from a root-owned file, 12 default, never raised by agent or request) is met by reader, installer and doctor; FR-066 (visible in doctor) is met; DR-19/20 (deletions only of old records, journal line first) are met and proven by M2, M2b, M6, M6b; DR-23 (way back to the previous release) is met and proven by the real-binary test and M15b.

## 10. What I could not verify

- A real hosted GitHub runner: CI time, `fsync` cost, `git fetch` of a tag with `actions/checkout`'s shallow clone.
- A real systemd start of the new helper after an old one, and a real journal (the fixture sends journal lines to a function). Whether journald keeps the line before a deletion on a host with a memory journal is a documented limit, not testable here.
- arm64 and arm binaries run: only `go vet` for them.
- The installer on a real host, with real sudoers and units; the fixtures do not start a real `riot-agent`. I ran no `riot-agent` and touched no live host.
- The agent's own use of the run limit (slice 6), the new directory, and "both directories" counting.
- The security reviewer's file was not read or touched.
- Housekeeping: my scratch directory is shared with other agents' files. I removed and recreated the directories `base`, `qa` and `mut` and the files `win.txt`, `win_v.txt` and `race_root.txt` there without checking whether another agent already used those names. My Docker volumes `riot_s1qa_gomod` and `riot_s1qa_gocache` are removed; no `riot_s1qa_*` container remains.

---

# Second round

**Date:** 2026-12-16
**Checked:** commits `bff2255..72070f0` (code, tests, CI step; `9e51608` after it only changes this report), against the eighth version of the ADD (`2b3f821`, parts marked "amended 2026-12-16").
**Verdict:** PASS WITH NOTES. D1, D2, D3 and N1 are closed. The new rules are covered, and each broke a test when I broke it, with one exception (the numbers of the listing bound, N4). One bound that the developer's tests do not reach (the clock block) is now covered by a QA test.

## R1. Runs

| Run | Result | Pass (top / sub) | Fail | Skip (top / sub) | Time |
|---|---|---|---|---|---|
| Windows `go test -count=1 ./...` | 32 packages ok, 0 failed, exit 0 | | 0 | | `scripts` 67 s |
| golang:1.24, **root**, `-race`: `internal/maintenance` | ok | 202 / 774 | 0 | 5 / 1 | 167 s |
| same, `cmd/riot-maintenance` | ok | 29 / 40 | 0 | 1 / 0 | **2.4 s** (was 642 s) |
| same, `cmd/riot-agent-apply` | ok | 26 / 55 | 0 | 0 / 0 | 30 s |
| same, `internal/agent` | ok | 804 / 997 | 0 | 5 / 0 | 1597 s (overlay disk; not touched by this slice) |
| **uid 1000**, `-race`, `/tmp` on tmpfs: `internal/maintenance` | ok | 198 / 676 | 0 | 9 / 92 | 5 s |
| same, `cmd/riot-maintenance` | ok | 26 / 17 | 0 | 4 / 20 | 1 s |
| same, `cmd/riot-agent-apply` | ok | 26 / 54 | 0 | 0 / 1 | 1 s |
| same, `internal/agent` | ok | 804 / 997 | 0 | 5 / 0 | 43 s |
| CI rollback step as written (now with `RIOT_REPLACE_APT_TOOLS=1` and two tests), bookworm | PASS, 2 tests | 2 | 0 | 0 | rollback 44 s, hold 15.2 s |
| same, trixie | PASS, 2 tests | 2 | 0 | 0 | rollback 26 s, hold 15.0 s |

The installer fixtures were not repeated, as asked. The root run of `cmd/riot-maintenance` kept its directories in the container's `/dev/shm`, which Docker mounts as tmpfs: that is where the new rig puts them, so 2.4 s says nothing about a host without it (the developer measured about 2 minutes for that case; I did not repeat it).

## R2. New and changed tests against the rules, and breaking each rule once

Each change was made once in a copy and the named tests run on linux/amd64 as root. "Caught" means at least one test failed.

| Rule (ADD eighth version) | Tests | Break | Result |
|---|---|---|---|
| **Recent window both ways** (less than 60:00 before or after the clock; one function for the limit and the protection) | `TestRunWindow_PD_AC065_BothSidesOfTheClock`, `TestRunLimit_PD_AC065_ClockBackKeepsTheLimit`, `TestRotate_PD_AC066_AheadOfTheClockIsProtected` (59:59 ahead kept; 60:00 ahead deleted first; refused when the only room is 59:59 ahead), turned-around subtests of `CountsTheLastSixtyMinutes` and `CountsRunsOfEveryMode` | back to "not in the future and under 60 minutes old" (W1) | 11 fail |
| | same | ahead side inclusive at +60:00 (W2) | 5 fail |
| | same | behind side inclusive at -60:00 (W3) | 8 fail |
| **Quiet class by every summary line** (S1-04): `[upgrade]` once and never in repair; a whole-line zero summary in it; no other `A upgraded, B newly installed` line anywhere; no `N not fully installed or removed.` | `TestClassify_PD_AC066_EverySummaryLineCounts` (19 cases) plus the older `ClassifyRecords` table | drop the scan of all lines (C1) | 4 fail |
| | | drop the "not fully installed" line (C2) | 2 fail |
| | | allow `[upgrade]` twice (C3) | 3 fail |
| | | summary matched by prefix, not as a whole line (C4) | 5 fail |
| | | allow `[upgrade]` in a repair record (C5) | 2 fail |
| **Directory listing** (S1-02): temp names never refuse; 256 other names pass, 257 refuse; 1,024 temp names remembered; one function for every reader | `TestRotate_PD_AC066_ManyTempFilesHealThemselves` (8 subtests, including `LatestExtraStart`), `TestRotate_PD_AC055_ForeignEntriesAreStillRefused` | temp names counted into the 256 (L1) | 13 fail |
| | | more than 1,024 temp names refuse (L2) | 5 fail |
| | | the number 256 changed to 257 or 255 (L3, L4); 1,024 to 1,025 (L5) | **0 fail, not caught** (N4) |
| **Record times never before the start** (S1-06): `recordTime` is the later of clock and `started_at` at all 8 sites | `TestRecover_PD_AC079_RecordAheadOfTheClockIsClosed`, `TestExecute_PD_AC079_ClockStepsBackDuringARun` | `recordTime` returns the clock (T1) | 10 fail |
| | | one site back to `w.now()`: recovery (T2), phase save (T3), v2 finalize (T4) | 7 / 3 / 2 fail |

A grep confirms that no `UpdatedAt = w.now()` remains in non-test code.

## R3. Does the 7-hour simulation reach a block, and is the bound tested?

**No.** I ran `TestRunLimit_PD_AC065_FarClockNeverStopsPatching` with `-v`: "42 attempts admitted, 0 refused, longest gap between admitted runs 10m0s". The rotation deletes records that are 60 minutes or more ahead before the clock reaches them, so an attempt every 10 minutes is never refused and the longest gap is the step. The assertion `longest <= 4h40 + step` can therefore never fail. The bound 2 x R / L (R = 28, L = 12: 4 h 40 min, the ADD formula) means something only if a block is entered. The developer says so in the report and names `ClockBackKeepsTheLimit` as the test that enters a block, but that one covers a single block of under 2 hours with 12 records, not the formula with R = 28.

The smallest test that does enter a block: seed R records one minute apart, starting one minute **ahead** of the clock (all recent, so all count), then try every minute for 7 hours on the same rig. It is `TestQA_PD_AC065_ClockBlockIsEnteredAndEnds` (see R8). It asserts that the first attempt is refused and that refusals happen, then that the longest gap between admitted runs is within 2 x R / L. Result on the commit:

| Seeded | First attempt | Admitted / refused (420 attempts) | Longest gap | ADD bound |
|---|---|---|---|---|
| 12 records | refused | 72 / 348 | 1 h 01 min | 2 h |
| 28 records | refused | 72 / 348 | 1 h 17 min | 4 h 40 min |

With the window broken back to the old rule (W1) it fails with "no block was entered: the bound is not tested", so it has teeth. The block ended well inside the bound in both cases: I found no defect in the bound itself. It was untested, not wrong. The steady state is 12 admitted runs per hour, the limit.

## R4. Goldens and rollback

- `golden_v2_test.go` is byte-identical to the file of `bff2255` (empty `git diff bff2255..72070f0`); `golden_v1_test.go` and `protocol_extra_test.go` are unchanged against `origin/main`. In round one the same golden file passed against the v2.90.0 code, and it passes on this commit in every run above. The mutations T1 to T4 left the goldens green (only the clock tests fail), as they must.
- The rollback test passes on bookworm and trixie with a v2.90.0 binary I built myself: 28 records, 10,455,978 bytes, then 29, 30, 31 records after three old runs, outcome success. The CI step now also runs the hold test in the same container (`RIOT_REPLACE_APT_TOOLS=1`); both pass. The step grows by about 15 s.

## R5. The hold test and the seeding

**Hold test, tolerance 13.0 to 17.5 s around 15 s.**
- It has teeth: with `RunHoldCommand` back on the old split the stand-in gets SIGTERM after 10.0 s and the test fails (D1 closed). On the real code it reads 15.0 s on both images.
- Slow runner: I ran it in a container limited to 0.5 CPU with 8 busy loops. SIGTERM came after 15.4 s and the call took 16.0 s, inside the window. The reading starts at the stand-in's own start, so a slow start makes it smaller and a late wake-up (every 0.2 s) makes it bigger. A stall of more than 2 s (low side) or 2.5 s (high side) is needed to fail it; the old split is 3 s from the low edge. I judge it safe for a hosted runner. Residual risk: a stall of the whole container for 2 s. Widening the low edge to 12 s would cost nothing, because the old split gives 10 s.

**Seeding with copied archives.** It still tests real starts where it matters, with two reservations:
- The start under test (limit check, rotation, journal, record) is the real `start` on a real directory of real archives. Two real starts are made in a separate rig and their archives copied with new IDs and times, one quiet and one patch, so both classes appear. The order tests (`HoldsPutBackFirst`, `StartOrderAndJournal`) and the block tests still call the real `start`. I did not repeat the round one mutations M3, M3b, M15, M16 on the seeded rig; the clock mutations above ran on it.
- Differences from 12 real starts: there is no `current.json` from the last seeded run, so the "archived and current" double count and the pin are not exercised by these tests (tests in `internal/maintenance` cover them), and the seeded records have one shape. The `/dev/shm` directory takes `fsync` cost out of the tests, not out of the product code (unchanged).

## R6. Items closed from round one

| Item | State |
|---|---|
| D1, hold grace wiring | Closed: `TestHold_PD_AC079_RunHoldCommandUsesTheShortGrace` (30 s deadline, SIGTERM at 15 s) catches the old split in my copy and runs in the CI step |
| D2, slow tests | Closed: `cmd/riot-maintenance` 642 s to 2.4 s |
| D3, doctor wording | Closed in `doctor.go`: "install.sh run as root creates it on a host where it sets up detached maintenance" |
| N1, dead assertion | Removed |
| Edge cases | Adopted as `TestRunLimit_PD_AC065_EmptyHistoryCountsNothing`, `..._ExactSixtyMinutesThroughTheStore`, `TestRotate_PD_AC066_UnreadableRecordsDeleteNothing`, `..._ClockJumps`, `..._FullDiskDuringRotation` (skips without `RIOT_SMALL_FS`; not run in CI) |

## R7. Notes and defects

No FAIL-level defect.

- **N4 (Low, test gap): the listing numbers 256, 256 and 1,024 are not pinned.** The S1-02 tests use `maxHistoryEntries`, `maxTempNames` and `historyListBatch`, so changing a constant (L3, L4, L5) passes everything. The QA test `TestQA_PD_AC066_ListingBoundsAreTheNumbersOfTheADD` asserts the three literals; it passes on the commit and fails all three changes.
- **N5 (Info): the 7-hour simulation never refuses an attempt** (R3). It proves that patching resumes, not the bound. Drop the 4 h 40 min assertion or keep it beside the QA block test.
- **N6 (Info): `FullDiskDuringRotation` is not in CI.** It needs a 96 KiB tmpfs; I ran it in round one and it passed.

## R8. Tests added in this round (scratch only, not in the worktree)

Directory: `C:\Users\Ryan\AppData\Local\Temp\claude\s\375937480115\scratchpad\s2qa\`

| File | Covers |
|---|---|
| `qa_block_linux_test.go` (package `main`; copy to `cmd/riot-maintenance/`; root) | AC-065 and the clock bound: a block is entered and ends within 2 x R / L, for R = 12 and 28 |
| `qa_bounds_test.go` (package `maintenance`) | AC-066 / S1-02: the literals 256, 256 and 1,024 |

Both pass on the commit. The mutation script is `mutate3.py` in the same directory.

## R9. Not verified in this round

- A hosted runner: the time of the CI step with two tests, and the hold test on a loaded shared runner beyond my 0.5 CPU test.
- `cmd/riot-maintenance` on a host without a tmpfs `/dev/shm`.
- The installer and apt fixtures (not asked).
- Cleanup: my volumes `riot_s1qa2_gomod` and `riot_s1qa2_gocache` are removed and no `riot_s1qa2_*` container is left. Scratch for this round is in `s2qa/` only. The security report was not touched.
