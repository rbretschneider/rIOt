# QA Report: PATCH-DASH-001 slice 9 (Security only)

**Story ID:** PATCH-DASH-001, slice 9
**QA Engineer:** QA Agent
**Date:** 2026-12-16
**Branch / base:** feat/patch-dash-001 worktree, started at 8d8fb4f; QA commits on top
**Verdict:** FAIL

The code is safe: the mutation runs found no hole in the safety rules (what gets installed, the
limits, the proof, the refusals, the stop handling). It fails on the texts. The result texts of
ADD 6.5 and FR-031, FR-036 and FR-058 are not what the worker writes, and the developer's tests
assert the written wording, so they do not see the gap. Four items (DEF-1 to DEF-4) are
deviations from the FRD.

---

## 1. Test run summary

| Run | Result |
|-----|--------|
| Windows `go test -count=1 ./...` (before QA tests) | 32 packages ok, 0 FAIL |
| Windows `go test -count=1 ./internal/maintenance/planrun ./internal/agent` (with QA tests) | both ok |
| `go vet ./...` on windows/amd64, linux/amd64, linux/arm64, darwin/arm64 | no output (clean) |
| `go vet -tags aptfixture ./...` GOOS=linux; `-tags qadefects` planrun | clean |
| Linux `-race`, golang:1.26, root: maintenance, planrun, cmd/riot-maintenance, models, server/commands, server/handlers, server/updatesview | EXIT=0, all ok (maintenance 349.7s, planrun 3.6s, handlers 66.2s) |
| Linux `-race` `./internal/agent/...` | EXIT=0: agent 1911.9s ok, agent/collectors 96.7s ok |
| Web `npx tsc --noEmit` | exit 0 |
| Web `npm run lint` | not run: no `lint` script in `web/package.json` |
| Web vitest | 152 files, 2691 tests passed |
| Web `vite build` | ok |
| planrun real-apt fixtures, bookworm-slim | 6 of 6 PASS (AC031, AC033 x2, AC052, AC075, AC077 stop at every command 747s) |
| planrun real-apt fixtures, trixie-slim | 6 of 6 PASS, exit 0 |
| QA real-apt fixtures (4), bookworm-slim and trixie-slim | 4 of 4 PASS on both |
| Previous helper (v2.90.0 built from tag) against the new history, in debian:bookworm-slim | PASS: FullHistoryThreeOldRuns, PreviousHelperNeverSeesARealCheckRecord, PreviousHelperNeverSeesASecurityOnlyRecord, RunHoldCommandUsesTheShortGrace |
| Slice 8 library fixtures, PostgreSQL tests, installer fixtures | not run (told to skip the first; the others are outside slice 9) |

Flaky tests: none seen. The QA tests were run twice.

---

## 2. Findings (defects)

Severity: Major means an FRD or ADD text requirement is not met; Minor means a gap that does not
change what is installed.

### DEF-1 (Major): the result texts of ADD 6.5 are not the ones the worker writes

- Code: `internal/maintenance/planrun/steps.go` `nothingSummary` (line 372) and `installedSummary` (line 388).
- Steps: run a host where the proof says none is left; run a host where updates are left out.
- Expected (ADD 6.5): "Nothing to do. No security updates are available." and "M security updates were not installed. Use Patch everything." and "Installed N packages. M security updates were not installed. Use Patch everything."
- Actual: "No security updates are available." (no "Nothing to do."), "Nothing was installed. 2 updates were left out: ..." and "Installed 2 security updates. 1 other update was left out: ...".
- The developer's tests assert these wordings, so there is false coverage. Red test, deliberately failing: `worker_qa_defects_test.go` DEF-1 and DEF-2 (tag `qadefects`).
- Good: the claim is never made unproven. "No security updates are available." appears only when `NoneAvailableProven()` is true (mutation A4 and A5 caught), never beside a left-out update, and a left-out update is a notice on the dashboard (W1 caught).

### DEF-2 (Major): no way to install the left-out updates is named (FR-036, AC-077 as written in the FRD)

- Code: same two functions. Neither result ends with "Use Patch everything."
- Actual real output: "Nothing was installed. 2 updates were left out: kernel or GPU: ... ." with nothing about what Ryan can do.

### DEF-3 (Major): the installed result does not list the version changes (FR-031, AC-029)

- Code: `installedSummary`. It says only a count ("Installed 2 security updates.").
- Expected (ADD 6.5): the first line lists up to 10 `name old -> new`, then "and N more".
- The plan with versions exists in the record (`rec.Plan`) but never reaches `result_msg`, which the dashboard shows. Red test: DEF-3.

