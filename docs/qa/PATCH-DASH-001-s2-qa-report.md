# QA Report: PATCH-DASH-001 slice 2, honest list age
**Story ID:** PATCH-DASH-001 (slice 2: AD-007, SEC-007, SEC-022, C10, C24)
**QA Engineer:** QA Agent (Opus 5.5)
**Date:** 2026-12-15
**Branch:** feat/patch-dash-s2-list-age, commits after 0f1cc00
**Verdict:** PASS WITH NOTES

No production code was changed by QA. One low defect (QA-S2-01) and several notes are open. None blocks the slice.

---

## Test Run Summary

| Run | Result |
|---|---|
| Windows, `go build ./...`, `go vet ./...` | clean |
| `GOOS=linux go vet ./...`, and `-tags aptfixture` for `cmd/riot-maintenance` | clean |
| Windows, `go test -count=1 -v ./...` | 31 packages ok, 2979 top-level tests and 6455 with subtests passing, 0 failing, 111 skipped (Linux-only tests skip on Windows) |
| Linux container `golang:1.24` (the CI image), `-race`, as root: `internal/maintenance`, `cmd/riot-maintenance`, `cmd/riot-agent-apply` | ok, 221 top-level passing, 0 failing, 3 skipped (top level: `RealNamespace` and the opt-in known-defect probe; one more in a subtest) |
| Same, as uid 1000 | ok, 219 passing, 0 failing, skips only where root is needed (owner change, `LatestExtraStart`) |
| Real-apt fixture, CI step commands verbatim, `debian:bookworm-slim` (apt 2.6) and `debian:trixie-slim` (apt 3.0) | `PASS` on both: 5 test functions and 4 subtests each |
| Release targets built (and vetted with tests) for `cmd/riot-maintenance` | linux amd64, 386, arm64, armv7, armv6 ok. darwin amd64/arm64 and windows amd64 compile (stub) |

Coverage percentages were not produced. Flaky tests: none seen (every run above ran once; the Windows suite and the Linux suites each ran green twice across the session).

QA added 13 test functions (about 20 cases), all green; one opt-in probe skips by default (QA-S2-01).

## AC Coverage Audit

The slice claims AC-067 only.

| AC ID | Status | Tests covering it | Gap |
|---|---|---|---|
| AC-067 part 1: exit 0 with one unreachable repository, outcome as today, list age not reset | COVERED | `TestApt_PD_AC067_FullPartialFailureKeepsListAge`, `..._SuccessHookStampPutBack` (real apt, both images); `TestWorker_PD_AC067_FullPartialFailureKeepsListAge`; QA: `..._QA_EachRefreshPutsBackItsOwnBeforeValue` | none after QA additions |
| AC-067 part 2: same with a changed message wording | COVERED | `TestApt_PD_AC067_NewMessageStyleKeepsListAge` (trixie asserts that `Warning:` really appears); `TestScanRefresh_PD_AC067_NewMessageStyleSpelling` | bookworm cannot print the new style; the test still runs there and passes |
| v1 and v2, own and post-run refresh | COVERED | `..._V2RefreshesAreScannedToo`, `..._PostRunRefreshMarkerKeepsListAgeAndSummary`; QA: `..._V2EachRefreshPutsBackItsOwnBeforeValue` | the real-apt fixture is v1 only (report deviation 4); v2 shares `executeApt` and `runPostRefresh` |
| Stored result of a fully successful run unchanged | COVERED after QA | The pinned v1 tests; QA: cross-version dump (below) and `..._QA_CleanRunRecordIsIdenticalWithSeamsWired` | the engineer's tests compared only the non-output fields |

Every mutation below was caught by a named test. Each test would fail if the AC were broken, apart from the three survivors in the engineer's suite that QA closed (M01, M06, M07, M13).

## Mutation Results

Each mutation was applied alone to a copy of the tree in a `golang:1.24` container (root), the suite `./internal/maintenance ./cmd/riot-maintenance` run, then the copy restored. Nothing in the worktree was changed.

