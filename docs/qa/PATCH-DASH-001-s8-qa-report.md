# QA Report: PATCH-DASH-001, slice 8 (plan library)

**Story ID:** PATCH-DASH-001, slice 8
**QA Engineer:** QA Agent
**Date:** 2026-12-15
**Branch:** feat/patch-dash-s8-plan-library (commits after 957f364)
**Verdict:** FAIL

The library is correct on every ordinary and most hostile input, and nothing
reaches the running helper. It fails because condition C17 (proof of current
members) is not met: two inputs that must be refusals are approvals (S8-02,
S8-03), and a failed command can still finish a package list (S8-04). All
three are confirmed by tests in this commit. A fourth defect (QA8-D2) is new.
None of this can bite today, because slice 9 does not exist, but slice 9 is
blocked until it is fixed (security review table, slice 9 row).

## Test Run Summary

All runs use the tree at HEAD plus the QA test files of this commit.

| Run | Result |
|-----|--------|
| Windows, `go test ./...` (before QA files) | 30 packages ok, 0 failures |
| Windows, maintenance and collectors, with QA files | ok |
| Linux amd64 container, `-race`, root: maintenance, agent-apply, riot-maintenance, collectors | all ok; 681 top-level PASS, 0 FAIL, 6 SKIP; 125 s |
| Same as uid 1000 | all ok; 362 PASS, 0 FAIL, 21 SKIP (lock, journal and some reader tests need root) |
| Full-disk test (`--tmpfs /qafull:size=64k,nr_inodes=24`) | PASS |
| `go vet`, linux amd64, arm64, arm, 386, also `-tags aptfixture` | clean |
| Fuzz, 65 s each, 8 targets | no crasher (see below) |
| Real apt, trixie (apt 3.0), amd64 | 27 of 27 PASS, 0 skip |
| Real apt, bookworm (apt 2.6), amd64 | 27 top-level, 0 FAIL; 2 SKIP (the two C16 `Signed-By` tests, apt 2.6 cannot do it, as the report says) |
| QA real-apt lock test, both images | PASS |

Skips are `TestLockHelperProcess`, a DietPi subtest, `TestRunExtra_..._RealNamespace`,
the year-2262 known defect (gated) and one non-Linux collector test.

Flaky: none seen. One fuzz run (`FuzzOSRelease`) reported "context deadline
exceeded" under load and passed alone; this is a fuzz engine effect, no crasher.

**Architecture.** An earlier bookworm run was on an emulated ARM image because
the local tag pointed at it. It was discarded. Every run in the table above was
started with `--platform linux/amd64` and the image architecture was checked
(`amd64`). Times below are from this machine, not CI.

**Real-apt step time.** Trixie 1589 s (26.5 min), bookworm 1399 s (23.3 min) on
this machine, run alone for bookworm and partly under other load for trixie.
Each test builds its own apt world and takes 50 to 65 s here. The CI job has
`timeout-minutes: 15` for the whole `test-maintenance-boundary` job, which also
builds and runs the other steps. On this machine the step does **not** fit.
CI hardware is faster and the implementation report estimates 6 to 10 s per
test; that estimate is not confirmed. I cannot say what CI does. Risk: the job
times out on its first run. Recommend a CI dry run before merge, or splitting
the fixtures across two jobs.

**Fuzz** (65 s, `-parallel 4`): `FuzzPackageToken_PD_AC042`,
`FuzzSimulationLine_PD_AC050`, `FuzzSimulationOutput_PD_AC050`,
`FuzzDpkgQuery_PD_AC050`, `FuzzExtendedStates_PD_AC050`,
`FuzzIndexTargets_PD_AC033`, `FuzzIndexReader_PD_AC033`, `FuzzOSRelease_PD_AC033`.
No crasher.

**Nothing wired.** Non-test diff against 957f364 is: CHANGELOG, the impl report,
`kernelreboot.go` (+5 lines, exported `CompareDebVersion`) and new library files.
`ci.yml` is unchanged and no existing test was edited. Built `riot-maintenance`
and `riot-agent` for linux/amd64 at both commits: `go tool nm` shows none of the
library functions in either binary, and the symbol diff is package data only.
`--capabilities` output (`request-versions=1,2`, `extra-updaters=dietpi`), the
error for an unknown argument and the behaviour with a request on stdin are
byte-identical between 957f364 and HEAD (run in a container). Mutations that
make the old command checks (`CommandAllowed`, `HoldCommandAllowed`) accept a
new command, accept request version 3, or reference the library from the worker
are all caught by the unwired tests.

