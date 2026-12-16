# Implementation Report: PATCH-DASH-001 slice 3 (Agent data)

**Story ID:** PATCH-DASH-001, slice 3 of ADD section 12.1
**Engineer:** Senior Dev Agent
**Date:** 2026-12-15
**Branch:** `feat/patch-dash-s3-agent-data` (cut from `main` at 0f1cc00)
**Detected stack:** Go 1.24 (`go.mod`), chi v5 and pgx v5 server, Go agent. No frontend or server file is touched by this slice, so the frontend and database specialists are not active. Test runner: `go test` with testify.

## Completed Components

| File | Action | Notes |
|---|---|---|
| `internal/models/telemetry.go` | MODIFY | `PendingUpdate.Source` and `.Security`; `UpdateInfo.CheckFailed`, `.Platform`, `.PatchActions`; `PatchActionList` (lenient decoder, always encodes as an array); constants and limits; `CleanUpdateText`; `UpdateInfo.LimitReported` (AD-011) |
| `internal/models/telemetry_patchdash_test.go` | CREATE | model and limit tests |
| `internal/agent/collectors/updates.go` | MODIFY | strict row parser, suite and security rules, `check_failed` for apt and dnf, `platform`, `LimitReported` call, command seam `runOut` |
| `internal/agent/collectors/listsfresh.go` | MODIFY | `listsAssess` returns the refresh time that the freshness decision used; `last_check_time` comes from it |
| `internal/agent/collectors/updates_patchdash_test.go` | CREATE | collector tests |
| `internal/agent/collectors/testdata/apt_list_upgradable_apt2.6.2.txt`, `..._apt3.0.4.txt` | CREATE | recorded `LC_ALL=C apt list --upgradable` stdout, Debian 12 (apt 2.6.2) and Debian 13 (apt 3.0.4), local `file:` archives, no network |
| `internal/agent/extra_updaters.go` | MODIFY | `patchActionTable`, `derivePatchActions`, cached `helperCapabilities`, `stampPatchActions` |
| `internal/agent/telemetry.go` | MODIFY | one call: `a.stampPatchActions(ctx, v)` |
| `internal/agent/doctor.go` | MODIFY | `reportPatchActions` (section "Patch Actions"), called for Linux hosts with `apt-get` |
| `internal/agent/patch_actions_data_test.go` | CREATE | agent tests |
| `README.md`, `CHANGELOG.md` | MODIFY | updates-collector row, new "Updates report details" section, Unreleased entries |

No file outside ADD section 4 was modified, apart from the test files, testdata and the two documents that section 4 names for every slice. `internal/maintenance`, `cmd/riot-maintenance`, `internal/agent/commands.go`, `internal/server` and `internal/models/os_update_params.go` are untouched.

### Behaviour in short

- **Per-package details (AD-010).** One `apt list --upgradable` per cycle, as before, now with `LC_ALL=C`. A row gets `current_ver` from `[upgradable from: X]`, `source` (the suite text as apt printed it, `stable,stable-security` when several archives offer one version) and `security`: `yes` when any suite ends in `-security`, `no` when every suite is known and none is, absent otherwise. Suite `unknown` or empty gives neither value. `is_security` is true exactly when `security` is `yes`. The security total looks at the suite only.
- **last_check_time.** apt: the refresh time that `listsAssess` (the freshness function) used, the later of the lists directory and the success stamp, in UTC; absent when the lists directory cannot be read. dnf: the time of a `dnf check-update` that exited 0 or 100.
- **check_failed.** `apt list --upgradable` exit non-zero or not runnable; `dnf check-update` with an exit other than 0 and 100 or not runnable. A failed `dnf --security` query also sets it (security flags would otherwise be a guess).
- **platform.** `proxmox_ve` when `pve-manager` has status `install` in the `dpkg --get-selections` output the collector already reads.
- **patch_actions.** `[]` on every apt and dnf host today. An action is listed only when the helper lists its request version (3 check, 4 security_only, 5 selected) AND the agent can send it. `patchActionTable` has `agentSends: false` for all three, because slice 3 adds no code that writes such a request. Slices 6, 9 and 10 flip their entry. Other package managers send no key. The helper answer comes from `--capabilities` through its existing seam and is cached for ten minutes on the existing stat signature.
- **doctor.** New "Patch Actions" section: per action, whether the helper accepts it and whether this agent sends it, plus the exact list the next report carries. It runs only `--capabilities`.
- **Limits (AD-011, agent side).** At most 1,000 rows, security rows first when there are more (`keepSecurityRows`, added in review); name, versions and source cleaned and cut to 128 characters; held lists 1,000 names of 128 characters; known `platform` and `patch_actions` values only. Totals (`pending_updates`, `pending_security_count`) are counted before the cut. The same function, `UpdateInfo.LimitReported`, is meant for the server's ingest in slice 4.

