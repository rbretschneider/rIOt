# Implementation Report: PATCH-DASH-001 slice 2, honest list age

Story: PATCH-DASH-001, slice 2 (AD-007, SEC-007, SEC-022; C10, C24). Engineer: Senior Dev Agent. Date: 2026-12-15.
Stack: Go 1.24 module, apt helper `riot-maintenance` (Linux), tests with `go test`, real apt in `debian:*-slim`.

## Completed components

| File | Action | Notes |
|---|---|---|
| `internal/maintenance/refreshscan.go` | create | `ScanRefresh`: failure on error, non-zero exit, interruption, cut output, or a line starting with a marker (both spellings). Linear, bounded by the 256 KiB output cap |
| `internal/maintenance/worker.go` | modify | `ListAge`, seams `ListTimes` and `RestoreListTimes`; both refreshes (own and post-run) are scanned; on failure no stamp, times put back, one output line. Commands, outcome and summary unchanged |
| `cmd/riot-maintenance/main_linux.go` | modify | Production read and restore of both times (no-follow open, owner check, parent directory checked for the stamp), `wireListAge` |
| `.github/workflows/ci.yml` | modify | Fixture step on bookworm and trixie |
| `docs/ops/os-maintenance.md`, `CHANGELOG.md` | modify | Docs and Unreleased entry |
| tests | create | `refreshscan_test.go`, `worker_listage_test.go`, `cmd/riot-maintenance/main_listage_linux_test.go`, `cmd/riot-maintenance/aptfixture_linux_test.go` (tag `aptfixture`) |
| `worker_postrefresh_v1_test.go`, `extra_postrefresh_test.go` | modify | Two pins extended by exactly the AD-007 line (see Deviations) |

## Condition to test

| Condition | Test |
|---|---|
| C10, AC-067 full with partial failure keeps list age | A `TestApt_PD_AC067_FullPartialFailureKeepsListAge`; G `TestWorker_PD_AC067_FullPartialFailureKeepsListAge`, `..._V2RefreshesAreScannedToo`, `..._PostRunRefreshMarkerKeepsListAgeAndSummary` |
| C10 success hook stamp put back | A `TestApt_PD_AC067_SuccessHookStampPutBack` |
| C10 each marker | G `TestScanRefresh_PD_AC067_EachMarkerWithExitZero`, `..._MarkerPlacement`, `..._MarkerMustStartTheLine`, `..._ExitAndInterruptionAreFailures`, `TestWorker_PD_AC067_EveryMarkerStopsTheStamp`, `..._CutOutputStopsTheStamp`, `..._RefreshExitFailureRestoresAndKeepsItsOutcome` |
| C24 new message style | A `TestApt_PD_AC067_NewMessageStyleKeepsListAge` (trixie asserts `Warning:` appears); G `TestScanRefresh_PD_AC067_NewMessageStyleSpelling`, `TestWorker_PD_AC067_NewMessageStyleStopsTheStamp` |
| Fault before the change | A `TestApt_PD_AC067_FaultBeforeTheChange`: unreachable source, `apt-get update` exits 0, the old worker logic (exit 0 means stamp) leaves a 60-day-old list age at "now" |
| Complete refresh still stamps | A `TestApt_PD_AC067_CompleteRefreshStillStamps`, G `..._CompleteRefreshesStampAndRestoreNothing` |
| Put back failure / unread times / never started | G `..._PuttingBackFailsOnlyInTheOutput`, `..._UnreadTimesAreNotGuessed`, `..._RefreshThatNeverStartedRestoresNothing`, `..._NoSeamsStillWithholdTheStamp` |
| Safe opening, links, owner, stamp absent | L `TestListAge_PD_AC067_*` (8 tests, including `TestWireListAge_PD_AC067_WiresTheStampAndBothSeams`) |
| Bounded scan | `TestScanRefresh_PD_AC067_ScanIsBoundedByTheOutputLimit` |

Mutation check: with the scan result ignored (always stamp), the fixture fails on trixie (lists directory time moved to now).

## Test results

- Windows: `go build ./...` ok; `go test -count=1 ./...` 31 packages ok, 0 failed (before and after).
- `go vet ./...` clean on Windows and with `GOOS=linux`; also `GOOS=linux go vet -tags aptfixture`.
- Linux container (golang:1.26 image, `-race`, no network): `internal/maintenance` ok 35.2s, `cmd/riot-agent-apply` ok, `cmd/riot-maintenance` ok. 28 new `PD_` tests pass there; the baseline before the change was also green.
- Fixture on debian:bookworm-slim (apt 2.6.2) and debian:trixie-slim (apt 3.0.4), mawk image, `--network none`: all 5 test functions and 4 subtests PASS on both. Raw output: see the transcript of the run; every line is `--- PASS`.
- Containers were named `riot_s2_*` and all removed (`--rm`).

## Deviations from the ADD

1. The refresh failing with a non-zero exit (post-run refresh) now also ends the stored output with the AD-007 line, because the ADD counts a non-zero exit as a marker. Two existing pins changed by exactly that line: `TestWorker_DR_AC002_V1PostRefreshRecordPinned` (case "post-run refresh fails") and `TestPostRefreshV2_DR_AC025_OutputAndSummaryBounds`. Both files are in ADD section 4. If the architect wants silence on a non-zero exit, the change is one condition in `settleListAge`.
2. List-age code lives in `main_linux.go` (next to `touchDirNoFollow`), not in a new file; `wireListAge` was added so the fixture tests the production wiring.
3. Putting back uses `futimes` (microsecond resolution); a restored time can be above the original by under 1 microsecond, because the conversion rounds up. That does not matter for an age in days.
4. The real-apt fixture covers v1 only. v2 shares `executeApt` and `runPostRefresh`; its scan is covered with fakes (`..._V2RefreshesAreScannedToo`).
5. Linux tests ran on `golang:1.26` (present locally), not `golang:1.24` (CI); `go.mod` says 1.24.0.

## Notes for QA

- `listAgeNotReset` is one line starting with `\n`; the post-run line follows `[post_refresh]`.
- A host whose own refresh is partly failed by another program (apt-daily) can still move the times.
- The listing of restores treats an unreadable or unsafe stamp directory as "cannot restore" and says so in the output; nothing is restored then.
- Reaches a host only after `install.sh` re-run as root.
