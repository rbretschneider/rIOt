# Security Code Review: PATCH-DASH-001 slice 6

**Story ID:** PATCH-DASH-001, slice 6 (Check now)
**Reviewer:** Security Researcher Agent (Opus 5.5)
**Date:** 2026-12-16
**Scope:** `origin/main...ef934ad`. Later commits were not reviewed.
**Verdict:** APPROVED WITH CONDITIONS

No CRITICAL, HIGH or MEDIUM finding. Seven LOW, four INFORMATIONAL. No way was found to make the root helper do more than one list refresh, and no state of the new directory stops Patch everything.

- **Before merge:** S6-01, S6-02, S6-05, and the written change of FR-046 and AD-007 named in "The two differences from the ADD".
- **Before QA sign-off, or a written decision by the architect:** S6-03, S6-04, S6-06.
- **For awareness:** S6-07 to S6-11.

## Attacker

The attacker controls the account `riot`: its files, requests, environment, the moment and number of starts, and every sudo rule of that account. A hostile repository controls its metadata. A hostile agent controls everything it reports. Root, the kernel and root-owned files are trusted.

## Answers to the questions

| Question | Answer |
|---|---|
| Can a version 3 request start anything but the one refresh? | **No.** The request picks no argument. 75 variants of the command were refused |
| Did versions 1 and 2, or the old command check, change? | **No.** 2.1 million fuzzed inputs gave the same answer from the old and the new parser. `CommandAllowed` is unchanged and refuses the strict refresh |
| Can the caller influence the command? | **No.** A hostile `PATH`, `APT_CONFIG`, proxy and locale did not reach it. The host's own apt configuration, hooks included, applies as it does for `full` |
| Can `riot` change the new directory? | **No.** Create, rename, delete, link, hard link, change mode and append all failed. `riot` can read the records, as intended |
| Can the new directory stop `full`, `security` or `repair`? | **No.** 13 damaged states, one at a time: `full` ran in each. `security` and `repair` take the same path; only `full` was run. The one permitted effect is the count towards the run limit |
| Can Check now bypass the run limit? | **No** |
| Can Check now use the run limit up? | **Yes, as FR-046 and FR-059 accept.** See S6-09 |
| Can a check and a patch run overlap? | **No.** The second start ends with "maintenance exclusion is busy" |
| Can anything but an administrator session send the action? | **No.** One route, behind the session and same-origin checks. No bulk, automatic or scheduled path sends it |
| Can a hostile agent influence the decision for another host? | **No.** Facts, commands and reports are tied to the device |
| Does any path retry or grow without a bound? | **No.** See "Bounds" |

## Findings

### LOW

#### S6-01: A backup file is committed

**Location:** `internal/maintenance/planstore_linux_test.go.bak`, added in `cf7b753`
**Proved by running:** yes, `git diff --stat`

An older copy of a test file, 400 lines. It is not compiled and holds no secret. It would stay in a public repository and can mislead a later reader, because its test differs from the real one.

**Required:** the file is not part of the merge.

#### S6-02: One slow answer of the helper is remembered as "too old" for 10 minutes

**Location:** `internal/agent/extra_updaters.go:195` (`helperCapabilities`); the same rule in `extraRootFacts`
**Proved by running:** yes, with the agent's test rig

The claim "a cancelled question is not cached" is true for a cancelled caller. The question also has its own limit of 5 seconds. When that limit is hit, the caller's context is still alive and the failure **is** cached.

**Trigger:** the first answer runs into the 5-second limit; the helper is healthy again at once. Check now then answers `refused_helper_too_old`: "The maintenance helper on this host is too old. Re-run install.sh as root on this host."

For up to 10 minutes the host also reports no patch actions, so the server says the same. On a slow host under load this tells the owner to run an installer as root for no reason. The ADD (12.4) names the duty: the cache "must not hide a working helper once actions are sent".

**Required:** a question that failed without an answer from the helper is not kept as an answer. Only a real answer, or a helper that is provably absent, may be cached.

#### S6-03: An orderly agent stop during a check reports a failure that did not happen

**Location:** `internal/agent/patch_actions.go:192-198` (`observeCheck`)
**Proved by running:** yes, with the agent's lifecycle rig

After a crash the agent finds the record again and reports the true result. After an orderly stop it does not. The stop waits 20 seconds and then cancels. The observer turns that into a final result and the marker is removed, so nothing is recovered at the next start.