## Conditions

| Condition | Met | Evidence |
|-----------|-----|----------|
| C1 pinned-out repository never installed | yes | real apt, both images, own and copied label; names only reach apt |
| C2, C3 | yes | argument lists pinned literally (new QA test) and by real apt |
| C4 to C7 | yes | tests named in the impl report pass; mutations of the refusal rules are caught (see below) |
| C15 hostile lines, amd64 to all | yes | fuzz plus fixtures; QA tests on cut, CR, translated and look-alike lines. One hardening gap QA8-D1 |
| C16 Signed-By | yes on trixie, not applicable on bookworm | real apt trixie; bookworm skips as designed |
| **C17 proof of current members** | **NO** | S8-02, S8-03 confirmed; QA8-D2 |
| C18 dpkg journal | yes | real apt `JournalPresentRefuses`, unit tests, mutations of the reader caught. Slice 9 must call it (S8-01) |
| C22 cache directories and umask | yes | real apt, QA tests for odd lock files, full disk, owner and mode |
| C24 R14 on unmet dependency / Output-Version | yes | parsed and refused in tests and fixtures |

## AC Coverage Audit (slice 8 acceptance criteria)

| AC | Status | Notes |
|----|--------|-------|
| AC-029, AC-033, AC-034 (sources, archive, key rule) | COVERED | after QA tests; engineer tests left `ix-match-*`, `ix-keyring-*`, `ix-label-*` mutants alive |
| AC-042, AC-044, AC-045 (tokens, selection, limits) | COVERED | limits were unpinned before QA |
| AC-047, AC-049, AC-050 (R12, verify, parsers) | COVERED | |
| AC-060, AC-061 (argument lists, locks) | COVERED | argument lists now pinned literally |
| AC-063 (family table) | COVERED | the table names were not pinned by any test before QA (about 95 mutants alive) |
| AC-075 (proof of current) | **PARTIAL, fails** | S8-02, S8-03 |
| AC-076 (journal) | COVERED | |
| C22 (extended states) | COVERED | |

## Defects

| ID | Severity | Condition | Description |
|----|----------|-----------|-------------|
| S8-02 | MEDIUM | C17 | Contradictory apt text counts as proof. A summary that counts 2 upgrades while only one is listed still lets a family move without its other member. Test `TestFamilies_PD_AC075_QA_KnownDefectS8_02_ContradictorySummaryCountsAsProof` passes today, asserting the bad behaviour: systemd approved without libsystemd0. |
| S8-03 | MEDIUM | C17 | A pinned family member counts as current. `TestFamilies_PD_AC075_QA_KnownDefectS8_03_PinnedMemberCountsAsCurrent`. |
| S8-04 | MEDIUM | C17 area | A failed or cut list read still finishes: with exit 100, or "cut, exit 0", `RunPlanCommand` returns no error and `Finish()` returns nil. Tests `..._KnownDefectS8_04_PartialListLooksComplete` (pure) and `TestReader_PD_AC033_QA_KnownDefectS8_04_FailedCommandStillFinishesTheList` (Linux, root). |
| QA8-D2 | LOW to MEDIUM | AD-013 | `SecurityTarget` fills its set of counted names from all counted candidates before kernel families are removed, so ZFS tools are approved while a kernel-family package is left out, against the AD-013 ZFS rule. Reachable only through a forged Debian-Security label offering a Proxmox or Raspberry Pi kernel package. `TestFamilies_PD_AC063_QA_KnownDefectQA8_D2_ZFSApprovedWhileKernelFamilyIsLeftOut`. |
| QA8-D1 | LOW (hardening) | C15 | A plan line after a carriage return is ignored without refusal, so a `Remv` could be missed. Real apt does not print this. Test is gated with `RIOT_QA_KNOWN_DEFECTS=1`. |

These known-defect tests assert today's wrong behaviour so the suite stays green.
**When senior_dev fixes one, its test fails and must be flipped to assert the refusal.**
S8-05 to S8-12 from the security review were not re-examined, as agreed.

## Test Quality Findings

- The engineer's tests left many mutants alive: unpinned family-table names,
  kept-back blocking a family, Security only leaving out kernel, GPU and held
  packages, every package and size limit boundary, `MarksToRestore`, and the key
  rule details. My tests close these (below).
