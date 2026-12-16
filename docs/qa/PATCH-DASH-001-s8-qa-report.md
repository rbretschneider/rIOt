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