### DEF-4 (Major): the "Security lists from" line is never produced; the key sentence stands alone (FR-036, SEC-013, ADD 6.5)

- Code: `SecurityLists.Sources()` exists in `internal/maintenance/plansupport.go` but nothing outside tests calls it (grep shows no caller). `extraSentences` (steps.go line 350) never prints it.
- The key sentence is written as a bare fragment: "signing key not named in the apt source." or "this apt version does not report signing keys." with no subject. It even follows a proven "No security updates are available." as an unexplained fragment.
- "Not counted as security: ..." has no reason in parentheses.
- Red test: DEF-4.

### DEF-5 (Minor): R11 for Security only tells Ryan to select packages

- Code: `internal/models/patch_refusal.go` line 47, used from `worker.go` `refused()`. Text: "This also needs: helper-lib. Select them too, or use Patch everything." Security only has no selection. The FRD wants "Use Patch everything." only.
- Mutation D4 (change the text) survived: no test. Red test: DEF-5.

### DEF-6 (Minor): a held but current family member that keeps a family out is not named (FR-058)

- Code: `LeftOut.Detail` is never printed by `leftOutText`. Result: "needs the rest of its family: zfsutils-linux" with no note that zfs-dkms is held or pinned. Red test: DEF-6.

### DEF-7 (Minor): documentation duties of ADD 12.4 are only partly done

`docs/ops/os-maintenance.md` lacks several sentences that ADD 12.4 rule 27 assigns to slice 9. Missing or not found: Security only needs every repository reachable and an unreachable one makes the host "Can't tell"; a held member blocks its family also when current, and Patch everything upgrades a family in part; DKMS and ZFS need Patch everything; the `quiet "2"` setting; moved apt directories except on DietPi; adding `Signed-By` on apt 3 and its absence; the rebuilt Raspberry Pi packages (the result text exists, the docs do not); lock holder pid -1. For the technical writer.

### Test hygiene notes (no behaviour defect)

- The AC numbers in the developer's test names (AC060 to AC064, AC075 to AC080) are a local sequence and do not match the FRD/ADD numbers.
- Vacuous tests: `TestRun_PD_AC076_APackageCountOverTheLimitIsRefusedBeforeAnyDownload` (`worker_test.go:564`, does not test 110 against 111) and `TestRun_PD_AC033_NothingNamesWhatIsLeftOutInsteadOfSayingNone` (`worker_test.go:353`). Replaced by my boundary tests.
- `TestExecuteAction_PD_AC064_ASecurityOnlyCommandNeverTakesTheRecoveryDoor` (`security_only_test.go:216`) tests only `isNewModeUpdate`; mutation B15 survived it and is now caught by my blocker test.
- The AC077 stop fixture accepts outcome error, success and interrupted alike. The real-apt fixture proves a healthy host, not an honest record. My scripted tests now check the record.

---

## 3. AC coverage audit

"Mutation" means I changed a copy of the code and the named test went red. "QA" means the test is mine.