**Result seen:** `status=error step=refresh_failed reason=shutdown`, "the check did not finish in time; nothing was installed". The helper goes on as its own unit and can succeed. The text is wrong as well: time was not the reason.

No limit is bypassed and the host lock is released correctly. The server's record is wrong, and the owner waits 10 minutes for a check that worked.

**Required:** a check that is still running when the agent stops in an orderly way is recovered like one after a crash, within the existing 9-minute bound.

#### S6-04: The server allows a check moments before root does

**Location:** `internal/server/updatesview/availability.go:95`; `internal/maintenance/plan_worker.go` (`checkWait`)
**Proved by running:** both halves, separately

The server counts from the creation of the command. Root counts from the start of the run, which is always later: seconds over the WebSocket, longer by heartbeat. The button becomes active at exactly 10 minutes.

**Trigger:** a run that started 597 seconds ago makes root refuse: "Try again in 1 minute". At the same moment the server already accepts, because its command is 600 seconds old. The refused command now counts on the server for another 10 minutes and uses one run of the hourly limit.

**Required:** when the server offers Check now again, the root side must already accept it.

#### S6-05: Two statements in the docs are wrong or missing

**Location:** `docs/ops/os-maintenance.md:653` and `:655`
**Proved by running:** yes

- **Line 653:** "at most 256 names are read, and more than that stops the start." It contradicts the sentence before it. With 300 unknown names `full` ran; only Check now refused. The names then also add nothing to the run count.
- **Line 655:** names only the run limit for the root side. Root enforces the 10 minutes too. The text should also say that an attempt refused by the agent or by root counts on the server.

The report of the slice (line 95) says that a missing directory gives "the helper's own message". It does not: see S6-06.

**Required:** correct the statements.

#### S6-06: `doctor` says "root-owned; only root writes it" without looking

**Location:** `internal/agent/doctor_plan.go:22-23`; `internal/agent/patch_actions.go:189`
**Proved by running:** yes

`doctor` tests only that the path is a directory. A directory with mode 0777 that belongs to a normal account and holds a damaged file was reported as a pass with that text. The helper refuses such a directory.

The state is also hard to find from outside. The helper writes no record, so the dashboard shows "maintenance service ended without a validated terminal result" after about 10 seconds, and the button stays available. The true reason is only in the root journal. One damaged file stops Check now until root removes it. That refusal itself is the design (C20).

**Required:** `doctor` claims only what it has tested. It names wrong owner, group or mode, and an entry that the helper would refuse.

#### S6-07: Control and bidirectional characters of a repository reach the stored output

**Location:** `internal/maintenance/plan_worker.go` (record output); `internal/models/command_policy.go:575` (`SanitizeText` removes only NUL and invalid UTF-8)
**Proved by running:** up to the root record and the helper's output, on bookworm and trixie. From there to the dashboard by reading

A repository that changes its `Origin`, `Label` or `Codename` makes apt print the new value as it is. Escape sequences, a terminal title sequence and U+202E (right-to-left override) all arrived in the record. Whoever controls the metadata of one configured repository can do this. The HTTP reason text is cleaned by apt and is not a way in.

The effect is small. The text is bounded, JSON-escaped in the record, and shown as text, so there is no script. U+202E can reorder a line in the output view. Added text can only make a refresh count as failed, never as successful. The output of `full` has always behaved this way, so this is not new to the slice.

**Required:** none for this slice. A follow-up should apply to command output the rule that the collectors already apply to package texts.

### INFORMATIONAL

#### S6-08: A very short file name crashes the helper instead of refusing

**Location:** `internal/maintenance/planstore_linux.go:116`
**Proved by running:** yes

The name is cut before its length is tested. A valid record under a name of fewer than five characters ends the helper with a Go panic, exit 2. Only root can create such a name, only Check now is affected, and nothing runs. `full` ran normally beside it. **Property to hold:** every unknown name gives the normal refusal line.

#### S6-09: Refused checks use up the hourly run limit within seconds

**Proved by running:** yes. Twelve check requests took 13 seconds. One refreshed, eleven were refused by the 10-minute rule, and `full` was then refused for the hour.

FR-046 and FR-059 ask for exactly this, and a compromised agent can already refuse to patch. It is now faster, because a refused check costs no work.