| ID | Change | Result with the engineer's tests | Result with QA tests |
|---|---|---|---|
| S01 | scan never reports a marker | killed (11 tests) | killed |
| S02 | non-zero exit ignored | killed `..._ExitAndInterruptionAreFailures` | killed |
| S03 | runner error ignored | killed | killed |
| S04 | interrupted ignored | killed | killed |
| S05 | cut output ignored | killed (scan and worker) | killed |
| S06 | carriage return not a line end | killed `..._MarkerPlacement` | killed |
| S07 | leading blanks not trimmed | killed `..._MarkerPlacement` | killed |
| S08 to S16 | each of the 9 marker prefixes removed, one at a time | each killed | killed |
| S17 | prefix match anywhere in the line | killed `..._MarkerMustStartTheLine` | killed |
| W01 | own refresh always stamps | build error in the first form, then killed (`CutOutputStopsTheStamp`, `EveryMarkerStopsTheStamp`) | killed |
| W02 | post-run refresh always stamps | killed (`PostRunRefreshMarker...`) in the second form | killed |
| W03 | settle never reports failure | killed | killed |
| W04 | restores the zero value | killed | killed |
| W05 | no output line | killed | killed |
| W06 | times never read | killed | killed |
| W07 | clean refresh never stamps | killed | killed |
| W08 | unread times restored anyway | killed `..._UnreadTimesAreNotGuessed` | killed |
| W09 | refresh that never started is still scanned | killed `..._RefreshThatNeverStartedRestoresNothing` | killed |
| W10 | post-run refresh not settled (no restore, no line) | killed (the two pins, V2 bounds) | killed |
| W11 | own refresh not settled | killed | killed |
| W12, W13 | scan result ignored at the own or the post-run refresh | killed | killed |
| M01 | `wireListAge(&worker)` removed from `runWith` | **SURVIVED** | killed by QA `TestRunWith_PD_AC067_QA_CallsWireListAgeOnTheWorker` |
| M02 to M04 | one of the three seams not wired | killed `TestWireListAge_...` | killed |
| M05 | `O_NOFOLLOW` removed | killed (links test) | killed |
| M06 | owner check of a directory removed | **SURVIVED**: masked, the stamp check still refused | killed by QA `..._StampOrPeriodicDirectoryOfAnotherOwnerIsRefused` |
| M07 | owner check of the stamp removed | **SURVIVED**: masked by the directory check | killed by the same QA test |
| M08 | stamp kind check removed | killed | killed |
| M09 | new stamp gets stamp time instead of the earlier directory time | killed | killed |
| M10 | times set to now | killed | killed |
| M11 | directory not restored | killed | killed |
| M12 | stamp read from the directory | build error, then killed `ReadsBothTimes` | killed |
| M13 | `O_DIRECTORY` removed | **SURVIVED**: the `fstat` kind check hides it, but a FIFO would block the root helper | killed by QA `..._FifoInPlaceOfTheListsDirectoryIsRefusedWithoutBlocking` |
| M14 | stamp not restored | killed | killed |
| M15 | restore errors dropped | killed | killed |
| M16 | `O_NONBLOCK` removed from the stamp open | not run | killed by QA FIFO test (10 s guard) |
| M17 | stamp kind and owner check both removed | not run | killed |

Fixture mutations (real apt, both images, compiled test binary with the change): scan result ignored (killed on bookworm and trixie, not only trixie as the report says), `RestoreListTimes` not wired (killed on both), stamp not restored (killed on both: `without a success hook, stamp present before: true`, and both `SuccessHookStampPutBack` cases).

## Test Quality Findings

1. **False coverage found and closed.** Before QA, three mutations survived (M01, M06 and M07 together, M13). The production wiring in `runWith` had no test at all: removing the call left every test green while the installed helper would have run with no stamp, no read and no restore. QA added an AST test that `runWith` calls `wireListAge(&worker)` and does not set `TouchLists` itself.
2. The owner tests were masked: with a wrong owner for both directories, either check alone gave the error. QA's test (root only) gives the stamp and the periodic directory a foreign owner separately.
3. Every worker restore test used a single "before" value for both refreshes. A worker that read the times once and used that value at the post-run refresh would have passed. QA's sequenced reader checks that each refresh puts back its own value, for v1 and v2, for all three orders (both fail, own fails, post-run fails).
4. `sameMoment` truncates to microseconds, so it cannot see the direction of the rounding in report deviation 3 (see QA-S2-03).
5. The v1 pin `TestWorker_DR_AC002_V1PostRefreshRecordPinned` was changed by exactly the AD-007 line (confirmed below).
6. The fixture tests use a hand-made hook `stockStampHook`; this equals the Debian hook text, and is checked in both images with and without it. Fine.