| AC / condition | Status | Tests | Proof of failure when broken / gap |
|----------------|--------|-------|------------------------------------|
| AC-028 button, dialog, nothing sent before confirm | COVERED | UpdateActions.security.test.tsx (sends nothing, then exact `{mode: "security_only"}`) | W7, W8, W9 caught |
| AC-029 result lines, ok / failed / interrupted | PARTIAL | worker_test.go, security_only_test.go, QA: `TestMapSecurityRecord_PD_AC029_QA_...`, `TestApt_PD_AC029_QA_...` | Record to result text covered (B12, B13 caught). Text content wrong, see DEF-1 to DEF-4. Failed mark restore keeps `installed`: A11 caught only by the Docker fixture |
| AC-031 only security packages installed | COVERED | `TestApt_PD_AC031_...` (real apt, 2 distros), library fixtures | A3 caught |
| AC-032 held / kernel / GPU left out and named | COVERED | QA `TestRun_PD_AC032_QA_...`, fixture AC033 | A20 caught |
| AC-033 none only when proven; R13 | COVERED (logic), PARTIAL (text) | QA AC033 tests, fixtures AC033 x2 | A4, A5 caught; text per DEF-1/4 |
| AC-034, AC-035 availability and the old-agent / old-helper reasons | COVERED | updatesview and agent tests | the changed AC-035 assertion is justified (section 5) |
| AC-036 repair offer on the dashboard | COVERED | UpdateActions.security.test.tsx | W5, W6, W10 caught |
| AC-040 refresh strict; post-run refresh failure | COVERED | QA `TestRun_PD_AC040_QA_...` (3 variants), fixture AC052 | A1, A2 caught |
| AC-045 package proof; needs another package named | COVERED | QA `TestRun_PD_AC045_QA_...`, library `TestTarget_PD_AC045_QA_PackageLimitsAreExact` | A13 caught; the R11 wording see DEF-5 |
| AC-049 to AC-052 plan record, recovery, missing record, failed refresh | COVERED | agent QA `TestRecoverInterruptedCommands_PD_AC051_QA_...`, fixture AC052 | B18, B25 caught after my tests |
| AC-057 100 / 101 left-out names, exact count, 10 names in a message | COVERED | QA `TestRun_PD_AC057_QA_...` | A30 caught |
| AC-060 only plain names after the verb | COVERED | QA `TestRun_PD_AC060_QA_...` | |
| AC-061 busy R6, moved lists directory, DietPi cache | COVERED | QA scripted tests and `TestApt_PD_AC061_QA_...` x2 | A21 caught |
| AC-062 closed parameters | COVERED | `TestSecurityOnly_PD_AC068_ParametersAreClosed...` | B3b, B16b caught |
| AC-063 stop, timeout, recovery | COVERED | QA AC077 stop tests, AC063 agent tests | A7, A8 caught after my tests |
| AC-064 blocker from an older run | COVERED | QA `TestExecuteAction_PD_AC064_QA_...` | B15 caught after my test |
| AC-070 110 / 111 packages; second refresh needs 7 minutes | COVERED | QA `TestRun_PD_AC070_QA_...` x2 | A13, A15, A29 caught |
| AC-071 previous helper after rollback | COVERED | `TestRollback_PD_AC071_...` run in a container | passed |
| AC-075 held or pinned family member | COVERED (logic), PARTIAL (text) | QA, fixture AC075 | DEF-6 |
| AC-076 journal before the run (C18) | COVERED | QA scripted and `TestApt_PD_AC076_QA_...` | A18 caught |
| AC-077 stop at every command; rebuilt packages | COVERED | fixture AC077 (both distros), QA stop tests, rebuilt-packages test | |
| AC-078 unsafe records directory | COVERED | agent QA | B5 caught |
| AC-079 proof confirms only while its section is open | PARTIAL | QA test AC079 | mutation A19 survived: the gate is not observable through the worker; the library tests cover it |
| AC-080, AC-081 bulk-patch refuses the new mode; R order | COVERED | handlers tests | C1 to C8 caught |
| SEC-001 dialog first focus, SEC-002 closed set, SEC-010, SEC-013, SEC-017, SEC-021 | COVERED except SEC-013 | | SEC-013 (source line) is DEF-4 |
| C17 held member, C18 journal, C19 / C23 old apt keys, C27, C28, C30, C31 unfinished list, C34 moved lists | COVERED | QA scripted tests plus the real-apt QA fixtures | |

Without a real test (or with false coverage): the exact 110 / 111 and 100 / 101 boundaries (developer tests vacuous), R11 text for Security only (D4 survived), the stop honesty of the record (developer test accepts any outcome), and the `RestoreMarks` failure through the worker (only in my Docker fixture). All now have a QA test except R11 wording, which is in the red DEF-5 test.

---

## 4. ADD 12.4 duties

| Duty | Status |
|------|--------|
| R13 for "no archive row" | OK, QA tested |
| Limit 110 packages, time limits from `planbudget` | OK |
| "No security updates" only under the AD-003 rule | OK (A4, A5) |
| At most 100 left-out names | OK (A30 and QA) |
| State rebuilt Raspberry Pi packages; docs on held and pinned members | Result text exists; docs missing (DEF-7) |
| `installed` written in one place | OK (AST test). The "closed section" gate is not observable through the worker (A19 survived) |
| RestoreMarks error keeps `installed` | OK, real-apt fixture, mutation A11 caught there |
| List times read before `RefreshLists` and put back after every error; AD-007 scan | OK (A1, A2) |
| `ParseRequest` / `ParseInbox` v3 to v5 | OK; the `plan_unwired` tests were changed on purpose |
| Docs duties | PARTIAL (DEF-7) |

## 5. Changed existing assertions

All were justified, none weakened to pass: capabilities now `1,2,3,4`; `security_only` moved from the violation lists to the valid mode lists, with new violation cases added; availability AC-035 now gives `CodeAgentTooOld` for a `[check]`-only list, which follows from the `agent_security_only` marker; sudo call-site rename `runDetachedCheck` to `runDetachedPlan` with the count unchanged; plan-unwired tests still refuse v5 and `packages`; marker entries added.