### Cost and limits of what was added

| Concern | Answer |
|---|---|
| New apt command per cycle | **None.** `apt list --upgradable` is the same single command. No `apt-get`, `apt-mark`, `apt-helper` or `dpkg` option is added. Test `TestCollectAPT_PD_AC003_RunsTheSameCommandInTheCLocale` asserts exactly one apt command and no `apt-get` |
| Package lock or root | None. `apt list` and `dpkg --get-selections` are read-only; the helper probe is `riot-maintenance --capabilities`, which needs no root |
| Added commands per 10 minutes | One `--capabilities` exec (5 s limit, 256-byte output limit) per host, only when the helper or its policy files change or the ten-minute cache expires |
| Added size per host (measured) | 200 realistic pending packages: 20,278 bytes before, 32,704 after, **62.1 bytes more per package, 12,426 bytes more per report**. ADD estimate: about 90 per package |
| Bound at the limits | 1,000 rows of four 128-character strings: at most 700 KB (ASCII, about 650 per row, as in the ADD). Worst possible text, 128 characters that JSON writes in six bytes (`<`): below 3.3 MB for the rows and 4.7 MB with both held lists full (measured by QA), which is below the agent's 6 MiB body guard. Held lists: 262,200 bytes for 1,000 names of 128 characters in one list; the ADD's 256 KB is the same figure without JSON quotes and commas. Stored for 30 days like the rest of the report |
| Retries | None |

## Test Summary

Names follow `Test<Unit>_PD_AC0NN_...` (ADD 8.1). Sub-tests carry `[AC-0NN]`.