## Adversarial Findings

Probed, with the result:

| Probe | Result |
|---|---|
| Marker mid-line, with `\r`, at the very end without newline, after a 100 KB line, after CRLF | caught (existing tests) |
| Marker at the cut of the output | the runner sets `Truncated` on any loss, the scan fails closed. Caught |
| Other apt styles: `Warning:` / `Error:` spellings, `quiet "2"` | caught on trixie with real apt. `APT::Color=1` was tried on trixie: apt prints no escape codes into a pipe, so colour cannot hide a marker |
| A name that looks like a marker (`Hit:1 http://x/Err:2 E: W: Failed to fetch`, `Errata:`, `Errors:`) | not a marker. Caught |
| Real stdout and stderr interleaving: 150 real `apt-get update` runs through the real runner on trixie, unreachable source | 450 lines with a marker word, 0 not at the start of a line, 0 missed refreshes. A reorder between the two pipes at a write boundary is possible in theory (see N4) but was not seen |
| Stamp is a symlink, lists or periodic directory a symlink | refused, target untouched (existing tests) |
| Stamp is a directory, regular file in place of the lists directory | refused (existing and QA tests) |
| Stamp or lists directory is a FIFO | **no test before**. QA added both. Refused, no block (guarded by `O_NONBLOCK` and `O_DIRECTORY`; each was mutation-tested) |
| Stamp or periodic directory owned by another user | QA test (root only): refused, target untouched |
| Missing lists directory at restore | error, and the stamp is still put back (QA test) |
| Stamp vanished during the refresh | not recreated, no error (QA test) |
| Failed restore | output line only, outcome unchanged (existing test) |
| Time far in the past or future | epoch, 1965 and 2030 round-trip. **A time beyond 2262 is put back wrong: QA-S2-01** |
| Post-run refresh after a good first refresh and after a bad first refresh | covered by the QA sequenced tests (v1 and v2) |
| Request version 2 | covered with fakes; no real-apt fixture |
| Bounded growth | the scan is linear over at most 256 KiB, no new file, no retry. The new output line is one line per failed refresh, at most two per run, inside the existing output cap |

Open findings:

- **QA-S2-01, low: a lists directory time outside 1678 to 2262 is put back as another time.** `setTimes` goes through `time.UnixNano`, which overflows. Reproduce on a 64-bit Linux host or container:
  `RIOT_QA_KNOWN_DEFECTS=1 go test -count=1 -run KnownDefect ./cmd/riot-maintenance` shows `put back as 1901-12-13 ... want 2300-01-02`.
  A real host does not have such a time (it needs a clock set to the year 2300 or later), and the wrapped value is in the past, which makes the lists look older, so the direction is safe. Fix when convenient: build the `Timeval` from seconds and microseconds directly. The test is in `cmd/riot-maintenance/main_listage_qa_64bit_linux_test.go`; it skips unless `RIOT_QA_KNOWN_DEFECTS=1`, so the build stays green.

## Judgement of the deviations in the report

