# Security Code Review: PATCH-DASH-001 slice 9, Security only

- **Story:** PATCH-DASH-001, slice 9 (ADD 12.1 row 9; AD-001 to AD-008, AD-013, 6.2 to 6.5)
- **Reviewer:** Security Researcher Agent
- **Date:** 2026-12-16
- **Reviewed:** `origin/main..8d8fb4f` (52 files)
- **Verdict:** **APPROVED WITH CONDITIONS**

No finding is CRITICAL or HIGH. No path was found by which a request, the agent account, the server, or text from apt
or a repository gets a name, version, option, path or environment value into a root command. No path was found that
installs more than T within F, and none that shows "installed", or "No security updates are available", without
proof. That holds on every layer, including recovery after an agent restart.

The open points are about what happens **around** a run that does not end normally: a stopped install whose dpkg
keeps running (S9-01), an agent that gives up before root does (S9-03), a recovery that loses the real result (S9-04),
and a rollback to the release that is deployed today (S9-05). There is also one text that tells the owner a pending
security update is "not part of the security set" (S9-02). **S9-01 to S9-05 must be closed before the merge.** Every
one of them fails closed: none of them can lead to an install outside the plan or to a false "installed".

## 1. How this was checked

**Run by the reviewer**, in a temporary copy of `8d8fb4f`, in `--network none` containers named `riot_s9sec_*`:

| Check | Result |
|---|---|
| `go test` for `maintenance/...`, `agent`, `models`, `server/handlers`, `server/commands`, `server/updatesview` (Windows host) | Pass |
| `go test -race` and `go vet` on Linux (golang:1.26) | Pass, see section 9 |
| The slice's real apt fixtures (`planrun.test -tags aptfixture`) on bookworm (apt 2.6.2) and trixie (apt 3.0.4), amd64 | AC-031, AC-033 (twice), AC-052, AC-075 and AC-077 pass on both |
| The **real helper binary** of `8d8fb4f` over real apt, 14 scenarios, both releases: clean run; TERM to the helper and to the whole group during a slow `postinst`; KILL of everything and of the helper alone, then a second run; a pin on a security package; KILL during the refresh; Repair after a stop; a maintainer script that leaves a background process; eight malformed requests | Section 2 and section 3 |
| The **real v2.91.0 helper** after a Security only run of the new helper | S9-05 |
| Scripted-host probes against the worker: kept-back security update, result texts, refresh after the record, clock set back, sum of the limits, interrupted install | S9-02, S9-08 to S9-12 |
| Agent probes: the agent's limit against the run, recovery while the unit starts, recovery between the two looks, advice after a killed run | S9-03, S9-04, S9-12 |
| Does dpkg stay in apt's process group? With apt's default pty and with `Dpkg::Use-Pty=0`, both releases | S9-01 |

**Read only:** the server handlers, the dashboard and the demo client, the CI file, the docs, and the parts of the
library that no scenario reached (ARM, Ubuntu, Raspberry Pi OS, mirror lists, `Signed-By` with a real key).

## 2. Findings

| ID | Severity | Title | Close before |
|---|---|---|---|
| S9-01 | MEDIUM | A stopped or timed-out install leaves dpkg running outside the group that the runner stops and waits for | Merge |
| S9-02 | MEDIUM | A pending security update that a pin or apt keeps back is called "not part of the security set" | Merge |
| S9-03 | MEDIUM | The agent gives up at 31:30, but a run may last until 33:55 | Merge |
| S9-04 | MEDIUM | Recovery after an agent restart can lose root's real result (deviation 7) | Merge |
| S9-05 | MEDIUM | Going back to v2.91.0, the release deployed today, turns Check now off until root removes files | Merge (docs and CI) |
| S9-06 | LOW | After a stop, the automatic marks are lost for good and no record says so | Slice 9 is done |
| S9-07 | LOW | The counted security sources are never named, and the key sentence is a fragment | same |
| S9-08 | LOW | An installed result does not say what was installed | same |
| S9-09 | LOW | The refresh after a failed install runs after the record is closed, and its notes are lost | same |
| S9-10 | LOW | The run's end time is wall-clock time; a clock set back stretches the install past the unit limit | same |
| S9-11 | LOW | The limits before the download are not the upper bound that the budget table states | same |
| S9-12 | LOW | Texts that do not match the case | same |
| S9-13 | LOW | Docs, comments and the report claim things the code does not do | same |