It also concerns honest use. At a limit of 6, which is the lowest setting and the value after a fault in the file, one check every 10 minutes fills the whole limit, and automatic patching is refused too. The docs should say so.

#### S6-10: Two small gaps that the other side covers

- **Server, by running.** If a first check is created **and ends** between the 10-minute test and the insert of a second request, the second is accepted. That needs an agent that refuses within milliseconds. Root's own rule holds. Twenty simultaneous requests created one command.
- **Agent, by running.** `holdMaintenanceBusy` (`internal/agent/maintenance.go:440`) knows only `os_update`. Between the hold barrier and the start of the unit, the hold manager can therefore begin its work during a check. By reading: a refresh and a hold change use different locks, so no harm follows.

#### S6-11: Formatting

`cmd/riot-maintenance/main_linux.go` and `internal/maintenance/rotate_linux.go` were formatted on main and are not any more (`gofmt -l`). CI does not test this.

## The two differences from the ADD

**(a) An attempt that the agent refused counts towards the server's 10 minutes: acceptable, not a security defect.** The rule errs on the safe side. The other choice would let the agent lift the server's limit by writing `refused_` into a step, which ADD 12.4 forbids. The cost is a wait of up to 10 minutes on that one host. Patching off, no apt, an old helper and an offline host are refused by the server first and create no command, so only a busy unit, the run limit and root's own refusal remain.

It does contradict the words of FR-046 and the server row in AD-007. **Condition:** both are amended before the merge. The text "Checked recently" is then not quite true for such an attempt; the architect should decide whether that is accepted. S6-04 makes the case more common and should be solved with it.

**(b) The new step name `refresh_failed`: acceptable.** It does not start with `refused_`, so nothing can mistake it for a refusal. No server rule depends on it. It differs clearly from `refused_refresh_failed` (R15). It belongs in the result table of AD-008.

## The last two commits

| Commit | Result |
|---|---|
| `22635ca` (merge) | Only the capability line, a comment and the changelog were combined by hand. The new test that compares the refusal codes is right. Nothing else was slipped in |
| `ef934ad` (guard) | **Not weakened beyond the stated case.** Still caught: the bare type name, a field **of** the library type, the embedded type, and `maintenance.Refusal` from another package. Also exempt now: a function parameter that is named `Refusal`. It refers to nothing in the library, so this is harmless |

## Conditions of the design review for this slice

| Condition | State |
|---|---|
| SEC-005 / C8: the previous helper never sees the new records | **Met.** Run with the v2.90.0 helper beside real check records |
| SEC-018 / C20: damage never stops existing modes; new actions refuse | **Met.** Damaged record, unknown file, damaged `running.json` and missing directory, and nine more states |
| SEC-024 / C26, agent part: an unfinished check blocks nothing | **Met.** Helper by running, agent by the branch's tests |
| C9: the run limit counts both directories | **Met** |
| C10 / SEC-007: a failed list gives a failure and keeps the list age | **Met,** also with five host settings that change apt's messages or behaviour |
| AC-053: no new sudo rule; directory root:riot 0750; link or wrong owner refused | **Met** |
| AC-055: many checks take no room from patch runs | **Met,** also at a limit of 24 after the 14th check was refused |
| Rest of AC-081: the agent counts by root's rules | **Met,** by reading and the branch's tests |
| FR-045: `allow_patching` is required | **Met** at server and agent. The helper does not test it, as ADD Section 10 states |
| 12.4: the capability text and its parser change together | **Met.** The parser needed no change |
| 12.4: the cache must not hide a working helper | **Not fully met:** S6-02 |
| 12.4: the server's limit does not rest on the step | **Met** |
| 12.4: one action constant, one decision for page and endpoint | **Met** |
| 12.4: an old agent is not told to re-run the installer | **Met** |
| FR-046: 10 minutes at server and root | **Met at both.** The wording differs, see (a), and the edges do not fit, see S6-04 |

## Bounds

| Thing | Bound | Checked by |
|---|---|---|
| Records | 29 records, 8 MiB. A check's output 24 KiB; the worst encoding was 172 KB against the limit of 192 KiB | Running, branch's tests |
| A refresh that ignores the stop signal | Ended after 312 seconds, record written | Running |
| Full state disk | No refresh starts, no file is left behind, `full` still runs | Running |
| Names read in the directory | 256, plus 1,024 old temp files per run | Running, reading |
| Agent | 9 minutes, or ten looks at an idle unit. No retry | Running, reading |
| Server | One active command per host key, 30 minutes in the queue, 15 minutes to run | Reading |