1. **Failing post-run refresh now ends the stored output with the AD-007 line (two pins changed).** QA reproduced the change by running the same eight scenarios against the worker at 0f1cc00 (`git archive`) and this branch, and diffing the full record JSON, including every intermediate stored record. Result:
   - Five scenarios, including the plain success, the success with the reboot class, `security` mode, a clean refresh with `W: Skipping acquire` and `N:` lines, and a clean post-run refresh: **byte-identical**, intermediate records too. The record of a fully successful run is the same as on main.
   - Three scenarios differ, and only in `output` (and in the number of stamps, which is the point): the post-run refresh that fails with an error, **the own refresh that fails with an error (not named in the report)**, and exit 0 with markers.
   - Outcome, exit code, summary, phases, commands and record count are equal in all three.
   Does that fit "the stored results of Patch everything stay the same"? Yes, for what the requirement protects: outcome, exit code, summary and commands. The text of `output` gains one line only when a refresh failed, and the ADD itself counts a non-zero exit as a marker and asks for that line. The report names only the post-run case; the own-refresh case (a failed refresh now ends `...[refresh]\nE: ...\n[lists_stamp] a package list failed; list age not reset\n`) follows the same rule and QA pinned it with `..._QA_OwnRefreshExitFailureEndsOutputWithTheLine`. If the architect wants silence on non-zero exit, `settleListAge` needs one condition for both sites and both pins and this QA test change together. Verdict on the deviation: acceptable.
2. **List-age code in `main_linux.go`, with `wireListAge`.** Acceptable. It is what made the fixture test the production wiring, but note it left the single call in `runWith` unprotected (M01). Closed by QA.
3. **`futimes` microsecond rounding: the report says a restored time can be below the original, so lists never look newer. This is the wrong way round.** `syscall.NsecToTimeval` adds 999 ns before it divides ("round up to microsecond"), so a restored time is up to 999 ns **later** than the original. Harmless: it is far below any threshold the agent uses, and it never equals "now" after a refresh. The comment and report text should say "up to 1 microsecond later". See QA-S2-03.
4. **The fixture covers v1 only.** Acceptable, see above.
5. **Tests ran on golang:1.26, not 1.24.** QA ran on the CI image `golang:1.24` (go 1.24.13).

**Can other code misread the new line?** QA looked for readers of the run output. The agent copies `rec.Output` into a command result and truncates it (`command_lifecycle.go`, `maintenance.go:218`); the server stores and shows it as text; `install.sh` checks only that `output` is a string of at most 256 KiB, and `parseRecord` only its length, which `appendBounded` keeps. Nothing parses the text, matches `[lists_stamp]`, or counts lines. The line is ASCII. The earlier `[lists_stamp]` line (failed stamp) is a different text with a different shape, and nothing separates them by parsing either. No misreading found.

## Notes (non-blocking)

- **QA-S2-02.** If the success stamp is unusable (a link, a directory, a wrong owner, or the periodic directory unreadable), `read()` fails as a whole, so after a failed refresh **nothing** is put back, not even the lists directory time, which `restore` could still have done. The output says "not read before the refresh". Result: in that one situation the directory time stays at "now" and the list age is reset, as on main. It needs root to create such a stamp, and Debian ships a regular root-owned file, so the exposure is small; a follow-up could read the directory time first and restore it on its own.
- **QA-S2-03.** Report and code comment say that the put-back time can be lower. It is higher by less than 1 microsecond (deviation 3). Doc fix only.
- **QA-S2-04. Indented lines count.** The scan trims leading blanks, so a repository's text on an indented continuation line (apt prints a server's reason text there) that starts with `E:` or `Err:` counts as a marker. Real markers are never indented, so trimming adds only the false-positive path: a hostile or broken mirror can keep a host's list age from resetting. That is the safe direction, matches the stated principle of the ADD ("a false marker only leaves the lists looking older") and costs the badge a "Can't tell" after 7 days, with Patch everything still working. No change requested.
- **N4 (theory).** The runner copies stdout and stderr in two goroutines into one buffer. If apt wrote a partial stdout line and the stderr marker landed between its two halves, the marker would sit mid-line and be missed. Not seen in 150 real runs. Treat as a residual risk of the line-start rule; the only mitigation, matching anywhere in a line, would make repository names and URLs trigger it (S17).
- Output of a failed refresh is placed where it happened; a later phase's output can push it out of the stored window when the record is truncated in the middle. The protection (no stamp, put back) is not affected, only the one informational line. The post-run line is always last (the V2 pin shows it).
- 32-bit hosts: Go's `syscall.Stat_t` has 32-bit seconds there, so a time after 2038 cannot be read or restored correctly. This is the same limit as the existing stamp, not new.
- The helper still reaches a host only after `install.sh` is re-run as root.