### MEDIUM

#### S9-01: A stopped or timed-out install leaves dpkg running outside the group that the runner stops and waits for

- **Location:** `runner_linux.go:138` (`Setpgid`), `:196-233` (kill and wait by process group), `:255-285`
  (`processGroupAlive`); `section.go:814-828`; `steps.go:146-171`; apt's default `Dpkg::Use-Pty`

**Description.** The runner puts apt into a process group of its own. On a stop or a timeout it signals that group,
then waits until no process of that group is alive. But apt starts dpkg through a pty, in a **new session and a new
process group**. Measured on both releases: apt in group 205, dpkg in group 437, session 437. With `-o Dpkg::Use-Pty=0`
dpkg stays in apt's group (653 and 653). So the TERM reaches only apt. dpkg and the maintainer script go on, with
parent 1, and they hold `/var/lib/dpkg/lock`. The runner sees an empty group and returns at once ("exit after 0 s"),
although its grace for the install is 15 s.

What follows on the helper's own timeout (`cutShort`): the worker runs `apt-mark auto` with `Debug::NoLocking=true`
while dpkg is still configuring. It writes `install_failed`, closes the three locks and runs the post-run refresh,
all while dpkg works. When the helper ends, systemd (`KillMode=control-group`) sends SIGTERM to the dpkg and script
that are still running. So the 15-minute install reserve and the "stop apt" grace do not do what the budget says.
The package that is being configured is cut at a moment that nobody chose.

**Scenario (run, both releases).** `sec-a` has a `postinst` that takes 6 s. TERM to the helper during it. The helper
ends at once with the record "stopped". dpkg, the script and `sleep` are still alive, with parent 1. The recommended
**Repair package state**, started at once, waits 120 s for the lock held by that dpkg, then fails with
`dpkg was interrupted` (exit 100). The same Repair 9 s later succeeds. Under systemd, the unit stays "deactivating"
while dpkg lives, so a second run does not overlap. But the timeout path above happens inside one unit run.

This is not new to slice 9: the `full` path uses the same runner and the same apt default. It matters more now,
because this is the first install from root's own plan, and the slice's budget and texts depend on the stop.
The slice's own AC-077 fixture cannot see it: `countingHost` cancels **before** the command starts, and
`runProcessSpec` then returns without starting it. So no fixture stops a running dpkg.

**Smallest fix.** Every process that an install starts must be signalled and waited for before the helper writes a
result, restores marks or closes a lock. Two ways that keep the design: keep dpkg in the group (`Dpkg::Use-Pty=0` for
the install command, plus the argv golden and `planCommandAllowed`), or wait for the dpkg lock to be free before the
next step. The architect decides which; the property is what counts.

**Test that proves it.** Real apt fixture, both releases: a package whose `postinst` sleeps; cancel during it and
let the install time out at its deadline. After the run returns, no dpkg or script process is alive. The audit is
what the record says, and an immediate Repair succeeds.

#### S9-02: A pending security update that a pin or apt keeps back is called "not part of the security set"

- **Location:** `steps.go:306-312` (`reasonText[LeftOutOther]`), `:372-401` (`nothingSummary`, `installedSummary`);
  `aptindex.go:766-790` (`computeLeftOut`)

**Description.** `computeLeftOut` gives `LeftOutOther` exactly when a **counted security list** offers a higher version
that T does not install: the package is kept back, pinned, F chooses another version, or not every architecture is
listed. The worker shows that as "not part of the security set". That is the opposite of the truth. The first line
also says "update was left out" instead of "security updates were not installed". It never gives the way out
("Use Patch everything."), and it does not say "They are held on this host" (FR-036, ADD 6.5 rows 1424 and 1428, and
the dropped-list sentence at 1435). The reason of a family member (`LeftOut.Detail`) is never shown (FR-058, AC-075).

**Scenario (run, real apt, both releases).** Pin `sec-a` to version 1 with priority 1001. The security list offers 2.
The result reads: "Installed 1 security update. 1 other update was left out: not part of the security set: sec-a."
An owner who trusts this text leaves an open security update alone. The scripted probe gives the same text for a
kept-back package.

