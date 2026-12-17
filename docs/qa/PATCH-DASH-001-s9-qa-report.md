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


---

# Round 2 (fix round 1, commit f017412)

**Date:** 2026-12-17
**Verdict:** FAIL (one new Major defect, DEF-8, from FRD AC-049; everything the fix round was asked to close is closed)

DEF-1 to DEF-7 and the security conditions C35 to C39 are fixed and tested. The round-1 report missed one more text requirement, which I found this round while comparing the ADD 6.5 table line by line: the two "failed after the install" texts. It is a deviation from FRD AC-049, so the verdict stays FAIL until it is fixed. Nothing else blocks.

## R2.1 Runs

| Run | Result |
|-----|--------|
| Windows `go test -count=1 ./...` at f017412 | EXIT=0, no FAIL |
| Windows `go test ./internal/maintenance/planrun` with my new tests | ok |
| `go vet ./...` windows/amd64, linux/amd64, linux/arm64, darwin/arm64; `-tags aptfixture` linux; `-tags qadefects` | clean |
| Linux `-race -count=1 -timeout 40m`, golang:1.26, root: maintenance 352.6s, planrun, cmd/riot-maintenance, agent 1557.0s, agent/collectors 94.3s, models, server/handlers 69.9s, server/updatesview | EXIT=0, all ok |
| Web `tsc --noEmit` | exit 0 |
| Web vitest | 152 files, 2694 tests passed |
| Web `vite build` | ok |
| planrun real apt, `-test.run TestApt_`, bookworm-slim and trixie-slim, run quietly | 12 of 12 PASS on each (stop at every command 530s) |
| Previous helper built from tag v2.90.0, bookworm-slim | 4 of 4 PASS |
| Previous helper built from tag v2.91.0, bookworm-slim | 1 of 1 PASS |
| Slice 8 library fixtures, PostgreSQL tests, installer fixtures, web lint (no script) | not run |

Flake found: `TestApt_PD_AC076_C35_...` failed on both distros (2 of 2) when the host was heavily loaded (a `-race` run, a mutation loop and vitest ran at the same time): "dpkg: error processing package slow-a (--configure): package is in a very bad inconsistent state". It passed 6 of 6 times when run alone, three at once, or in the quiet full run. The cause is the fixture: `stopInstallHost` cancels a fixed 4 seconds after the install starts and assumes dpkg is then inside the postinst. On a slow runner dpkg can still be unpacking, and a dpkg that is killed while unpacking leaves a package that needs a reinstall, not a configure. This is a test fragility, not a product defect (Minor, N-1).

## R2.2 DEF-1 to DEF-7 against the exact ADD 6.5 wording

I ran the worker through the scripted world and read the real text for each case.