## 6. Edge cases

| Case | Result |
|------|--------|
| 110 vs 111 packages | 110 installs, 111 is R16 with both numbers (QA test) |
| 100 vs 101 left-out names | count exact; 100 names kept; text lists 10 then "and N more" |
| Held or pinned family member | family left out and named; the held current member is not named (DEF-6) |
| Multi-arch pair | covered by library fixtures and the scripted world; no worker defect |
| Refresh fails halfway | refused, nothing changed, list times put back (fixture AC052). Post-run refresh failure keeps `installed` (QA) |
| Markers with exit 0 | refused (QA, three variants) |
| Agent stop mid-run | interrupted, not a refusal, honest text before and after the install (QA) |
| Recovery | missing plan record is reported as unknown outcome and never re-run (QA) |
| Run limit | held (A29, QA) |
| Version mixes (old agent with new server, old helper) | R2 versus R3 told apart by the marker; previous helper test passes |

## 7. CI step check

The changed step "Real apt plan library fixtures" was extracted and run with a fake docker and fake go. With `set -o pipefail`: all pass exits 0; fail, skip, subtest skip, five passes (floor is 6), crash and nothing exit 1; a FAIL line with six PASS lines exits 1. With pipefail removed, a crash and a hidden FAIL exit 0. So pipefail is load-bearing and present, skips are caught by the `--- SKIP` grep, and the minimum pass count is enforced. My four added `TestApt_` fixtures raise the count above the floor, which stays satisfied.

## 8. Mutation results

Worker and library: 30 mutations. After my tests only A19 (section gate) and A24 (quiet output not cut) and A26 (stop check after post-refresh) survive; the other 27 were caught, A11 only by the Docker fixture. Agent: B1 to B25 caught after my tests (B3, B16 re-run as B3b and B16b). Server and models: C1 to C8 and D1 to D3, E1, E2 caught; D4 (R11 text) and C2 (reboot-auth bypass, likely equivalent) survived; E3 (capabilities) is a Linux-only test. Web: W1 to W13 except W11 caught (W11 is an equivalent change). Survivors that matter are listed in the findings above.

## 9. Tests added by QA (all committed locally)

| File | Covers |
|------|--------|
| `internal/maintenance/planrun/worker_qa_test.go` | AC-032, 033, 040, 045, 057, 060, 061, 063, 070, 075, 076, 077, 079; C17, C18, C23, C31, C34 |
| `internal/maintenance/planrun/apt_fixture_qa_linux_test.go` (tags linux, aptfixture) | AC-029, AC-061 x2, AC-076 on real apt |
| `internal/agent/security_only_qa_test.go` | AC-029, 051, 063, 064, 078 |
| `internal/maintenance/planrun/worker_qa_defects_test.go` (tag qadefects, red on purpose) | DEF-1 to DEF-6; run with `go test -tags qadefects -run QADefect ./internal/maintenance/planrun` |

Commits: b5f30cf and 500b2ed, on top of 8d8fb4f.

During this work one of my own fixtures was wrong (dpkg cannot read its database with the odd journal file in place); I fixed the test, not the product.

## 10. Deviations

- From the ADD: result texts of 6.5 (DEF-1 to DEF-4), R11 for Security only (DEF-5).
- From the FRD: FR-031, FR-036, FR-058 (DEF-2, DEF-3, DEF-4, DEF-6).

## 11. Verdict rationale

FAIL: the implementation deviates from the FRD (four Major text defects) and the developer's tests assert the wrong text. All tests that exist are green and no safety defect was found.

## 12. Action required

1. `planrun/steps.go` `nothingSummary`, `installedSummary`: use the ADD 6.5 texts; add "Use Patch everything." to every left-out result (DEF-1, DEF-2).
2. `installedSummary`: list up to 10 `name old -> new`, then "and N more" (DEF-3).
3. `extraSentences`: print "Security lists from: ..." using `SecurityLists.Sources()`; give the key sentence a subject; give "Not counted as security" its reason (DEF-4).
4. `models/patch_refusal.go:47`: Security only R11 must not say "Select them too" (DEF-5).
5. `leftOutText`: print `LeftOut.Detail` so a held or pinned member is named (DEF-6).
6. Change the developer's text assertions to the ADD wording; the six red tests under the `qadefects` tag show the expected shape and can become normal tests.
7. Docs per DEF-7 (technical writer).

## 13. Not run

Slice 8 library fixtures, PostgreSQL tests, installer fixtures, the web lint (no script). Nothing else.