**Smallest fix.** A left-out item that a counted security list offers is named as a **security update that was not
installed**, with its reason ("kept back by apt", "pinned", "held", "needs the rest of its family: MEMBER"). The first
line follows ADD 6.5. QA's DEF-2 and DEF-6 cover part of this. The reason text is not in them.

**Test.** The C30 real apt fixture with a plain pin: the summary contains "security update", "not installed", the
name, "Use Patch everything", and does not contain "not part of the security set".

#### S9-03: The agent gives up at 31:30, but a run may last until 33:55

- **Location:** `command_policy.go:254` (`AgentHardMax` for `ClassOSPatch` = 31:30); `planbudget.go:152`
  (`PlanRunEndsByItself` = 33:55); `patch_actions.go:238-243`

**Description.** `observePlan` runs under the agent's limit of 31:30. When that deadline ends the wait, it reports
`verify_failed`, reason `timeout`, completes the command, removes the in-flight marker and releases the host lock.
Root may still be installing for another 2:25. Root's real record ("installed", or a failure) is never reported for
that command. The old path, `observeMaintenanceWith`, returns `Detached` on any wait error. This one does not.

**Scenario (Go probe).** The agent limit is 31m30s, the run ends by itself at 33m55s, the unit is still active. The
agent reports `status=error step=verify_failed reason=timeout`, not detached. The owner sees "did not finish in time"
for a run that root finishes and verifies a minute later. The host lock is free while dpkg runs. A queued reboot is
still refused by the unit check, so nothing breaks, but the result is wrong.

**Smallest fix.** The agent's wait for an installing plan mode must last at least `PlanRunEndsByItself` plus its own
margin, or it must hand the command back as detached and recover it, like the `full` path does. A test ties the two
numbers together.

**Test.** G: `AgentHardMax(os_update)` is at least `PlanRunEndsByItself()`. G: at the deadline, with the unit active,
`observePlan` returns `Detached` and a later record is reported for the same command.

#### S9-04: Recovery after an agent restart can lose root's real result (deviation 7)

- **Location:** `patch_actions.go:333-360` (`recoverPlanCommand`); `command_lifecycle.go:640-643`;
  `maintenance.go:291-330` (`recoverMaintenanceCommand`)

**Description.** An `os_update` in-flight marker does not record the mode. `recoverPlanCommand` treats it as a plan
command only if the plan directory already knows its ID. Otherwise the old path observes the old store, which never
gets a record for this command.

**Scenarios (Go probes).**
1. The agent restarts after `systemctl start`, before the helper's `Begin` (prerequisites, executable checks). The unit
   is active, so the old path waits. Root writes "installed". The agent reports `step=verify reason=restarted`
   "maintenance service ended without a validated terminal result; package outcome unknown".
2. The record is finished between the `planTerminal` and the `planRunning` look, and the unit is idle. The agent reports
   "agent restarted during execution; outcome unknown", while root's record says "installed".

The report says "no installs happen there". That is not true for case 1. Neither case shows a false "installed".

**Smallest fix.** The marker keeps the mode (an additive field), and a marker with `security_only` is recovered only
from the plan directory. For markers written by an older agent, look in both stores once more before reporting.

**Test.** The two probes above, as tests: the reported result is root's record.

#### S9-05: Going back to v2.91.0, the release deployed today, turns Check now off until root removes files