| DEF | Wording now | Verdict |
|-----|-------------|---------|
| DEF-1 | `Nothing to do. No security updates are available.`; with rebuilt packages `Nothing to do. No security updates are available for the packages that could be compared.` Never beside a left-out update | Fixed. Mutations R1, R2 caught |
| DEF-2 | `1 security update was not installed. Use Patch everything.`; with M=0 and a dropped list `A security list was not counted, so there may be more security updates. Use Patch everything.`; all held: `They are held on this host.` | Fixed. R3, R4, R10 caught. One variation: for exactly one held update it reads `It is held on this host.` (ADD says `They are held`). Accepted, Minor |
| DEF-3 | `Installed N packages: name old -> new, ...`, ten then `and N more`; with M left out `Installed N packages. M security updates were not installed. Use Patch everything.` and the list on the second line | Fixed. R5, R6 caught |
| DEF-4 | `Security lists from: SRC (KEY).`, `Not counted as security: SRC (signing key not named or not the distribution's).`, `Not compared: N packages are rebuilt by the Raspberry Pi repository. Use Patch everything for their updates.`, `Now marked as manually installed: NAMES.` | Fixed. R7, R9, R15 caught; the marks sentence R16 caught only by the real-apt fixture (`TestApt_PD_AC029_QA_...`), checked by building the mutant and running it on bookworm. R8 (the line with sources but no key) survives: no test for that one form, Minor |
| DEF-5 | R11 for Security only: `Nothing was installed. This also needs: X. Use Patch everything.` | Fixed. R13 caught. R13 text also carries `Reason:`, R14 caught |
| DEF-6 | `Not installed: held: held-b; kernel or GPU: linux-image-...` and a family member in brackets, also a current held member | Fixed. R11 caught. The example in ADD 6.5 writes `kernel/GPU` and `ZFS: zfsutils-linux (zfs-dkms is held)`; the worker writes `kernel or GPU` and `needs the rest of its family: x (detail)`. Wording differs from the example only |
| DEF-7 | ops doc, CHANGELOG, README | Fixed: the sentences of ADD 12.4 rule 27 for slice 9 are there (reachable repositories and Can't tell, held members, DKMS and ZFS, quiet "2", Signed-By, rebuilt Raspberry Pi packages, pid -1, going back a release) |

My six formerly red tests: the `qadefects` tag is removed and they run in the normal suite. The diff of `worker_qa_defects_test.go` is only the header comment; every assertion is unchanged, none weakened. In `worker_qa_test.go` the developer changed seven assertions, all to the new wording and in the direction of the ADD (prefix `Nothing to do.`, `1 security update was not installed. Use Patch everything.`, R13 prefix plus `Reason:`, and the stop text now also requires the marks sentence and no `Use Check now to see`). Not weakened.

## R2.3 Judgement of the two changes to my QA tests

1. `TestSecurityOnly_PD_AC063_QA_ATimeoutIsNotVerified...` replaced by `..._ADeadlineHandsTheRunBackAsDetachedAndInventsNoResult`. Justified. The old test required the agent to write a timeout result when its own wait ended while root may still be installing; the security review (S9-03) is right that this invents a result root may contradict. The new test asserts Detached, no status and no step, and mutation S5 (back to a made-up result) is caught. What still protects the user is the recovery path: a missing record gives "ended without a validated terminal result; packages may have changed; use Repair package state" (mutation S16 caught), and `TestRecoverPlanCommand_..._ARunThatEndedWithoutAResult...` in my file is unchanged and green.
2. `failMarksHost` closes the lock descriptors of the apt-mark command it does not run. Justified and correct: the real host closes them after each command (`cmd/riot-maintenance`), the double did not, and the leaked descriptors kept the dpkg lock in the test process. The test still fails when marks are not reported (mutation R16 on bookworm).

## R2.4 Security conditions C35 to C39

| Condition | Real test | Fails when reverted |
|-----------|-----------|---------------------|
| C35 (install without a pty) | argv golden `TestPlanArgv_PD_AC060_InstallListIsExactlyTheDesignedOne`; real apt `TestApt_PD_AC076_C35_...` | S1 caught on Windows by the golden; the mutant built into the real-apt fixture fails on bookworm with `processes are still alive after the run returned: [dpkg 327 sleep 329]`. This one passes quietly on both distros; see the flake above |
| C36 (kept-back update is "not installed", never "not part of the security set") | `TestRun_PD_AC077_S902_...`, real apt `TestApt_PD_AC077_C36_...` | S2 and R12 caught |
| C37 (agent waits longer than the longest run; a failed wait is detached) | `TestSecurityOnly_PD_AC063_S903_TheAgentWaitsLongerThanTheLongestRun`, my deadline test | S3, S4, S5 caught |
| C38 (marker mode; new mode recovered from plan records only; second look) | `TestRecoverInterruptedCommands_PD_AC051_S904_*` x3, `TestMarkerMode_...` | S6, S7, S8, S9 caught |
| C39 (rollback to v2.91.0) | `TestRollback_PD_AC071_V291After...` with a real v2.91.0 binary; CI runs v2.90.0 and v2.91.0 and counts passes | Passed with real binaries. It is a documented effect (Check now needs the one root step after a Security only record), not a code fix. The test asserts both the refusal ("unknown field", directory unchanged) and the documented step |

S9-06, S9-09, S9-10, S9-11, S9-12:

| Item | Mutation | Result |
|------|----------|--------|
| S9-06 stop-before text | S10 | caught |
| S9-09 record final only after the refresh | S11 | caught |
| S9-10 monotonic clock | S12 | caught |
| S9-11 early reads, one deadline | S13 | caught |
| S9-11 reads under the locks | S14 | survived; I added `TestRun_PD_AC070_QA_TheReadsUnderTheLocksShareOneDeadline`, now caught |
| S9-11 list reads | S15 | not exercised: the scripted world has one list file, so a shared deadline cannot be told from a per-command one; the mutant did not build either. Gap, Minor |
| S9-12 advice Repair | S16, S17 | caught |
| S9-12 install-not-started text | S18 | survived; I added `TestRun_PD_AC029_QA_AnInstallThatCannotBeStartedIsFailedAndSaysSo`, now caught |
| S9-12 marks sentence on failed texts | S19 | survived: no test builds a failed run with failed marks. Gap, Minor |
| Web: failed command never styled as success | X1 | caught |
| Web: dialogs name the host | X2, X3 | caught |

Earlier survivors A24 (quiet output not cut) and A26 (no stop check after the refresh) still survive. Both are bounds and a small window, neither changes what is installed. Documented, not blocking.

## R2.5 Test names renamed to the FRD numbering

Correct for AC-029, 033, 040, 049, 051, 054, 068, 070, 071, 075, 077 (checked against the FRD sentences). Still wrong: the agent tests under AC-063 (FRD AC-063 is Patch selected R17) and AC-064 (FRD AC-064 is an incomplete family), and several of my own QA tests that I named in round 1 with a local sequence (AC-057, AC-060, AC-079). AC-076 is used for stopped runs where the FRD AC-076 is R14 for an unfinished older run; close, not exact. Minor, test names only.

## R2.6 New defects and findings

### DEF-8 (Major): the failed-after-install texts are not those of ADD 6.5 and FRD AC-049

- Code: `internal/maintenance/planrun/steps.go` `verifyFailedSummary` (line 279) and the `verr != nil` branch of `execute`.
- FRD AC-049: "the result is failed and names the difference. And a check after the installation that does not finish in time also gives failed, with the installed packages named." ADD 6.5: `Failed: the result differs from the plan: NAMES.` and `Failed: the packages were installed, but the check afterwards did not finish. Use Repair package state.` plus the changes, or `rIOt could not read what was installed.`
- Steps: run a host whose result differs from the plan, or whose `apt-get check` times out after the install.
- Expected: the first text names the differing packages; the second says the packages were installed, that the check did not finish, and names them.
- Actual: `Failed: the packages did not end as planned (1 differ). Use Repair package state, then Check now.` and `Failed: the result could not be verified. Use Repair package state, then Check now.` No names, and "the packages were installed" is never said. The names exist in `rec.Difference` and `rec.Plan` but the dashboard shows only the text. The developer's test (`worker_test.go:413`) asserts only `rec.Difference`.
- Red tests: `worker_qa_defects2_test.go`, tag `qadefects`: `TestRun_PD_AC049_QADefect_ADifferenceFromThePlanIsNamedInTheResultText` and `..._ACheckThatDoesNotFinishNamesWhatWasInstalled`. Both fail with the texts above.
- I should have caught this in round 1; it was not in my DEF list.

### DEF-9 (Minor): the lines of a result run together on the dashboard

`web/src/components/updates/UpdateActions.tsx` lines 47 and 54, `CommandProgress.tsx` line 66: `{c.result_msg}` is rendered in a `<p>` with no `whitespace-pre-line`, so the new second and third lines of a result (`Installed: ...`, `Not installed: ...`, `Security lists from: ...`) are shown as one run-on sentence. The words are right and the agent passes the newlines through (tested), but ADD 6.5 says the list is "on the second line". I did not write a test for it.

### N-1 (Minor): the C35 fixture is timing dependent

See R2.1. Recommended fix: wait until the postinst has written a marker file before the cancel is sent, instead of a fixed 4 seconds. No product change.

## R2.7 Tests added by QA in round 2

| File | Covers |
|------|--------|
| `internal/maintenance/planrun/worker_qa_test.go` (two tests added) | AC-070 and S9-11 reads under the locks; AC-029 install that cannot be started |
| `internal/maintenance/planrun/worker_qa_defects2_test.go` (tag qadefects, red on purpose) | DEF-8, AC-049: `go test -tags qadefects -run QADefect ./internal/maintenance/planrun` |

## R2.8 Action required

1. `planrun/steps.go` `verifyFailedSummary` and the `execute` branch: write `Failed: the result differs from the plan: NAMES.` (names from the difference, at most 10, then "and N more") and, for a check that did not finish, `Failed: the packages were installed, but the check afterwards did not finish. Use Repair package state.` followed by the changes (`name old -> new`) or `rIOt could not read what was installed.` Then move the two red tests out of the `qadefects` tag.
2. Optional (Minor): `whitespace-pre-line` on the result paragraphs (DEF-9); a marker-based cancel in the C35 fixture (N-1); a test for failed marks on a failed run (S19) and for the sources line without a key (R8); AC numbers of the agent tests.


---

# Round 3 (fix round 2, commit 17b2aa0)

**Date:** 2026-12-17
**Verdict:** FAIL (one Major defect, DEF-10, in the documented rollback step S9-15). DEF-8, DEF-9, S9-12, S9-14, S9-16 and the wording items are fixed and proved. Everything else is green.

## R3.1 Runs

| Run | Result |
|-----|--------|
| Windows `go test -count=1 ./...` at 17b2aa0 (with my new tests) | EXIT=0, no FAIL |
| `go vet ./...` windows/amd64, linux/amd64, linux/arm64, darwin/arm64; `-tags aptfixture`; `-tags qadefects` (linux) | clean |
| Linux `-race -count=1 -timeout 40m`, golang:1.26, root: maintenance 347.2s, planrun 2.2s, cmd/riot-maintenance 10.6s, agent 1288.0s, agent/collectors 94.2s, models, server/handlers 70.2s, server/updatesview | EXIT=0, all ok. This run includes the Linux-only doc test `TestRollback_PD_AC071_TheDocumentedStepIsTheOneTheTestRuns` |
| Web `tsc --noEmit` | exit 0 |
| Web vitest | 152 files, 2698 tests passed (2697 plus my repair test) |
| Web `vite build` | ok |
| planrun real apt, all `TestApt_`, bookworm-slim and trixie-slim, quiet host | 12 of 12 PASS on each (exit PASS) |
| C35 fixture, 10 runs in a row, busy host (alongside the -race run and a second distro) | bookworm 9 of 10 (one failure, R3.4), trixie 10 of 10 |
| C35 fixture, 10 runs in a row, quiet host | bookworm 10 of 10, trixie 10 of 10 |
| Previous helper built from tag v2.90.0, CI pattern | 4 of 4 PASS |
| Previous helper built from tag v2.91.0, CI pattern | 1 of 1 PASS |
| Slice 8 library fixtures, PostgreSQL tests, installer fixtures, web lint (no script) | not run |

## R3.2 DEF-8 against the exact ADD 6.5 and FRD AC-049 texts

Texts now (`planrun/steps.go` `verifyFailedSummary`, `execute`):

- Differs: `Failed: the result differs from the plan: NAMES. Use Repair package state.` (names by `models.ListNames`: ten, then "and N more"). ADD: `Failed: the result differs from the plan: NAMES.` Matches, with the advice added.
- Check did not finish: `Failed: the packages were installed, but the check afterwards did not finish. Use Repair package state.` then `Installed: name old -> new, ...`; if the state cannot be read, `rIOt could not read what was installed.` Matches ADD 6.5 and AC-049 ("with the installed packages named").
- A check that ran and failed with no package named: `Failed: the result differs from the plan: apt reports that the package state is not sound. Use Repair package state.` It never claims "did not finish".

My two red tests are normal tests; the diff of `worker_qa_defects2_test.go` is only the build tag and the header comment, the assertions are the same.

Mutations (copy of 17b2aa0): names dropped V1, unfinished branch removed V2, unreadable text V3, advice changed V11, installed list dropped V12, not-sound text V13, flag never set V4: all caught. The classification in `section.go` (`CheckUnfinished = cerr != nil || chk.TimedOut || chk.Interrupted`) was NOT covered through the worker: V5 (ignores timeout), V6 (ignores a check that cannot be run) and V7 (always true) survived. I added `TestRun_PD_AC049_QA_AnUnfinishedCheckIsToldFromAFailedCheckThroughTheWorker` (timed out, stopped, could not be run, ran and failed); V5, V6, V7 are now caught.

## R3.3 DEF-9 line breaks

`whitespace-pre-line` is on the success, notice and repair result paragraphs of `UpdateActions.tsx` and on the default alert of `CommandProgress.tsx`. Mutations: notice class removed (Y1), success class removed (Y2), alert class removed (Y4): caught. The repair class removed (Y3) survived; I added `shows the result of a repair with its line breaks` and it is now caught. Other users of `CommandProgress` (ActivityLabel, StackUpdateDialog, ContainerPage, ContainersPage, InventoryPage, StackPage): `pre-line` collapses runs of spaces and changes only where the message holds a newline, so a result without a newline looks the same; vitest for all 152 files passes unchanged.

## R3.4 C35 fixture: marker stop and the helper's repair steps

The fixture now cancels when the postinst has written a marker (bounded wait of 60 s) and repairs with the steps of the helper (`repairLikeTheHelper`: configure, audit, check, and if one fails `--fix-broken install` and the same proof).

- Busy host, 10 in a row: trixie 10 of 10; bookworm 9 of 10. The failure was the first iteration (131.7 s, container cold start while the race run was compiling): `apt_fixture_fix_linux_test.go:89: the run took 25.8s: the stop must end the script, not wait for it`. The bound `took > (slowSeconds-5)*time.Second` is measured over the whole `worker.Run`, which includes the refresh, the plan and the download before the install even starts, so a loaded host breaks it. The earlier fixed-4-second flake (round 2) is gone; this is a different, smaller timing assertion (Minor, N-2). Fix: measure from the moment of the cancel to the return of `Run`.
- Quiet host, 10 in a row: bookworm 10 of 10, trixie 10 of 10.
- The mutant without `-o Dpkg::Use-Pty=0` still fails the fixture (round 2).

## R3.5 S9-12 remainder

`installStoppedSummary` ("Failed: the install was stopped before it ended, because a process of the install was still running when apt had finished. Packages may be partly installed. Use Repair package state, then Check now.") is used when the install was cut without a timeout; a timeout keeps "did not finish in time"; a start failure keeps "could not be run". Mutation V8 (branch removed) caught by `TestRun_PD_AC076_S912_AnInterruptWithoutATimeoutDoesNotSayItRanOutOfTime`. Not-started (S18, round 2) caught by my round 2 test.

## R3.6 S9-15 rollback step: DEF-10 (Major)

The command: `find /var/lib/riot-maintenance-plan -maxdepth 1 -type f -name '*.json' ! -name running.json -exec grep -q '^{"version":4,' {} \; -delete`

What I verified:
- Byte layout: every record of the plan directory is written by `json.Marshal(rec)` (`planstore_linux.go:236`), compact, and `Version` is the first field of `PlanRecord` (`planproto.go:215`). So every record starts with exactly `{"version":N,`; a Security only record is `{"version":4,`, Check now is `{"version":3,`, and the comma stops `40`. Archive names are `<id>.json`; the directory holds only those, `running.json` and `.record-*` temp files, which the `*.json` match skips. The run limit history of the old directory is not under that path. A newline cannot sit in a compact JSON line, so text inside a Check now record cannot fake a match.
- `TestRollback_PD_AC071_QA_TheDocumentedStepKeepsRunningJsonCheckRecordsAndTheRunLimitHistory` (new, Linux, run in the container): two Security only archives, a Check now archive whose text contains `{"version":4,`, a running Security only run, a `.record-*` temp file with the same bytes, and a version 4 file in the old directory. After the exact documented command, only the two Security only archives are gone and everything else is untouched. The mutant without `! -name running.json` is caught by it. The developer's test did not catch that mutant.
- The test runs exactly the documented text: `TestRollback_PD_AC071_TheDocumentedStepIsTheOneTheTestRuns` reads the ops doc, README and CHANGELOG for `sudo ` plus the constant. It passes in the Linux race run.

DEF-10: the procedure does not work when the last Security only run did not finish.
- Steps: a Security only run is killed or stopped, so `running.json` (version 4) stays. On v2.91.0 do the documented steps in order: 1. `systemctl is-active` prints `inactive`; 2. run Patch everything from the page; 3. the `find` command; then Check now.
- Expected (doc, test, FRD intent): Check now works again.
- Actual (real v2.91.0 helper, container): Check now fails with `maintenance: plan history entry "running.json" is not usable: unsupported plan request version or mode`. Step 2 does not settle a plan `running.json` (the old helper's Patch everything never looks at it; only a new-helper request of version 3 to 5 archives an unfinished run) and step 3 keeps it.
- Why the developer's test did not see it: the fix round added a Check now record to the fixture after the "run that never finished". The store archives the unfinished run when the next record begins, so the fixture no longer holds a `running.json` of version 4; its `before` count of 3 files is met by the Check now record, the finished record and the archived interrupted one. The round 1 test deleted all `.json` files; the round 2 test claims to prove the unfinished case and no longer does.
- Fix confirmed on a copy: removing `! -name running.json` from the command (the doc's step 1 already requires the unit to be inactive) makes Check now work right after step 3. Then the doc must also stop saying that the step never touches `running.json`, and step 2 can go.
- Red test: `internal/maintenance/rollback_qa_defects_linux_test.go`, tag `linux && qadefects`: `TestRollback_PD_AC071_QADefect_AnUnfinishedRunIsSettledByTheDocumentedSteps`. It fails on the documented command and passes with the exclusion removed. Run: build with `go test -c -tags qadefects ./internal/maintenance` and run in the rollback container with `RIOT_PREVIOUS_HELPER` set to a v2.91.0 binary and `-test.run QADefect`.
- Severity: Major as a documented procedure that fails in the very case it names. Impact is bounded: Check now is refused with a clear message, nothing is lost, Patch everything keeps working (the FRD AC-071 sentence holds).

Minor: in `docs/ops/os-maintenance.md` the command sits in an inline code span that is broken across two lines (the closing backtick is on the next line), so a copy can carry a line break. The test compares the text as a substring and does not notice.

## R3.7 S9-14 bounded look after the agent limit

Numbers checked with a throw-away test and the unit file: agent limit `newModeAgentHardMax` 34:55 (33:55 + 1:00), `detachedObserveGrace` 2:00, so the look ends at 36:55; the unit stops at 36:30 (`RuntimeMaxSec=35min`, `TimeoutStopSec=90s`); the server's deadline `models.ExecDeadline(os_update, 1)` is 40:00. 36:55 is after 36:30 and before 40:00, as the developer's tie test asserts.

Behaviour: a record that appears in the look is root's own result (`TestSecurityOnly_PD_AC051_S914_ARecordThatAppearsAfterTheLimitIsReported`); an idle unit without a record gives the "ended without a validated terminal result ... Repair package state" result and frees the command; a unit that never answers hands the command back as detached after the look and no result is invented (G7 caught). The host key is freed on the first two paths through the normal completion.

Mutations: look removed G1, grace 10 min G3, grace 10 s G4, made-up result after the look G7: caught. The stop paths were NOT covered: G2 (look also when the agent is stopped) and G5 (grace taken from a background context, so a stop does not end it) survived, and so did G6 (Check now also gets the look). The developer's "stop" test uses `WithTimeout`, which is a deadline, not a stop. I added `TestSecurityOnly_PD_AC051_QA_AStopOfTheAgentEndsTheLookAfterTheLimit`, `..._AStoppedAgentMakesNoSecondLook` and `TestCheckNow_PD_AC038_QA_TheLimitOfCheckNowIsATimeoutWithoutASecondLook`; G2, G5 and G6 are now caught.

## R3.8 Wording and renames, and the unrelated flake

- Wording: `They are held on this host.` is now used for one or several held updates (V10 caught); the reason reads `kernel/GPU` (V9 caught). The family label keeps its own wording (`needs the rest of its family`) where the ADD example says `ZFS: zfsutils-linux (zfs-dkms is held)`; the ADD marks that line as an example and it stays a Minor difference.
- Renames: the agent tests now carry AC-070 (limit), AC-076 (advice after a killed run, unfinished older run) and AC-051 (restart and recovery); these match the FRD sentences. Not renamed and still not matching the FRD: `AC057` (left-out cap), `AC060` (plain names), `AC079` (proof only in an open section). Names only.
- `TestGROWTH_AC056_NewestThousandLinesBoundedRead` (`internal/agent/collectors`): it did not reproduce. I ran the test binary built from origin/main (b76abd8) and from HEAD, as uid 1000 in a container, `-test.count=300` each: both passed 300 of 300. `git diff origin/main HEAD -- internal/agent/collectors` is empty, so slice 9 did not touch the package. The failing subtest is the one in which the fake daemon ignores Tail and the scan is cut at 8 MiB; the assertion parses the first field of the last returned line with `Atoi`, and the message in the developer's report ("parsing 2026-01-02T03:04:05.0022") shows the last line was a cut frame that begins with a timestamp. The cut position depends on how the stream is read, so by inspection this is a pre-existing timing flake of that test, not a slice 9 effect. It also passed in my root `-race` run (94.2 s).

## R3.9 Cleanup

All `riot_s9qa_*` containers are removed. Nothing was pushed, tagged or deployed and `riot-agent` was never run.

## R3.10 Tests added by QA in round 3

| File | Covers |
|------|--------|
| `internal/maintenance/planrun/worker_qa_test.go` | AC-049: unfinished check versus failed check through the worker |
| `internal/agent/security_only_qa_test.go` | AC-051 S9-14 stop ends the look, stopped agent makes no second look; AC-038 Check now unchanged |
| `web/src/components/updates/UpdateActions.security.test.tsx` | AC-029 repair result keeps its line breaks |
| `internal/maintenance/rollback_qa_step_linux_test.go` | AC-071 the documented step keeps running.json, Check now records, the old directory and temp files |
| `internal/maintenance/rollback_qa_defects_linux_test.go` (tag qadefects, red on purpose) | DEF-10 |

## R3.11 Action required

1. `docs/ops/os-maintenance.md` (the "Going back a release" step 3), `README.md`, `CHANGELOG.md` and `rollback_v291_linux_test.go` `documentedStep`: delete `! -name running.json` (step 1 already requires an inactive unit), drop the sentence that the step never touches `running.json`, and drop or reword step 2. Put the code span on one line.
2. `rollback_v291_linux_test.go`: keep a version 4 `running.json` in the fixture (add the Check now record before the unfinished run, not after it) and assert that Check now works after the step; then move `TestRollback_PD_AC071_QADefect_...` out of the `qadefects` tag.
3. Optional: the C35 timing bound (N-2), the AC numbers of three QA tests.


---

# Round 4 (fix round 3, HEAD 7e069f4)

**Date:** 2026-12-17
**Verdict:** PASS WITH NOTES. DEF-10 and N-2 are closed, nothing red remains, no new defect. The notes are minor and listed in R4.5.

## R4.1 Runs

| Run | Result |
|-----|--------|
| Windows `go test -count=1 ./...` at 7e069f4 | EXIT=0, no FAIL |
| `go vet ./...` windows/amd64, linux/amd64, linux/arm64, darwin/arm64; `-tags aptfixture` linux | clean |
| Linux `-race -count=1 -timeout 40m`, golang:1.26, root, `./internal/maintenance/...` and `./cmd/riot-maintenance/...`: maintenance 310.0s, planrun 2.3s, cmd/riot-maintenance 10.5s | EXIT=0, all ok. Includes `TestRollback_PD_AC071_TheDocumentedStepIsTheOneTheTestRuns` |
| Previous helper built from tag v2.90.0, CI pattern, bookworm-slim | 4 of 4 PASS |
| Previous helper built from tag v2.91.0, CI pattern `^(TestRollback_PD_AC071_V291\|TestRollback_PD_AC071_QA_)`, bookworm-slim | 4 of 4 PASS, no SKIP or FAIL line |
| planrun real apt, all `TestApt_`, quiet host, bookworm-slim and trixie-slim | 12 of 12 PASS on each |
| C35 fixture, 10 in a row, quiet host | bookworm 10 of 10, trixie 10 of 10 |
| C35 fixture, 10 in a row, busy host (both distros at once, a `-race` run of the maintenance packages and the Windows `go test ./...` at the same time) | bookworm 10 of 10, trixie 10 of 10 |
| Web, agent package, slice 8 library fixtures, PostgreSQL tests, installer fixtures | not run (nothing in them changed in fix round 3; the slice 8 fixtures were skipped by instruction) |

## R4.2 DEF-10 closed

- The documented command is now `find /var/lib/riot-maintenance-plan -maxdepth 1 -type f -name '*.json' -exec grep -q '^{"version":4,' {} \; -delete`, run with `sudo`.
- Identical in all four places: the ops doc (one fenced `bash` block inside step 3), README (one inline code span), CHANGELOG (one inline code span) and the `documentedStep` constant of `rollback_v291_linux_test.go`. I checked each file for the exact text: it occurs once per file; in README and CHANGELOG it is preceded and followed directly by a backtick on the same line, in the ops doc it is on one line inside a fence. No `! -name running.json` is left anywhere in the three documents.
- `TestRollback_PD_AC071_TheDocumentedStepIsTheOneTheTestRuns` passes (Linux race run). Mutating README (exclusion put back) makes it fail (round 3 check, still valid since the test compares the same substring).
- My formerly red test is now the normal `TestRollback_PD_AC071_QA_AnUnfinishedRunIsSettledByTheDocumentedSteps` (`rollback_qa_unfinished_linux_test.go`). The assertions are unchanged: Patch everything with the real v2.91.0 helper, the documented step, then Check now must give a refreshed record. It passes with the real v2.91.0 binary.
- Mutation-proved with the real v2.91.0 helper in the container (the test binary rebuilt with a changed `documentedStep`):
  - Exclusion `! -name running.json` put back: three tests fail (`..QA_TheDocumentedStepRemovesAVersion4RunningJson...`, `..QA_AnUnfinishedRunIsSettledByTheDocumentedSteps`, and the developer's `..V291After...`, which now really holds a version 4 `running.json`). So the developer's fixture is repaired: the Check now record is added before the unfinished run.
  - The grep widened to every version (`"version":`): the Check now record and a version 3 `running.json` are deleted, and `..QA_TheDocumentedStepRemovesAVersion4...`, `..QA_TheDocumentedStepKeepsAVersion3RunningJson` and `..V291After...` fail.
- What the step keeps and removes, as the tests assert: it removes finished Security only records and the version 4 `running.json`; it keeps Check now records, a version 3 `running.json` (new test `..QA_TheDocumentedStepKeepsAVersion3RunningJson`), `.record-*` temp files and the version 4 file of the old directory.
- The reworded text is correct: step 1 (`systemctl is-active` prints `inactive`) is what makes deleting a `running.json` safe, and both the doc and README say so ("run it only with the unit inactive"). Step 2 now says Patch everything or Repair settles the package state, and that step 3 clears the unfinished Security only marker. That matches what I found in round 3: Patch everything does not settle a plan `running.json`, and step 3 does.

## R4.3 N-2 closed

`stopInstallHost` records `cancelledAt` when it cancels and the bound is `took > (slowSeconds-10)s` (15 s) counted from the cancel to the return of `worker.Run`. It no longer includes the refresh, plan and download. The fixture passed 10 of 10 on both distros on a quiet host and 10 of 10 on both on a busy host. The C35 mutant without `-o Dpkg::Use-Pty=0` still fails on bookworm (`processes are still alive after the run returned: [dpkg 329 sleep 331]`, 12.5 s), so the new bound did not weaken the test.

## R4.4 CI step for v2.91.0

`run_previous v2.91.0 '^(TestRollback_PD_AC071_V291|TestRollback_PD_AC071_QA_)' 4`. The tests that exist and match are exactly four: `TestRollback_PD_AC071_V291AfterASecurityOnlyRecord...`, `TestRollback_PD_AC071_QA_TheDocumentedStepRemovesAVersion4RunningJson...`, `TestRollback_PD_AC071_QA_TheDocumentedStepKeepsAVersion3RunningJson` and `TestRollback_PD_AC071_QA_AnUnfinishedRunIsSettledByTheDocumentedSteps`. Run with the CI invocation against the real v2.91.0 binary: 4 passes, no SKIP, no FAIL. A renamed or removed test lowers the count and turns the step red (the step counts top-level `--- PASS` lines against the expected number). The doc test `TheDocumentedStepIsTheOneTheTestRuns` does not match the pattern on purpose, because it needs the repository files and would skip in the test container.

## R4.5 Notes (minor, not blocking)

- The worktree holds two untracked files `README.md.bak` and `CHANGELOG.md.bak`, left by the edit of the docs. They must not be committed.
- The ops doc says the step is for Check now after the rollback only; the next Security only run on the new helper archives any unfinished record by itself, so nothing needs to be done when rolling forward again.
- The earlier minors stand: the family label wording differs from the ADD example; AC057, AC060 and AC079 test names do not follow the FRD numbering; the list-read deadline (S15) has no worker-level test because the scripted world has a single list file; A24 and A26 mutations still survive.

## R4.6 Verdict rationale

All tests green on Windows and Linux (including `-race`), both previous helpers pass with real binaries, both Debian releases pass all twelve real-apt fixtures, the C35 fixture is stable on a quiet and a busy host, and DEF-10 is fixed in code, documents and tests with a mutation that fails the tests when it is put back. No FRD or ADD deviation is open.