- The engineer's version comparison test for the collectors,
  `TestCompareDebVersion_PD_AC063_ExportedFormMatches`, compares the function with
  itself. The helper tests use a ported comparison. Added a table of 51 pairs
  whose signs come from real `dpkg --compare-versions`, in both directions.
- Not every apt option is pinned by a unit test in the engineer's set. Now pinned.
- The apt fixtures are slow (see timing).

## Mutation Results

About 735 mutations in total (every refusal rule R6, R8 to R17, family rules,
proof of current, comparison of both plans, check after install, argument
checks, locks, journal reader, every size limit), each run on a copy.

- Engineer tests only: 447 mutations, 230 killed, 179 survived, 21 did not
  build, 17 find errors.
- Corrected set (217: survivors plus fixed ones) with QA tests: 168 killed,
  45 survived, 3 find errors, 1 build error.
- Lock, reader, journal and unwired set (73, Linux, in containers): 26 killed,
  21 survived, 2 timeouts (counted as killed, the wait never ended), 6 build
  errors, 18 find errors that I did not repeat.

Killed only after QA tests were added (the engineer's tests missed them):
`sec-class`, `sec-held`, `sec-whyskip`, `sec-finalT`, `sec-limit`, `sel-limit`,
`limit-cap`, `fam-complete-kept`, `fam-zfs-member`, `fam-zfs-kfam`, `fam-key`,
`fam-stemkey`, `fam-member-skip`, `fam-moving-arch`, `marks-restore-before`,
`ix-has-arch`, `ix-has-version`, `ix-sel-foreign`, `ix-sel-noproof`, `cmp-dup`,
`ver-before-missing`, about 95 `famlit-*` and `gpulit-*` table mutants, and all
size-limit boundary mutants (`ext-*`, `st-q-*`, `trail-len*`, `ix-targets-*`,
`ix-reader-*`, `const-*`). Examples of the catching test:
`TestFamilies_PD_AC063_QA_EveryNameOfTheAddTableIsPinned`,
`TestSecurityTarget_PD_AC044_QA_KernelGPUAndHeldAreLeftOut`,
`TestTarget_PD_AC045_QA_PackageLimitsAreExact`,
`TestSimulation_PD_AC050_QA_SizeLimitsAreExact`.

Killed by the engineer's tests (examples): `R9-absent`
(`TestSelection_PD_AC044_EarlyRefusals`), `sec-familyout`
(`TestFamilies_PD_AC063_SecurityOnlyLeavesFamiliesOutByName`), `ix-label-host`
(`TestSources_PD_AC034_Labels`), `av-allowed-args`
(`TestPlanArgv_PD_AC060_CommandAllowedIsEqualityWithTheRebuiltList`), `av-retries`
(`TestPlanArgv_PD_AC060_InstallListIsExactlyTheDesignedOne`), `token-arch`
(`TestGrammar_PD_AC042_TokensNeverActAsOptionVersionOrRemoval`), the lock set
(`lk-busy-code`, `lk-nofollow`, `lk-rdlck`, `lk-setlk`, `lk-dpkglock` by
`TestLock_PD_AC061_*`), the reader set (`rd-cut`, `rd-exit`, `rd-timedout`,
`rd-sinkfault` by `TestReader_*`), and the unwired set.

**Survivors, honest classification.** Equivalent (no observable behaviour):
`res-notinstalled`, `same-arch/kind/name` (changeKey covers them), `st-q-rows`,
`line-remv-text`. The argument-list survivors found in the first round
(`av-dl-*`, `av-grace*`, `av-fmt-hold`, `av-index-*`, `av-mark-nolock`,
`av-query-format`, `av-refresh-*`) are covered by the literal argument test
written after that run; I did **not** re-run these mutants after writing it, so
they are listed as unconfirmed. Still alive and not examined further:
`cmp-missing`, `ext-lack`, `ext-line`, `fam-dkms-dkms`, `fam-missing-class`,
`fam-missing-kind`, `fam-moving-set`, `fam-remove-skip`, `fam-zfs-class`,
`ix-reader-default`, `ix-sel-proven`, `key-new`, `line-purg`, `p-conf-remove`,
`p-kept-max`, `p-kept-ok-*`, `p-keptback-reset`, `st-arch-len`, `st-q-size*`,
`st-q-stderrcut`, `st-refusal-audit-stderr`, `trail-bracket`, `ver-before-old`,
`ver-expect-held`; Linux set: `lk-cloexec`, `lk-create-mode`, `lk-dir-*`,
`lk-dupfd*`, `lk-eagain`, `lk-excl`, `lk-fsync-wait`, `lk-layout`, `jr-dir`,
`jr-walk`, `rd-capture`, `rd-cut-eq`, `rd-gateerr`, `rd-marks-*`, `rd-os-mode`,
`rd-stderrdefault`, `rd-stdoutdefault`. Several of the later Linux tests
(close-on-exec, directory owner and mode, exact caps, safe reads) were written
for these survivors but I did not re-run the mutants against them. So these are
"not proven covered", not "proven uncovered". `ver-before-old` and
`ver-expect-held` in `VerifyInstalled` remain the ones I would look at first.

## Adversarial Findings

Probed and held: cut, reordered, duplicated, translated, CRLF and NUL output;
names that look like other lines; a package both installed and removed (R12);
downgrades; foreign architectures; epochs, tildes and plus signs (checked
against real dpkg); virtual packages; a Security version lower than the
installed one; several same-name archives; forged Release data; kept-back,
held, foreign-architecture, half-installed and removed family members;
FIFO, directory and link in place of lock files; full disk; lock held by real
apt (QA test, both images); size limits at, below and above the boundary.
Defects found are in the table above. Child outliving the parent was
covered by the engineer's lock tests (`lk-childfiles-guard` killed).

## Tests Added by QA

All committed as test files only, no production code changed.

| File | Covers |
|------|--------|
| `internal/maintenance/qa_plan_adversarial_test.go` | AC-033, 044, 047, 049, 050, 063, 075; S8-02/03/04 and QA8-D1/D2 confirmations |
| `internal/maintenance/qa_plan_limits_test.go` | family table, DKMS, Security only exclusions, every limit |
| `internal/maintenance/qa_plan_more_test.go` | literal argument lists, kernel and ZFS, key rule, 256 MiB, state limits, brackets |
| `internal/maintenance/qa_unwired_test.go` | request version 3 to 5 with an updater list still refused |
| `internal/maintenance/qa_lock_linux_test.go` | odd lock files, full disk, S8-04 reader (root) |
| `internal/maintenance/qa_lock2_linux_test.go` | close-on-exec, cache directory owner and mode, production wait, exact caps, safe reads, journal path (root) |
| `internal/agent/collectors/family_class_qa_test.go` | 51 version pairs against real dpkg |
| `cmd/riot-maintenance/aptplan_fixture_qa_linux_test.go` | lock held by real apt (build tag `aptfixture`) |

The full-disk test is skipped unless `RIOT_QA_FULLFS_ROOT` names a small
file system; to run it use `docker run --tmpfs /qafull:size=64k,nr_inodes=24 -e RIOT_QA_FULLFS_ROOT=/qafull`.

## Deviations from ADD

- AD-013 ZFS rule is not met in `SecurityTarget` (QA8-D2).
- Condition C17 (security review) is not met (S8-02, S8-03).

## Deviations from FRD

None found in what slice 8 owns. Missing checks (`CheckFullPlan`, state and
journal refusals) are not enforced inside the target builders (S8-01); this is
the slice 9 caller's duty and is recorded there.

## What Could Not Be Tested

- CI timing: the real-apt step is slower here than the 15 min job limit; CI
  speed is unknown.
- ARM and other architectures at run time (compile and vet only; the emulated ARM run was discarded).
- Debian releases other than bookworm and trixie, Ubuntu, Proxmox and Raspberry Pi archives (synthetic data only).
- Any live host (not allowed).
- Several mutants (listed above) were not re-run against the last tests.

## Verdict Rationale

FAIL: C17 is not met, and three inputs that must be refusals are approvals or
a finished list (S8-02, S8-03, S8-04) with tests that prove it. The code is
unwired, so no host is at risk today.

## Action Required

1. `Proof()` and `EvaluateFamily` (`aptplan.go`, `families.go`): refuse when the
   summary and the listed changes disagree, so contradictory text proves nothing (S8-02).
2. A family member that is pinned, so that apt will not move it, must not count as
   current (S8-03); the architect decides the exact rule.
3. `RunPlanCommand` and `IndexReader.Finish()` (`reader_linux.go`, `aptindex.go`):
   a command that exits non-zero or whose output was cut must make the list
   incomplete, so `Finish()` returns an error (S8-04).
4. `SecurityTarget` (`aptplan.go`): build `inT` after kernel families are removed (QA8-D2).
5. Optional: refuse a `\r` inside a plan line (QA8-D1).
6. Flip the four known-defect tests to assert the refusals once fixed.
7. Resolve the CI time question (dry run or split job) before merge.
8. Re-run the mutants listed as "not re-run" against the final tests.

---

# Second round

**Commit tested:** 9b71ff6 (branch feat/patch-dash-s8-plan-library, main merged in), clean tree.
**Date:** 2026-12-16
**QA Engineer:** QA Agent
**Verdict:** PASS WITH NOTES for the library. **S8-22 is not closed:** the new CI step does not fail when a fixture fails (QA2-01). That must be fixed before merge. Eight behaviours of the library have no test that would fail if the code were removed (QA2-02 to QA2-09); they should have one before slice 9 calls the library.

No library code was changed and nothing was committed. The probe tests of this round are in the scratch folder
the QA scratch directory (`qa2_round2_test.go`,
`qa2_section_test.go`; 611 lines, package `maintenance`; they pass on 9b71ff6). The engineer can copy them in unchanged.

## 1. The findings of the first round

All five are closed. I wrote fresh probes with other inputs than the engineer's tests; all pass on 9b71ff6.

| Finding | State | What I tried |
|---|---|---|
| S8-02 contradictory text | Closed | Two summaries (equal or different), more or fewer plan lines than counted, overflow, negative, translated summary, doubled or repeated kept-back block, kept-back names that do not add up, text after the plan. A text with more than one summary, or an unreadable one, leaves `summary` nil, so `proof` is "unknown"; counts that differ from the lines are R16. No text proves a kept-back member current |
| S8-03 pinned member | Closed | `pinEvidence`: a counted or dropped list beats "no pins"; a no-pins plan in which the member moves or is kept back says "pinned"; a failed, nil or unresolvable plan, no state, no compare function and a nil evidence say "unknown"; the no-pins plan runs once for five members. A family with a member that has no verdict, or an unknown or pinned one, is incomplete |
| S8-04 partial list | Closed | Exit 100, exit -1, stdout or stderr cut, timeout, interrupted, last stanza without its line end, half a stanza, empty list, only blank lines: each one refuses; offers stay incomplete after a failed finish |
| QA8-D1 carriage return | Closed | CR at the start, inside a label, before a removal, at the end, in the summary, in the kept-back block, form feed, vertical tab, NUL: both parsers refuse; a package list with CR line ends does not finish |
| QA8-D2 ZFS and kernel | Closed | Six kernel names (Proxmox, pve, linux-image and headers of class kernel, Raspberry Pi) in four states each (moves, held, kept back, ok) beside `zfsutils-linux` and `zfs-dkms` in Security only: T never holds the ZFS packages while the kernel is outstanding |

The old mutants: round 1 had 541; 318 still match the new code (the others were written against public names that are now
private). On 9b71ff6: 279 killed, 19 survived, 20 do not build after the renames. Of the 19, 17 are equivalent or were
already open in round 1 (`ext-lack`, `fam-dkms-dkms`, `fam-moving-set` and `fam-remove-skip` are unreachable after R12,
`key-new`, `line-purg`, `line-remv-text`, `p-keptback-reset`, `res-notinstalled`, `same-arch`, `same-kind`, `same-name`,
`st-arch-len`, `st-q-size+1`, `st-q-stderrcut` and `st-refusal-audit-stderr` because `Succeeded()` already includes the
stderr cut, `ix-reader-finish`). Two were real gaps and are QA2-07 and QA2-08 below. The 20 build errors are in functions the
engineer rewrote.

## 2. The commit bc1aff4 (S8-13 to S8-18, S8-20, S8-21)

I read the whole diff and broke each fix at least once in a copy: 83 mutants of the new lines plus 7 repeated with the
fixed harness, 6 on Linux, and the real-apt fixtures for the lock probe.

| Fix | Mutants | Killed by | Left alive |
|---|---|---|---|
| S8-13 "none" only from a security target | `made` ignored or never set, `security` flag always false, constant 3 to 2 | `TestSection_PD_AC034_OnlyASecurityTargetCanProveNone`, `TestLeftOut_PD_AC034_NoneAvailableNeedsProof` | `Target.LeftOut` without `!t.security`: equivalent, a selected target's summary is zero anyway |
| S8-14 three descriptors | count check removed or loosened (three variants), `lockDescriptors` 2, LinuxHost check removed or loosened | `TestSection_PD_AC080_ALockedCommandNeedsThreeDescriptors`, `..._LinuxHostRefusesALockedCommandWithoutDescriptors` | `locked: locked` set to false in `dispatch`: equivalent, the section's own count still refuses |
| S8-15 early check | journal first, journal while busy, probe error treated as free, probe always free, always busy, inverted; the state refusal removed, or applied while busy | journal and busy cases by the engineer's tests; the three probe mutants by the real-apt fixture `TestApt_PD_AC080_PackageLockProbeSeesAnotherHolder` (run on bookworm, it fails each of them); the state and probe-error mutants **survived the engineer's tests** and are killed by my `TestSection_QA2_EarlyCheckStateAndProbe` | |
| S8-16 fingerprint | apt.conf.d, apt.conf, preferences, preferences.d, sources.list.d removed; check at Download removed; fingerprint taken after the dump; compare removed | `TestSection_PD_AC049_FingerprintCoversTheAptConfiguration`, `..._FingerprintIsTakenBeforeTheDirectoryCheck`, `..._FingerprintAndVerification` | the check at **Install** removed and "a fingerprint error is fine" **survived**; killed by `TestSection_QA2_FingerprintIsCheckedAtEachStep`. The file `etc/apt/sources.list` itself (not its directory) is still not tested (`n16-sourceslist` alive) |
| S8-17 failed install | `Started` always true; either half of the check removed | `TestSection_PD_AC049_AFailedInstallIsNeverVerified` | `!a.Started` alone or `Interrupted` alone: equivalent, each covers the other |
| S8-18 budgets | `within` inverted, bound removed, zero end, end removed from Verify and from the state read | `TestSection_PD_AC070_WithinCapsTheLimitByTheStep`, `..._EveryStepAfterTheInstallHasOneDeadline` | the end of RestoreMarks, the limit of `apt-get check` and the three constants (15, 90, 75 s) **survived**: the test took its bound from the constants it checks, and its Verify case ended before the check ran. Killed by `TestSection_QA2_BudgetsAfterTheInstall`. `marks-within` is equivalent |
| S8-20 site with a path | cut removed | `TestSources_PD_AC034_RealSitesNameTheirHost` | `@` first or last: equivalent for the sites in the test |
| S8-21 | key sentence empty, refresh result, refresh with locks | `TestSection_PD_AC034_SecurityListsGiveTheKeySentence`, `TestSection_PD_AC040_RefreshListsIsAStepOfTheLibrary` | the string value of `PlanRefuseRefreshFailed` is not pinned (the test compares the constant with itself); the allowed-check in `RefreshLists` is equivalent, the command is fixed |

Chain of the section (the reason to look): `own`, closed section, command check, one Prove, `compareProof`, `SavePlan`,
`Confirmed`, one Install, install reserve, download reserve, download result, `PlanFull` unfinished and R12, the
journal, state and apt-config checks of `ReadState`, Verify packages, audit, journal and check, list finish, early
selection check, configuration validation. The engineer's tests killed most of them. **`compareProof` in `Prove`, the
exit code of the download and the audit in Verify survived** (QA2-02, QA2-03, QA2-05); `securitylists-finish` and
`selected-early` are repeated by later checks (equivalent).

**The three questions of the coordinator**

- *Install without the three locks:* not found. A command cannot be made outside the package (`HostCommand` is sealed); a
  value of another or of a closed section is refused; a short descriptor list is refused in the section and again in
  `LinuxHost.Run`; a second install in one section is refused. Two remarks. The module scan for hosts looks for a method
  named `TakeLocks`; a type that embeds `*LinuxHost` and overrides only `Run` has no such method and is not seen. It cannot
  run apt without `os/exec`, which is the accepted case of S8-14. And the count is a count: three files of any kind pass (the
  engineer says so). Neither can be used from the library as it is.
- *Unverified used as verified:* `&VerifiedInstall{}` and `&InstallAttempt{}` can be written by any package, but nothing
  accepts them (an attempt without a section is refused by `Verify`, and no function takes a `VerifiedInstall` yet). **Slice
  9 must write the result "installed" only from a `*VerifiedInstall` that `Verify` returned in this section, and must not
  accept a zero value.** The fields `Output` and `Started` of an attempt can be set by a caller; Verify still compares the
  state.
- *"No security updates" without proof:* not found. Only a summary made by `TargetSecurity` carries `made`. A copy keeps it,
  so a caller that copies a summary from one run into the result of another run would be believed. That is the caller's act.

## 3. The failed fuzz run of FuzzExtendedStates_PD_AC050

**Not reproduced, so not proven.**

- The target can fail in two ways only: a panic, or an error that is not a `*Refusal`. I read `parseExtendedStates`: every
  error path is wrapped with `refuse`; there is no index, conversion or recursion that can panic.
- On Linux amd64 (`golang:1.26`, `go test -fuzz`, `-parallel 4`): one run of 12 minutes with the full output kept, 12,063,793
  executions, PASS. At the same time three more 12 minute runs: `FuzzIndexReader_PD_AC033` (7.4 M), `FuzzSimulationOutput_PD_AC050`
  (10.8 M), `FuzzDpkgQuery_PD_AC050` (11.7 M), all PASS. Then four containers at once, each ten runs of 30 s of the target (the
  developer's setting), while the real-apt fixtures ran in a fifth container on the same machine: 40 of 40 runs ended with exit 0.
- In round 1 one `FuzzOSRelease` run reported "context deadline exceeded" under load, with no input saved, and passed alone
  at once. That is the same kind of report. With the code reading, the most likely cause is the Go engine (a worker that did
  not answer at the end of `-fuzztime` on a loaded machine), but I did not see it happen again, so I cannot prove it. If it
  happens again, keep the full output: a real failure writes a file under `testdata/fuzz/FuzzExtendedStates_PD_AC050/`.

## 4. The CI step: S8-22 is not closed (QA2-01)

I extracted the step from `ci.yml` and ran it with a stand-in `docker` and `go`, under both shells (folder
the QA scratch directory; `SCENARIO=<name> bash run.sh default` or `pipefail`).
GitHub runs a `run:` block with `bash -e {0}` when the step has no `shell:` key, and that is **without `pipefail`**. This job has none.

| Scenario | `bash -e` (what GitHub does) | with `pipefail` |
|---|---|---|
| all good | exit 0 | exit 0 |
| first release has a failing fixture | **exit 0** | exit 1 |
| second release has a failing fixture | **exit 0** | exit 1 |
| test binary panics after 25 passes | **exit 0** | exit 1 |
| test binary hits its timeout | **exit 0** | exit 1 |
| 33 passes and one failure | **exit 0** | exit 1 |
| unexpected skip (trixie, bookworm, nested) | exit 1 | exit 1 |
| fewer than 20 passes | exit 1 | exit 1 |
| docker itself fails, no output | exit 1 (only by the pass count) | exit 1 |
| `go test -c` fails | exit 1 | exit 1 |

The cause is `docker run ... 2>&1 | tee "$log" || rc=1`: the status of the pipeline is the status of `tee`, so `rc=1` is never
set by a failed fixture. Only the skip rule and the pass count work. The step is green on this commit (all five checks of PR 60
are green; `test-maintenance-boundary` took 5 m 19 s, so the 15 minute limit I worried about in round 1 is not a problem, and
its log shows both releases ran with the expected skips), but it would also have been green with a failing fixture.
**Fix:** `set -o pipefail` as the first line of the step (verified: every failing scenario then gives exit 1), or `shell: bash`.
A line that greps the logs for `^--- FAIL` and `^panic:` would also do.

## 5. Runs

| Run | Result |
|---|---|
| `go build ./...` and `go test -count=1 ./...`, Windows | 32 packages ok, 0 failed |
| `-race`, Linux amd64 container, root: `internal/maintenance`, `cmd/riot-maintenance` | both ok; 413 PASS, 0 FAIL, 4 SKIP; 191 s |
| same as uid 1000 | both ok; 389 PASS, 0 FAIL, 28 SKIP (root-only tests); 84 s |
| `TestApt_` fixtures, `debian:bookworm-slim` (apt 2.6.2, checked `amd64`), the CI commands | 31 PASS, 3 SKIP, 0 FAIL. The skips are exactly the three the CI step allows (`ForeignSignedByIsNotSecurity`, `MissingSignedByLosesToProvenIndex`, `EmbeddedKeyElsewhere`). 3535 s on this machine, which was also running fuzz and mutation load and other sessions' containers; not CI time |
| `TestApt_` fixtures, `debian:trixie-slim` (apt 3.0.4), the CI commands | INCOMPLETE. Stopped by me after 8 top-level PASS and 0 FAIL of 34, because the machine was shared with other sessions' containers and ran at about one test in 2.5 minutes (the first test alone took 1670 s). The CI log of 9b71ff6 shows 75 top-level PASS, 3 SKIP and no FAIL over the two fixture steps on both releases, which fits 31 + 34 for this step plus the helper's own fixtures. Not a full local run on trixie; please read it as "not run to the end here" |
| CI of 9b71ff6 | `lint`, `test-go`, `test-go-integration`, `test-maintenance-boundary`, `test-web`: all pass (read once) |

## 6. New findings

| ID | Severity | Where | Finding |
|---|---|---|---|
| QA2-01 | MEDIUM (CI gate) | `.github/workflows/ci.yml`, step "Real apt plan library fixtures" | A failing fixture does not fail the step (section 4). S8-22 is not fixed |
| QA2-02 | MEDIUM (no test) | `section.go`, `Prove` | Removing the call to `compareProof` passes every test. The engineer's case gives P a package that is not installed, which `Resolve` refuses first. The comparison of the two plans has no test at section level. `TestSection_QA2_ProofOfADifferentVersionIsRefused` fails without it |
| QA2-03 | LOW (no test) | `Download` | A download that ends with exit 100 is not tested (`out.Succeeded()` can be dropped). `TestSection_QA2_FailedDownloadDoesNotGoOn` |
| QA2-04 | LOW (no test) | `Install` | The fingerprint check right before the install, and an unreadable fingerprint, are not tested. `TestSection_QA2_FingerprintIsCheckedAtEachStep` |
| QA2-05 | LOW (no test) | `Verify` | The result of `dpkg --audit` is not tested. `TestSection_QA2_VerifyReadsTheAudit` |
| QA2-06 | LOW (no test) | `EarlyCheck` | The state refusal with a free lock, the busy lock and a probe error are not tested. `TestSection_QA2_EarlyCheckStateAndProbe` |
| QA2-07 | LOW (no test) | index reader | A stanza of a wanted package without Version, Architecture or Package is not tested. `TestIndexReader_QA2_StanzaWithoutAFieldIsRefused` |
| QA2-08 | LOW (no test) | `selectedTarget` | `c.Kind == ChangeUpgrade` is not tested: a name that F upgrades for one architecture and newly installs for another must not bring the new package into T. `TestSelection_QA2_NewInstanceOfASelectedNameIsNotInT` |
| QA2-09 | LOW (no test) | `limitState`, `limitCheck`, `limitMarks`, RestoreMarks | The numbers 15, 90 and 75 s and the deadline of RestoreMarks were not pinned. `TestSection_QA2_BudgetsAfterTheInstall` |
| QA2-10 | NOTE | `RestoreMarks` | If the mark command uses its whole 75 s the step ends with R16 and the marks are not checked: by design. Slice 9 must not read it as "marks restored" |
| QA2-11 | NOTE | `PackageLockBusy` | The probe takes the dpkg frontend lock for an instant; a program that starts at that instant fails to get it. The engineer says so; acceptable, but it is behaviour on the host |
| QA2-12 | NOTE | `parseSimulation` | Plan lines without any summary are accepted (proof is then unknown, so families refuse; a plain selected upgrade is allowed). Real apt always prints the summary, and a cut output is refused |

## 7. Before slice 9 calls the library

1. **QA2-01:** `set -o pipefail` in the CI step (or `shell: bash`), and one run with a failing fixture to see it red. Before merge.
2. **QA2-02 to QA2-09:** copy the two probe files, or write the same cases. They pass today, and each one fails when its line is removed.
3. Slice 9 must: take "installed" only from a `*VerifiedInstall` that `Verify` returned in this section; treat the R16 of
   `RestoreMarks` as "marks not restored"; call `EarlyCheck`, `RefreshLists`, `OpenSection` and the steps in the order of
   the ADD (the library cannot skip a step, but it cannot call itself); put back the list times after R15.
4. Still unproven: Ubuntu and Raspberry Pi OS; pins by origin and with a negative priority; a real unattended upgrade against
   the lock probe; linux/386 and arm at run time.

**After this round:** QA2-01 is fixed (`set -o pipefail`; the stand-in scenarios now end red), and the tests for QA2-02 to QA2-09 are in `internal/maintenance/qa_round2_test.go` and `qa_section_round2_test.go`.