- **Location:** `planproto.go` (new fields of the record); v2.91.0 `PlanStore.readHistory`; `ci.yml:201`
  (`PREVIOUS_HELPER_TAG: v2.90.0`); `docs/ops/os-maintenance.md` and the report ("Old helper after a rollback:
  never sees a plan record")

**Description.** v2.91.0 already has the plan directory (Check now, slice 6), and it reads every entry strictly. A
version 4 record has fields it does not know.

**Scenario (run, real v2.91.0 helper, both releases).** The new helper runs Security only. Then the v2.91.0 helper gets
Check now. It exits 1 with `plan history entry "…" is not usable: json: unknown field "plan"`, and writes no record.
This repeats on every Check now until root deletes the file. Patch everything with v2.91.0 still works (run). The CI
step and the AC-071 test pin v2.90.0, which does not know the directory, so they cannot catch this.

**Smallest fix.** The ops doc and the CHANGELOG say what going back to v2.91.0 does, and give the one root step that
makes Check now work again. CI pins the release that is deployed (v2.91.0) as the previous helper, and the AC-071
test covers Check now after a Security only record. Whether v2.91.0 can be made to cope is the architect's decision.

**Test.** The C25 step with v2.91.0: Patch everything passes. Check now shows the documented refusal, and passes after
the documented step.

### LOW

#### S9-06: After a stop, the automatic marks are lost for good and no record says so

- **Location:** `steps.go:146-149` (a stop returns before `RestoreMarks`); deviation 4

On both releases (not only apt 2.6), a stop or KILL in the middle of the install leaves `sec-a` and `sec-b` marked as
manual. Repair and the next Security only run do not put them back, and nothing says so. The record of the stop does
not mention marks. The only effect is that `autoremove` later keeps those packages. **Fix:** the text of a stopped
run says that some packages may now be marked as manually installed, as the success path already does. The docs say
the same. **Test:** real apt, stop during the install: the summary contains the marks sentence.

#### S9-07: The counted security sources are never named, and the key sentence is a fragment

- **Location:** `section.go:991` (key sentence), `section.go:595` (`SecurityLists.Sources()`, no caller outside tests), `steps.go:350-370`

FR-036 and ADD 6.5 (line 1442) want "Security lists from: HOST (…)". On apt 2.6 the name is the only hint of a
look-alike archive (S8-19, S8-20). The result shows only the key sentence, as a fragment after a full stop: "…left
out: …. this apt version does not report signing keys." (run, bookworm). **Fix:** one sentence "Security lists from:
NAMES (KEY SENTENCE)." Overlaps QA DEF-4. **Test:** both releases: the summary names the source.

#### S9-08: An installed result does not say what was installed

- **Location:** `steps.go:388-401`; `security_only.go` (the agent sends only the tail of apt's output)

"Installed 2 security updates." names no package and no version (FR-031, AC-029, ADD 6.5). The `verify_failed`
summary gives a number; the names are only in a 600-byte output detail. `Plan` and `Difference` stay in root's record.
**Fix:** the list of changes ("NAME OLD -> NEW", bounded), and the names that differ. Overlaps QA DEF-3.

#### S9-09: The refresh after a failed install runs after the record is closed, and its notes are lost

- **Location:** `steps.go:181-202`; `worker.go` (`failed` finishes the record)

On the failed paths, `r.failed` finishes the record first, then `closeSection` and `postRefresh` run up to 5 minutes of
`apt-get update`. Probe: when that refresh starts, the record is already final and the locks are closed. The stored
record has no `refresh_after` note. The agent has released the host lock, so a Repair started now meets "unit busy".
**Fix:** on every path, close the section, then refresh, then finish the record (ADD AD-004 order). **Test:** the probe.

#### S9-10: The run's end time is wall-clock time; a clock set back stretches the install past the unit limit

- **Location:** `worker.go:95` (`now()` uses `.UTC()`, which drops Go's monotonic reading); `section.go:814`

Probe: the clock goes back 20 minutes during a 4-minute refresh. The download gets a timeout of 30:48. The install
starts 24 real minutes after the start, with a timeout of 25:47. systemd ends the unit at 35:00 real time and kills
dpkg in the middle. That needs a clock step backwards during a run, so it is rare. **Fix:** compute the end and every
remaining time from a monotonic clock. **Test:** the probe asserts that the install timeout plus its start is at most
`PlanRunBudget` in real time.

#### S9-11: The limits before the download are not the upper bound that the budget table states

- **Location:** `planbudget.go:132-140`; `EarlyCheck` (15 s for each of 3 commands); `ReadState` (15 s for each of 4);
  `limitList` (per list)

Probe: the per-command limits before the download add up to 12:15, plus 2:00 lock wait = 14:15. The table says 13:00,
and the early check alone is 45 s, not 15 s. Kill graces are not counted, and more lists add more. Nothing unsafe
follows: download and install check the time that is left, so a slow plan installs nothing. **Fix:** a deadline per
step, as for the steps after the install (S8-18), or the true sum in the table and the budget test.

#### S9-12: Texts that do not match the case

- An install that could not start (`section.go:826`, `Interrupted` from an error) reads "did not finish in time and was
  stopped" (probe).
- R11 for Security only says "Select them too, or use Patch everything". The FRD says "Use Patch everything." (QA DEF-5)
- After a killed helper, `noResultText` advises "use Check now". Check now is then refused with "a Security only run did
  not finish; use Patch everything to recover" (probe).
- The detail of a refusal (R13 "no archive row", R11 names) stays in root's record. `mapSecurityRecord` drops `Output`
  for refusals, so the duty "say so in the result" is not met.
- The dialog does not name the server (FR-026, AC-025). `resultLine` styles by step only, not by status.
- A failure of `RestoreMarks` without names does not say "rIOt could not check which packages are now marked as manually
  installed." (ADD duty).

#### S9-13: Docs, comments and the report claim things the code does not do

- CHANGELOG and ops doc: proof by "source, signature and index". Only the `Signed-By` name is read, and on apt 2.6
  nothing is.
- Ops doc: "A kill at any step leaves … the locks free … and the list times put back". A KILL cannot put anything back
  (a KILL after a good refresh left the new time), and S9-01 shows dpkg running on after a stop.
- `patch_steps.go:26`: `PatchStepInstallFailed` "Nothing changed". It is also the step of a cut install that changed
  packages.
- The report, deviation 3: "the result is then `verify_failed`". The code writes `install_failed`.
- The report, deviation 7: "no installs happen there" (S9-04). The report: an old helper "never sees a plan record"
  (S9-05).
- Missing docs duties: a held or pinned member blocks its family; `quiet "2"`; how to set `Signed-By`, and that it does
  not help on apt 2.6; Raspberry Pi rebuilt packages; every source must be reachable, or the refresh refuses.

## 3. Answers to the questions

1. **Can anything outside root get text into a root command, or cause an install beyond T within F?** No path found.
   The version 4 request has exactly `version`, `command_id` and `mode`. Run: version 5 with either mode,
   `packages`, version 4 with `selected` or `full`, version 1 with `security_only`, a duplicate key and `"Version"`.
   All eight refuse with exit 1 and write no record. Names reach apt only from apt's own output, after a grammar
   check, an equality check against T and `--`. The environment is fixed. The agent and the server add nothing.
2. **Is every state between plan and result safe?** Mostly. Locks are OFD locks and were free after every KILL. The
   plan is saved before the download. A run after a crash refuses with R14 until Repair (run). A failed refresh puts
   the list times back (run). The gaps are S9-01 (dpkg outlives the stop), S9-09 (order after a failed install) and
   S9-06 (marks).
3. **Can "installed" or "nothing to do" be shown without proof?** No. `installed` is written only in
   `markInstalled`, from a `VerifiedInstall` of the same open section and a command that succeeded. "No security
   updates are available" needs `NoneAvailableProven()`. A stopped, killed or timed-out run never read "installed" in
   any scenario. Agent recovery loses results (S9-04) but never invents one.
4. **S8-01 to S8-12, S8-13 to S8-22 and the slice 9 duties.** Closed in the wired code: S8-13 to S8-18 (with tests),
   duties 2 to 10 and 12. Partly closed: S8-20 and S8-21 (the library has `Sources()` and the key sentence; the worker
   shows only the sentence, S9-07), duty 11 (S9-07), duty 13 (the rebuilt-package sentence is there; the docs on held
   and pinned members are missing, S9-13), duty 14 (C30 runs through the worker on real apt; C34 runs only scripted).
5. **Mixed versions and rollback.** The new agent with an old helper refuses with R3. An old agent never sends the
   mode. `checkAutoPatch` sends `{"mode":"full"}` only (`auto_update.go:578`). Bulk patch refuses new modes. Version 5,
   `packages` and Patch selected are refused by the helper (run), the agent and the server (read and their tests).
   Rollback to v2.91.0: S9-05.
6. **Bounds.** Checked against the code: package limit 110 refuses and does not cut; 100 left-out names; record
   limits (quiet worst case about 185 KB, under 192 KiB); output tails; no retries. Steps after the install add up to
   33:55, as stated. Not upper bounds: before the download (S9-11), and the wall clock (S9-10).
7. **Server and dashboard.** The handler accepts exactly `{"mode":"security_only"}` and only for a device that exists
   (404 otherwise). Top-level keys are closed, case variants are refused, and the refusal names the side that is
   old. The dashboard sends exactly that body after a confirmation and shows root's text as text. Remaining text
   points: S9-12.

## 4. Deviations of the report

| # | Deviation | Verdict |
|---|---|---|
| 1 | `Step` and `LeftOutNames` in the plan record | **Accept.** The step comes from fields. Carry the reason and detail as well (S9-02) |
| 2 | Marker `agent_security_only` | **Accept.** A v2.90.0 agent that reports `[]` with a new helper is still told "helper too old"; this is the existing Check now behaviour |
| 3 | No `Verify` after a timed-out or interrupted install | **Accept.** It must not run while dpkg may still run (S9-01). Correct the report: the step is `install_failed`, not `verify_failed`. After S9-01 is closed, a comparison without `check` may list what changed; that is optional |
| 4 | No apt command after a stop | **Accept**, as ADD AD-004 says. State the marks (S9-06) |
| 5 | `renderResult` prop of `CommandProgress` | **Accept** |
| 6 | `limit*` constants moved to `planbudget.go` | **Accept** |
| 7 | Recovery falls back to the old path without a plan record | **Must change** (S9-04) |

## 5. Conditions

**G** is a Go test, **A** a real apt fixture on bookworm and trixie, **L** Linux as root.

| # | Finding | Passing test |
|---|---|---|
| C35 | S9-01 | A: stop and time out during a slow `postinst`; afterwards no dpkg is alive and an immediate Repair succeeds |
| C36 | S9-02 | A: a plain pin on a security package; the text names it as a security update not installed, with the reason and "Use Patch everything" |
| C37 | S9-03 | G: the agent's wait is at least `PlanRunEndsByItself`; at the deadline the command is detached and recovered |
| C38 | S9-04 | G: both recovery windows report root's record |
| C39 | S9-05 | L: the C25 step with v2.91.0, Patch everything and Check now after a Security only record, as documented |

## 6. Done well

- `installed` has one writer and needs a value that the open section itself returned. The AST test guards it.
- The request is closed on every layer, and malformed requests leave no record (run).
- Names come from apt and are checked against T. Nothing from the request, the agent or a repository label reaches
  argv.
- A crash or KILL never left a lock held or a record that says "installed". The next run refuses until repair (run).
- Kernel, GPU, held and pinned family members are left out (AC-075 on real apt, both releases).
- The badge, the cooldown SQL and auto patch do not count the new mode. `repairSuggested` covers it.
- A maintainer script that leaves a background process did not break a run (run).

## 7. Not checked

- ARM, Ubuntu, Raspberry Pi OS, mirror lists, a real `Signed-By` key, Proxmox, ZFS and GPU hosts.
- The real unit under systemd: the S9-01 scenarios were run with signals sent by hand. That systemd keeps the unit
  "deactivating" while dpkg lives is read from the unit file, not run.
- PostgreSQL tests, `npm run test:run` and `tsc`. The dashboard was read only.
- QA's uncommitted test files in the worktree were read, not run.

## 8. Verdict rationale

No CRITICAL or HIGH finding: every open point fails closed, and the core properties (closed input, install within T,
`installed` only with proof) were proven by running the real helper on both releases. S9-01 to S9-05 are MEDIUM
and have clear fixes that need no new design. They must be closed before the merge, because the merge ships the
first root install from its own plan to the fleet. LOW findings may follow within the slice. QA verifies C35 to C39.

## 9. Runs that ended after the text above was written

- `go vet` for `maintenance/...`, `riot-maintenance` and `agent` on Linux amd64: clean.
- `go test -race` on Linux amd64 (golang:1.26, root, `--network none`): `maintenance` (250 s), `planrun`, `agent` (846 s) pass. `server/handlers`, `server/commands` and `server/updatesview` pass. The agent package needs more than the 10-minute default timeout under `-race` (the first try timed out in `TestUpdateStack_AC009_InvalidProjectNameRefused`, a Docker-update test that slice 9 does not touch); with `-timeout 28m` it passes. CI should set a timeout for it.
- The AC-077 real apt fixture (stop at every command) passes on both releases (785 s each). As S9-01 says, it never stops a running dpkg, so it does not prove the stop.