## Tests Added by QA

| File | Test | Covers |
|---|---|---|
| `internal/maintenance/worker_listage_qa_test.go` | `TestWorker_PD_AC067_QA_EachRefreshPutsBackItsOwnBeforeValue` (3 orders) | AC-067, C10 |
| same | `TestWorker_PD_AC067_QA_V2EachRefreshPutsBackItsOwnBeforeValue` (2 orders) | AC-067, C10 |
| same | `TestWorker_PD_AC067_QA_OwnRefreshExitFailureEndsOutputWithTheLine` | AC-067, deviation 1 |
| same | `TestWorker_PD_AC067_QA_CleanRunRecordIsIdenticalWithSeamsWired` | AC-067 |
| `cmd/riot-maintenance/main_listage_qa_linux_test.go` | `TestListAge_PD_AC067_QA_FifoInPlaceOfTheStampIsRefusedWithoutBlocking` | AC-067 |
| same | `..._QA_FifoInPlaceOfTheListsDirectoryIsRefusedWithoutBlocking` | AC-067 |
| same | `..._QA_StampOrPeriodicDirectoryOfAnotherOwnerIsRefused` (root only) | AC-067 |
| same | `..._QA_RestoreTriesTheStampWhenTheListsDirectoryIsGone` | AC-067 |
| same | `..._QA_RegularFileInPlaceOfTheListsDirectoryIsRefused` | AC-067 |
| same | `..._QA_StampRemovedDuringTheRefreshIsNotRecreated` | AC-067 |
| same | `..._QA_FarPastAndFarFutureTimesAreRestoredAsRead` (epoch, 1965, 2030; builds on 32-bit) | AC-067 |
| same | `TestRunWith_PD_AC067_QA_CallsWireListAgeOnTheWorker` | AC-067 |
| `cmd/riot-maintenance/main_listage_qa_64bit_linux_test.go` | `..._QA_KnownDefectTimeBeyondYear2262` (opt-in) | QA-S2-01 |

Commit: `9e3b141 [PATCH-DASH-001] test: QA probes for the list age ...`. The cross-version dump and the interleave probe were scratch work and are not committed.

## Deviations from the ADD

- None that change the design. Deviation 1 of the report (the line for a non-zero exit, own refresh as well as post-run) follows AD-007's own marker table. Deviation 3 states the rounding the wrong way round (QA-S2-03).
- The ADD (AD-007) says "Times are set through a descriptor opened without following links, after an owner check". Implemented, and mutation-tested.

## Deviations from the FRD

None. AC-067's two clauses hold on real apt 2.6 and 3.0.

## What could not be tested

- Any live host, `install.sh` re-run as root, or the root helper end to end (`runWith` needs systemd, the real state directory and apt locks). It is pinned by shape only (M01).
- The GitHub Actions runner itself: QA ran the CI step's commands by hand, with a scratch directory for `RUNNER_TEMP`.
- Execution on 32-bit and arm: the helper and its tests were built and vetted for 386, arm (v6, v7) and arm64, and run on amd64 only.
- Ubuntu, Raspbian and DietPi apt versions, translated apt output (the helper forces `LC_ALL=C`), and `apt-daily` running at the same moment as the helper.
- Real apt on a v2 run with the extra updater (the fixture is v1).
- Memory and timing on a Pi: the scan is linear over at most 256 KiB (the engineer's bound test takes well under a second here).

## Verdict Rationale

**PASS WITH NOTES.** AC-067 has real-apt and fake-runner coverage on both apt generations, every mutation of the scan, the restore and the wiring is now caught by a named test, the record of a fully successful run is byte-identical to main, no other code parses the new line, and all suites are green on Windows and on Linux as root and as a normal user. QA found and closed false coverage in the production wiring, the owner checks and the per-refresh restore value. The remaining items are one low defect that a real host cannot reach (QA-S2-01), one asymmetry in an unusual root-made situation (QA-S2-02), a wrong rounding sentence in the report (QA-S2-03) and a design-intended false-positive path (QA-S2-04). Follow up when convenient; no re-review is needed.