| AC | Test file | Tests (sub-tests) | Status |
|---|---|---|---|
| AC-001 apt line gives both versions, source, security yes (also several suites, name containing `-security`) | `collectors/updates_patchdash_test.go` | `TestParseAptUpgradable_PD_AC001_ReportsBothVersionsSourceAndSecurity` (3, with recorded apt 2.6.2 and 3.0.4), `..._SeveralOriginsAreOneRow`, `..._OnlyTheSuiteDecidesSecurity` | PASS |
| AC-002 unknown suite or missing installed version reads as not known | same | `TestParseAptUpgradable_PD_AC002_UnknownValuesStayEmpty` (7), `..._NoiseIsNotARow` | PASS |
| AC-003 failed check is not zero (agent side; the Can't tell state is slice 4 and 5) | same | `TestCollectAPT_PD_AC003_FailedCheckIsNotZero` (4), `TestCollectAPT_PD_AC003_RunsTheSameCommandInTheCLocale`, `TestCollectDNF_PD_AC003_OnlyExitZeroOrOneHundredIsACheck` (5) | PASS |
| AC-004 fresh lists 60 days old report that time (agent side) | same | `TestApplyListsFreshness_PD_AC004_LastCheckTimeIsTheTimeFreshnessUsed` (4) | PASS |
| AC-010 old and new reports and servers interoperate (data side) | `models/telemetry_patchdash_test.go` | `TestUpdateInfo_PD_AC010_NewFieldsAreOptionalBothWays` (3) | PASS |
| AC-011 limits and bounded size (agent side; the server's ingest is slice 4) | `models/telemetry_patchdash_test.go`, `collectors/updates_patchdash_test.go` | `TestCleanUpdateText_PD_AC011_CutsToOneHundredTwentyEightCharacters` (4), `TestLimitReported_PD_AC011_RowsTotalAndText` (8), `TestLimitReported_PD_AC011_HeldListsPlatformAndActions`, `TestUpdateInfo_PD_AC011_EncodedSizeStaysWithinTheStatedBound` (3), `TestCollect_PD_AC011_AgentAppliesTheIngestLimits`, `TestParseAptUpgradable_PD_AC011_AddedBytesPerRowAreMeasuredAndBounded` | PASS |
| AC-052 version matrix (agent and helper; server and web parts are later slices) | `agent/patch_actions_data_test.go`, `models/telemetry_patchdash_test.go` | `TestDerivePatchActions_PD_AC052_...` (6), `TestPatchActionTable_PD_AC052_ThisAgentSendsNoNewActionYet`, `TestStampPatchActions_PD_AC052_...` (6), `TestHelperCapabilities_PD_AC052_...`, `TestReportPatchActions_PD_AC052_...` (5), `TestCollectAll_PD_AC052_...`, `TestPatchActionList_PD_AC052_...` (2 tests, 12 sub-tests) | PASS |
| AC-054 hostile text is cleaned (agent side; rendering is slice 5) | `models/telemetry_patchdash_test.go` | `TestCleanUpdateText_PD_AC054_RemovesControlAndBidirectionalCharacters` (11), plus two `[AC-054]` sub-tests in `TestLimitReported_...` | PASS |
| AC-074 Proxmox platform (item fields only; row text and dialog are slice 5) | `collectors/updates_patchdash_test.go` | `TestCollectAPT_PD_AC074_ProxmoxPlatformFromTheSelectionsAlreadyRead` (5) | PASS |

AC-005 to AC-009, AC-012 to AC-051 (except the parts above), AC-053, AC-055 to AC-073 and AC-075 to AC-079 belong to other slices.

Counts: 26 new test functions and 92 sub-tests, all passing, on Windows and in the Linux container with `-race`.

## Test Run Output

Baseline before any change: `go build ./... && go test ./...` green.

New tests only (Windows), `go test -count=1 -v -run "PD_" ./internal/agent ./internal/agent/collectors ./internal/models`: 26 `--- PASS` top-level, 92 sub-test `--- PASS`, 0 FAIL.

Full suite (Windows), `go test ./...`, after the change:

```text
ok  	github.com/DesyncTheThird/rIOt/cmd/riot-signer
ok  	github.com/DesyncTheThird/rIOt/internal/agent	46.324s
ok  	github.com/DesyncTheThird/rIOt/internal/agent/collectors	15.673s
ok  	github.com/DesyncTheThird/rIOt/internal/extraupd	3.566s
ok  	github.com/DesyncTheThird/rIOt/internal/logbudget
ok  	github.com/DesyncTheThird/rIOt/internal/maintenance	4.659s
ok  	github.com/DesyncTheThird/rIOt/internal/models
ok  	github.com/DesyncTheThird/rIOt/internal/redact
ok  	github.com/DesyncTheThird/rIOt/internal/releasekey
ok  	github.com/DesyncTheThird/rIOt/internal/resilient
ok  	github.com/DesyncTheThird/rIOt/internal/server	2.291s
ok  	github.com/DesyncTheThird/rIOt/internal/server/auth
ok  	github.com/DesyncTheThird/rIOt/internal/server/ca
ok  	github.com/DesyncTheThird/rIOt/internal/server/commands	1.784s
ok  	github.com/DesyncTheThird/rIOt/internal/server/db	0.251s
ok  	github.com/DesyncTheThird/rIOt/internal/server/events	0.856s
ok  	github.com/DesyncTheThird/rIOt/internal/server/expect	2.606s
ok  	github.com/DesyncTheThird/rIOt/internal/server/handlers	9.324s
ok  	github.com/DesyncTheThird/rIOt/internal/server/ingest
ok  	github.com/DesyncTheThird/rIOt/internal/server/middleware	1.218s
ok  	github.com/DesyncTheThird/rIOt/internal/server/notify	1.070s
ok  	github.com/DesyncTheThird/rIOt/internal/server/oidc
ok  	github.com/DesyncTheThird/rIOt/internal/server/partition	0.702s
ok  	github.com/DesyncTheThird/rIOt/internal/server/probes	1.094s
ok  	github.com/DesyncTheThird/rIOt/internal/server/quota	0.503s
ok  	github.com/DesyncTheThird/rIOt/internal/server/scoring	0.697s
ok  	github.com/DesyncTheThird/rIOt/internal/server/storage	0.212s
ok  	github.com/DesyncTheThird/rIOt/internal/server/summary	0.879s
ok  	github.com/DesyncTheThird/rIOt/internal/server/updates
ok  	github.com/DesyncTheThird/rIOt/internal/server/websocket	0.943s
ok  	github.com/DesyncTheThird/rIOt/scripts	76.614s
```

31 packages ok, 0 failed (packages without test files omitted). `go vet ./...`, `GOOS=linux go vet ./...` and `GOOS=darwin go vet ./...`: no output (clean). No linter configuration exists in the repository besides `go vet` and `gofmt`; the changed files are `gofmt`-clean (checked with line endings normalised, because the Windows checkout is CRLF).

Linux (container `riot_s3_*`, `golang:1.24`, `--network none`, source mounted read-only, `-race`): see "Linux container run" below.

### Linux container run

Containers `riot_s3_*`, image `golang:1.24` (Go 1.24.13), `--rm --network none`, repository mounted read-only, host module cache read-only.

| Run | Result |
|---|---|
| `go test -race -count=1 -v -run "PD_" ./internal/agent ./internal/agent/collectors ./internal/models` | 26 top-level tests pass, 0 fail |
| `go test -race -run "PD_\|Extra\|Doctor\|CollectAll\|Capabilit\|EU_" ./internal/agent` | `ok  internal/agent 81.6s` |
| `go test -race ./internal/agent/collectors` (whole package) | `ok  internal/agent/collectors 104.2s` |
| `go test -race ./internal/models` and without `-race` | `ok` |
| `go test -count=1 -skip "TestGROWTH\|TestCL_" ./internal/agent` (branch) | `ok`, exit 0 |
| `go test ./internal/agent` complete, with `-race` (timeout 420 s and 600 s) and without (timeout 800 s) | **did not finish inside the timeout, no test failed.** The completed tests print no FAIL. The time goes to the `TestGROWTH_*` offline-buffer tests and the `TestCL_*` docker-update tests, which write BoltDB files and wait on timers; the slowest took 120 s under `-race` while the Docker VM was shared with another job |

The `TestGROWTH_*` and `TestCL_*` groups touch no file this slice changes. On the unmodified base (a `git archive` of 0f1cc00) `TestGROWTH_AC060_BufferByteCapEvictsOldest` alone takes 40.6 s in the same container without `-race`, so the slowness is not caused by this slice. The same package passes in full on Windows in 46 s. A complete green run of `./internal/agent` on Linux inside the container remains open: run it where CI runs it (`make test-go` with `-race`) or with a larger `-timeout`.

## Deviations from ADD

1. **`patch_actions` needs the agent as well as the helper.** AD-010 derives it from helper versions 3, 4 and 5 only. Slice 3 adds no code that sends those requests, and the task says to report only what the agent really supports, so each entry also needs `agentSends`. Today every host reports `[]`. A helper that already accepts version 3 therefore still reads as "R3, helper lacks it" in the server's terms until slice 6 flips the entry. Honest, but not what the ADD wording gives.
2. **dnf also gets `source` and `security`.** AD-010 describes the details for apt only; section 5.1 allows "suite or repository". For dnf `source` is the repository and `security` is `yes` or `no` from the existing `--security` query (absent when that query failed). dnf `current_ver` stays empty.
3. **A failed `dnf check-update --security` sets `check_failed`.** The ADD names only `dnf check-update`. Without it the security total would read 0 for a failed query. The direction is conservative (Can't tell).
4. **Cleaning removes a wider set than "control and bidirectional".** `CleanUpdateText` drops Unicode categories Cc, Cf (all bidirectional controls and zero-width characters, byte-order mark), Zl, Zp and invalid UTF-8. Slice 4 must call the same function so the server and agent agree. A row whose name is empty after cleaning is dropped (still in the total).
5. **Shared limits live in `internal/models/telemetry.go`, not a new file.** ADD section 4 names only that file for the models.
6. **Seam `runOut` and four commands routed through it.** `apt list --upgradable`, `dnf check-update` (twice), and, for hermetic tests, `dpkg --get-selections`, `dpkg-query` and `rpm -qa` now run through one injectable function in `collectors/updates.go`. Arguments, order and results are unchanged. Only `apt list` gets `LC_ALL=C`.
7. **Own capabilities cache instead of `extraRootFacts`.** `extraRootFacts` also runs `systemctl show` and reads the policy file. Reusing it would add those two probes to every apt host every ten minutes. `helperCapabilities` caches only the `--capabilities` answer with the same key and TTL.
8. **`listsFreshness` is kept as a thin wrapper of the new `listsAssess`** so that the existing tests (including `patchflow_qa_test.go`) compile unchanged.
9. **Behaviour change in `pending_security_count` on apt** (suite only; the old code counted any line containing `-security`, including package names). Stated in the CHANGELOG.
10. **Rows over the 1,000 limit are cut in apt's order.** The ADD says "the rest are dropped". On a host with more than 1,000 pending packages, security rows can fall in the cut. Their number is still in `pending_security_count`. Putting security rows first would be easy and is not done because the server's rule has no such order. Architect decision needed if wanted.

## Notes for QA

- Recorded apt output was produced by `record_apt.sh` (not committed; scratch) in `debian:bookworm-slim` (apt 2.6.2) and `debian:trixie-slim` (apt 3.0.4): three `file:` archives built with `dpkg-deb` and hand-written `Release` files, one package offered by both main and security (`gamma/stable,stable-security`), one in an archive without `Suite` (`delta/unknown`), `g++` and `libfoo++1`. Both versions printed the identical format. `WARNING: apt does not have a stable CLI interface` goes to stderr and is not read.
- A fixture for the apt 3 line form `Output-Version "30"` is not needed for `apt list`; that setting changes `E:`/`W:` prefixes of refresh output (slice 2), not this listing.
- `riot-agent doctor` shows the new section; try with a helper that has `request-versions=1,2` and with the capabilities answer unreadable.
- `patch_actions` is `[]` on every apt and dnf host; seeing a populated list is a bug until slice 6.
- Not tested here, by design: a real `apt list --upgradable` against a real host. No live host was contacted and `riot-agent` was never executed.
- No new environment variable, no new collector name, no migration, no new dependency, no new sudoers line.
- Slice 6 must change `parseCapabilities` (it accepts exactly two lines) at the same time as the helper's `--capabilities` text. Until it does, a helper that prints more lines reads as unreadable and the agent reports `[]`, which is the safe direction.