**What can grow:** the root journal gets a few lines for each refused start, as before this slice. The journal's own limits and systemd's start limit apply.

## What was tested

By running, with the real helper built from `ef934ad` in containers without network. `systemctl` was a stub; apt and dpkg were real unless noted. The main probe, the repository probes and the apt settings ran on bookworm and trixie, the rest on bookworm.

| Test | Result |
|---|---|
| 33 malformed version 3 requests | All refused, no record, no command |
| One check with a local repository | Lists refreshed; packages and `/etc` unchanged |
| Kill in the middle of a refresh | `full` runs at once; the next check closes the old record and is refused by the 10-minute rule |
| Stop signal in the middle of a refresh | Record "interrupted", list age unchanged |
| Installer step, taken out of `install.sh`, against 7 existing states | Link, dangling link, file, foreign owner and group-writable stop it. A safe directory keeps its content |
| The branch's root-side tests | 64 pass in the records package, 2 skipped; the helper's tests pass with 1 skipped |
| Going back to v2.90.0 | Both tests pass |
| Server and agent probes | Used the branch's test rigs with replaced database and system calls |

## Not verified

- A start by real systemd, its start limit, and delivery through a real agent.
- The complete installer. Only the lines for the new directory were run; its test suite was read.
- The query against a real PostgreSQL. It was read, and the branch's result for it was taken from the report.
- The dashboard in a browser. Its code was read.
- A host whose kernel allows hard links to foreign files (`fs.protected_hardlinks=0`). There `riot` could add a second link to a record. By the tested state "second link", Check now would then refuse and `full` would still run.
- Refresh times on the slowest host.

## Good decisions

- The existing modes meet the new directory only through a function that cannot return an error.
- Check now has its own command check, so the old one did not have to grow.
- The record is written before the refresh starts. No refresh can escape the count.
- The page and the endpoint use one decision.
- The 10-minute rule on the server uses only columns that the server owns.

## Second pass

**Reviewer:** Security Researcher Agent (Opus 5.5)
**Date:** 2026-12-16
**Scope:** `ef934ad..de61c5e`, the fixes
**Verdict:** APPROVED. Nothing blocks the merge.

No CRITICAL, HIGH or MEDIUM finding. The fixes add two LOW and two INFORMATIONAL findings. The written changes of FR-046, AD-007 and AD-008 that the first pass asked for are done.

### State of the findings

| Finding | State | Evidence |
|---|---|---|
| S6-01 | Closed | The `.bak` file is gone |
| S6-02 | Closed | Run: no answer gives step `precheck` with the new sentence. The next question, with a healthy helper, refreshes |
| S6-03 | Closed | Run: after an orderly stop there is no result, and marker and host lock stay. Recovery reports and unlocks |
| S6-04 | Closed | Run on PostgreSQL 16: ended 9:59 ago is limited, 10:00 ago is offered |
| S6-05 | Closed | Both sentences are corrected. Run: with 300 names the old modes still work |
| S6-06 | Closed, with the rest in S6-12 | Run: 22 directory states, as `riot` and as root |
| S6-07 | Open as agreed | No action in this slice |
| S6-08 | Closed | Run: valid records named `a`, `abcd`, `.json` and `x.json` give a normal refusal, no panic |
| S6-09 | Closed | The sentence is in the README, the changelog and the operations document |
| S6-10 | Open as agreed | Unchanged |
| S6-11 | Open | `cmd/riot-maintenance/main_linux.go` and `internal/maintenance/rotate_linux.go` still fail gofmt. Both were formatted on `main`. Layout only |

### New findings

#### S6-12: Check now is refused for a record that root accepts

**Severity:** LOW
**Domain:** Availability
**Location:** `internal/maintenance/plandir_linux.go`, `inspectPlanDirOnce`

**Description:** If the agent account may not read one record, the inspector answers "unsafe". The ADD says that root decides when the agent cannot read. Only a directory that cannot be read is handled that way.

**Scenario:** Root restores the records directory from a backup and a record ends up with mode 0600 or group `root`. Check now then always answers "needs review by root". Run with both cases: the agent's check says unsafe with "permission denied", while the real helper accepts the directory and refreshes the lists. `doctor` run as root says "usable", so the owner gets two opposite answers. Patch everything and Repair are not affected.

**Required:** A permission error on a single record must count as "not readable for the agent". Root then decides, and `doctor` says to run it as root.

**Blocks:** Nothing. Fix before QA sign-off, or record the decision.

#### S6-13: The README no longer says that Check now needs the patching opt-in

**Severity:** LOW
**Domain:** Documentation
**Location:** `README.md`, section "Check now"

**Description:** The fix replaced the line that named `commands.allow_patching: true`, an apt host and an online host. The older 10-minute line that should have been replaced is still there, two lines below the new one.

**Scenario:** An owner who keeps patching off reads the section and cannot tell that this setting also stops Check now. The code does still refuse.

**Required:** The README must name the opt-in again and state the 10-minute rule once.

**Blocks:** Nothing. Fix before QA sign-off.

#### S6-14: After the server clock is set back, one old row hides newer checks

**Severity:** INFORMATIONAL
**Location:** `RecentUpdateCommands` in `internal/server/db/command_repo.go`, `actionFor` in `internal/server/updatesview/availability.go`

The query takes the newest end first. The rule then ignores that end if it lies 10 minutes or more ahead.

**Scenario:** The server clock ran one hour ahead during a check and is then corrected. Run on PostgreSQL: a second check that ended one minute ago no longer limits the next one. This lasts about as long as the clock was wrong. Shortly before the old end is reached, the limit can last almost 20 minutes instead of 10.

Root keeps its own 10 minutes, so no extra refresh runs. Each attempt that root refuses still counts towards the run limit. An agent cannot cause this, because the server writes these times.

**Property to aim for:** A time too far ahead is left out row by row, not after the newest one was chosen.

#### S6-15: An oversized answer of the helper counts as no answer

**Severity:** INFORMATIONAL
**Location:** `capabilitiesAt` in `internal/agent/extra_updaters_linux.go`

The ADD counts an exit with any text as an answer. Text over the size limit is treated as "did not answer in time", which is the wrong reason. The program file belongs to root, so there is no attack. Reports still ask at most once in 60 seconds.

### Answers to the questions

- **No answer, so the report lists what the agent can send.** This bypasses nothing. The list only offers the button. Without an answer Check now writes no request, and an old helper refuses version 3 itself.
- **Reuse of an old answer.** It is tied to device, inode, size and both times of the helper, the policy file and the drop-in. Only root can change these files. An empty signature never matches.
- **`Detached`.** No way was found to lock a host for good. The lock is in memory, and the agent's context is cancelled only just before the process ends. After a restart, recovery has a 9-minute limit. Run: an idle unit ends it after ten looks, and a `systemctl` that always fails ends at the limit. Both times lock and marker were gone.
- **`InspectPlanDirectory`.**
  - It only reads. Names, inodes, rights and times were the same before and after in all 22 states.
  - Links, a pipe and a 5 GiB file are refused without being read.
  - The largest allowed directory, 256 records of 1 MiB, took 1.8 seconds and 25 MiB of memory.
  - 28,058 looks during constant replacement of a record gave no false fault.
  - File names are shortened and control characters escaped. The dashboard gets one fixed sentence. Only `doctor` shows the fault.
- **70 minutes.** An agent can prolong the limit only by reporting late, and never beyond 70 minutes after the command was created. Run: created 69 minutes ago and ended now is limited, 71 minutes ago is offered. An agent cannot set the states "cancelled" or "expired", which would lift the limit.
- **`checkPlanEntry` before size and order.** The conditions are the same as before. Only names shorter than `.json` behave differently: they are refused instead of crashing the helper.
- **Existing modes.** `full`, `security` and `repair` (version 1 requests) ended with exit 0 in each of the 22 states. This closes the gap of the first pass, which had run only `full`. The fixes do not touch the code of versions 1 and 2. Version 2 was read, not run again.

### What was run

- The real helper from `de61c5e` in containers without network (bookworm), with a stub for `systemctl`.
- Own probes for the agent on the branch's test rigs, and for the query on PostgreSQL 16.
- The branch's tests: the records package as root in a container (exit 0, 8 skipped), and the agent, handler, view and records packages on the development machine. All passed. The tests of `RecentUpdateCommands` passed on PostgreSQL 16.

Only read: the dashboard tests and the documents. Not run: a start by real systemd, delivery through a real agent, the installer (unchanged), and trixie in this pass.
