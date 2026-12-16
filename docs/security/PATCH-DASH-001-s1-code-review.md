# Security Code Review: PATCH-DASH-001 slice 1

**Story ID:** PATCH-DASH-001, slice 1 (history rotation, run limit, hold time)
**Reviewer:** Security Researcher Agent (Opus 5.5)
**Date:** 2026-12-16
**Scope:** `origin/main` (v2.90.0) to `015dd03`. Later commits on the branch were not reviewed.
**Verdict:** APPROVED WITH CONDITIONS

No CRITICAL or HIGH finding. One MEDIUM and four LOW. Conditions:

- **Before merge:** S1-01 and S1-05 (documentation), S1-02 (a small change in one function and its test).
- **Before merge, or a written decision by the architect:** S1-03 and S1-04.

## Attacker

The attacker controls the account `riot`: its files, requests, environment, the moment and number of starts, and every sudo rule of that account. A hostile repository controls package names, package contents and output. Root, the kernel and root-owned files are trusted.

Not counted: where `riot` is in the `docker` group it can already become root.

## Answers to the questions

| Question | Answer |
|---|---|
| Raise the limit, or make root read it from elsewhere | **No.** Links, a second link, a foreign owner, loose modes, a pipe, a directory and a linked or foreign parent directory all give 6. No request, environment variable or agent file is read |
| Bypass the limit | **Only if the host clock goes back** (S1-03). `riot` cannot set the clock |
| Make root delete, move or overwrite something else | **No way found.** Deletion uses a canonical UUID name on the open directory, after checks for owner, type, link count and content |
| Delete a record that should stay | Records of the last 60 minutes: only with a clock that went back (S1-03). Older records: **yes**, with runs that change nothing (S1-01) |
| Stop patching for good | Not through the limit, which ends within the hour. **One state needs root to clean up:** more than 256 directory entries (S1-02) |
| Stop holds from being put back | **No.** Recovery runs before the setting, the limit and the history, also in the state of S1-02 |
| Exceed 28 records or 10 MiB | **No.** Temp files are outside this bound (S1-02) |
| Crash in the middle of a rotation | By code reading: fewer valid records, nothing else. A temp file can stay and is removed later |
| Installer and a file that already exists | **Not abusable.** Unsafe files and directories stop it before the first change |
| Older helper or agent | Reads everything correctly. A leftover temp file stops an older helper (S1-05) |

## Findings

### MEDIUM

#### S1-01: `riot` can push out all old patch records with runs that change nothing, and the docs say the opposite

**Location:** `docs/ops/os-maintenance.md:621` and `:624`; behaviour from `internal/maintenance/rotate.go`, `ClassifyRecord`
**Proved by running:** yes, with the loop started as root using arguments that the sudo rule allows

`riot` may run `apt-mark hold` and `unhold` through sudo. Both take the dpkg lock for a moment. If that happens while a run executes `dpkg --configure -a`, the step fails, the record gets a `[repair]` section, and it becomes class "patch" although nothing changed.

**Trigger:** 15 patch records, 10 hours old. Two loops of `apt-mark hold` and `unhold`, then `repair` requests. All 6 observed runs failed at the lock and became class "patch". Runs 2 to 6 each deleted one real patch record. At 12 runs per hour, 15 records are gone in under two hours.

AD-006 accepts that a compromised agent can push out old records. The problem is what the owner is told:

- Line 621: "Quiet runs therefore never push out a record that changed packages." Even without an attacker, one quiet run can remove one such record, as AD-006 says.
- Line 624: the `sha256` "is the only trace" on a host with its journal in memory. That hash is in the journal line, so it is lost too.
- SEC-023 and AD-006 require the docs to say that on such a host a compromised agent can remove the trace of its own runs. The docs do not say it.

**Smallest fix:** correct both sentences and add the missing one. State that `riot` can make any run count as "patch". Leave the classification rule "any doubt is patch" as it is.

### LOW

#### S1-02: More than 256 directory entries stop patching until root cleans up

**Location:** `internal/maintenance/rotate_linux.go:44`, called by `CheckRunLimit` and `makeRoom`
**Proved by running:** the blocked state and the creation of temp files, yes. The whole attack through reboots, no

The bound counts temp files. Above 256 entries `readHistory` fails before the sweep, so old temp files are never removed and every later start fails as well.

**Trigger:** 257 temp files, each 3 hours old: every start answers `root state has too many entries; operator review required`, and all files stay. With 256 entries in total the next run removed all of them.

Temp files come from `riot-agent-apply`, which does not handle SIGTERM. In a test, 400 kills while it wrote `update.json` left 373 temp files. `riot` can start that program with sudo but cannot kill it. The lever found is a reboot at the right moment, which leaves about one file each time. So the attack needs roughly 250 reboots. This is why the finding is LOW.

The previous helper was already stopped by one such file, so the slice improves this. It does not heal itself in every case, and that is what the sweep is for.

**Smallest fix:** do not count names that match `IsTempRecordName` toward the bound. The test "the directory listing is bounded" uses temp names for its 257 files and must use other names.

#### S1-03: A clock that goes back opens the limit and the 60-minute protection

**Location:** `internal/maintenance/rotate.go:86`, `InRunWindow`, used for both the count and the protection
**Proved by running:** yes, with the real helper. The clock was simulated by moving the record times

Times in the future are not counted. Records dated in the future are not protected, and they are deleted first.

**Trigger:** 12 runs within the hour, the 13th refused. All record times moved 50 minutes ahead, which equals a clock that went back 50 minutes. Then 12 more runs were admitted, and the last of them deleted a patch record that was really less than an hour old. Result: at least 23 runs in one real hour at a limit of 12.

`riot` cannot set the clock, but it may reboot the host. On a host without a hardware clock the time after a start comes from a saved value. After an orderly reboot that value is normally only moments old, so the gain is small. It is larger after a power cut, or where no time is saved. The unit does not wait for time synchronisation.

The code follows AD-006, so this is a design question.

**Smallest fix:** let `InRunWindow` accept times up to 60 minutes ahead as well. The longest block then grows from one hour to less than two. Otherwise, name this limit in the ADD and the docs.

#### S1-04: The "did nothing" test trusts the first summary line

**Location:** `internal/maintenance/rotate.go:146` (`splitSections`) and `:167` (`summaryIsNothing`)
**Proved by running:** only with a made-up record. No way was found to produce one through apt

Sections with the same name are joined, and only the first summary line counts. If the refresh output contained the lines `[upgrade]` and `0 upgraded, 0 newly installed`, a later real upgrade of 9 packages would be class "quiet". The function returned exactly that for such a record.

A hostile repository does influence the refresh output. However, apt indents or prefixes the server texts that were considered, so none of them starts a line with `[`. The comment of the function promises "any doubt means ClassPatch", and this case breaks the promise.

**Smallest fix:** class "quiet" requires that **every** apt summary line in the whole output reads `0 upgraded, 0 newly installed`. Added text can then only move a record to class "patch".

#### S1-05: Two statements in the docs are wrong

**Location:** `docs/ops/os-maintenance.md:625` and `:636`
**Proved by running:** yes

- **Going back (625).** Three runs of the previous helper are promised. If one temp file is left over, the previous helper refuses the first run with `unrecognized root state entry requires operator review`. The new helper ignores the same file silently, so nobody is warned. **Fix:** tell the owner to look for `.record-*` files before going back.
- **Early refusal (636).** With a limit of 24, a run after 15 recent patch runs is **admitted**; it is refused after 16. The same holds for 12 and 13 quiet runs. **Fix:** use the numbers of AD-006, 16 and 13.

## Conditions of the design review

| Condition | State |
|---|---|
| C9 limit: run N+1 starts no package command | Met. The check also comes before the version checks |
| C9 one journal line per deletion, written first | Met |
| C9 quiet runs evict no patch record | Met as AD-006 words it: at most one. See S1-01 for runs made to look like patch runs |
| C10 | Not part of this slice |
| C14 / SEC-011 temp files | Met, except S1-02 |
| C25 working `repair` is class "patch" | Met |
| C25 / AC-071 previous helper completes three runs | Met with the real v2.90.0 helper: 4 runs from 28 records and 5.7 MB. Not run here at the full 10 MiB |
| C26 / SEC-024 holds before the limit | Met |
| SEC-023 trail stated in the docs | **Not met**, S1-01 |

## What was tested

Real binaries of both versions, built from copies of the source, in containers without network. `systemctl` was a stub that only prints a version; apt and dpkg were real.

| Test | Result |
|---|---|
| 12 real runs, then one more, also with a raised copy of the setting in `riot`'s directory | Refused |
| Setting file: 14 states | 6 for every fault, 12 if missing, 24 if valid |
| Same package version with other content, bookworm and trixie | Counted as an upgrade, class "patch" |
| Downgrade forced by a pin | apt refuses; nothing changed |
| State disk completely full | No package command, no temp file, no deletion; works again when space returns |
| Refused start on a history of about 5.6 MB | 0.12 s on this PC, one journal line from the helper |
| Two quiet runs with 1.5 MB records | Third run refused, admitted within the hour. Accepted in AD-006 |
| 3,000 limit checks beside a process that rewrites `update.json` | No false refusal |
| Unfinished run with released holds and 257 temp files | Record closed, holds marked as put back (the test record listed no package) |
| Installer: the 5 `PD_AC081` tests on bookworm | Pass |
| Installer: second link, foreign directory, directory as a link | Left unchanged (the helper then uses 6); stopped; stopped |
| The branch's tests for rotation, limit, hold time, golden and start order, as root | 25 pass, none fails, 1 is skipped because it needs a normal account |

## Not verified

- A real start by systemd, its start rate limit, and whether journald keeps every line. A successful write to the journal does not prove that the line was stored.
- A real clock change or reboot on a host without a hardware clock.
- The sudo rule itself. It was read in `install.sh`, not exercised as `riot`.
- `apt-mark` on the slowest host with the new 10 s grace. The split of the time was checked in code and by the branch's tests.
- `riot-agent doctor`: code read only.
- The developer's full test runs, the race detector, arm builds and the complete installer suite.

## Good decisions

- One strict reader for the setting. A fault lowers the limit and never raises it.
- Recovery of holds comes first and depends on neither the setting nor the history.
- The plan is complete before the first deletion, so a refusal deletes nothing.
- Every record is checked again through the open directory right before it is deleted.
- The installer never writes to, repairs or interprets an existing setting.

---

## Second round

**Date:** 2026-12-16
**Scope:** `bff2255..72070f0`, and `7da64b1` (rollback test and CI step). Compared with the eighth version of the ADD (`2b3f821`, AD-006). Later commits were not reviewed.
**Verdict:** APPROVED. The slice may merge.

S1-01 to S1-06 are closed. Four new findings are LOW or INFORMATIONAL, and none blocks the merge. S1-08 is a wrong statement in the docs and is best corrected before it.

**Correction to the first round.** The table "What was tested" says that 3,000 limit checks beside a process that rewrites `update.json` gave no false refusal. That test ran on a slow disk. On a memory-backed disk the false refusal does happen: S1-09.

### 1. Are the findings closed?

| Finding | State | Checked by |
|---|---|---|
| S1-01 | Closed | The docs now say that quiet runs remove at most one patch record, that `riot` can make any run count as "patch", and that it can remove the trace of its own runs where the journal is in memory |
| S1-02 | Closed | 5,000 old temp files no longer cause a refusal |
| S1-03 | Closed | The limit and the protection use the same function. The branch's tests cover both sides of the boundary |
| S1-04 | Closed | The forged header of round one is now class "patch". One small gap remains: S1-07 |
| S1-05 | Closed | Both statements corrected. The check for leftover temp files is in the docs |
| S1-06 | Closed, correct fix | See below |

**S1-06, run with the real binaries.** An unfinished run with released holds began 50 minutes, and in a second test 10 years, ahead of the clock. The v2.90.0 helper left it open. The new helper closed it as interrupted and admitted the next start. After that the v2.90.0 helper read the history and completed a run as well.

Nothing is forged that others misread. The result, the holds and the start time stay true. Only the end time is replaced by the start time. `Record.Validate` is unchanged, and neither the agent nor the updater helper uses the times of a record. The installer accepts equal times.

### 2. Can the wider window block patching for longer than the ADD states?

**No.** Each record is recent for less than two hours of running time, and a refused start adds none.

- A simulation with 28 records found a longest block of just under 8 hours at a limit of 6 and just under 4 hours at 12. The formula of the ADD gives 9.3 and 4.7 hours for 28 records.
- The refusal for lack of room needs the newest record of its class to be recent, so it ends within about two hours per class.
- The bound holds for running time **without another jump**. On a host that always starts at the same old time, `riot` can reboot again and again and prolong a block. It can do so only while it controls the account, and it can already block patching then with one burst of runs per hour.

### 3. Can the new listing hide a record or get past the 257 rule?

**No.** Only `.record-` followed by exactly 32 lowercase hex digits is skipped. A record is named after its UUID and cannot match. The loop always reads to the end of the directory, so skipped temp names do not shorten it.

Run: 12 recent records among 5,000 temp files were all counted. 257 other names among the same files were refused.

### 4. Does anything run outside a disposable container?

**Nothing that replaces system tools does.**

- The CI step runs `git fetch`, `git archive`, `go build` and `go test -c` on the runner. The tests themselves run in a container with `--rm`, without network and with a read-only mount.
- Both tests that replace tools require root, a variable of their own and the file `/.dockerenv`, and they check all three before the first change. With all variables set but without that file, or without root, they stopped and the tools were unchanged. A plain `go test` skips them.
- As in CI, both pass: SIGTERM came after 15.0 s, and the v2.90.0 helper completed three runs from 28 records and 10,455,978 bytes. This closes the gap of round one at the full size.
- The start-order tests now use `/dev/shm` when they run as root. They create only their own directories there and remove them.
- One other test has a weaker guard: S1-10.

### New findings

#### S1-07 (INFORMATIONAL): A package can still make its own run look quiet if apt prints no summary

**Location:** `internal/maintenance/rotate.go:146`
**Proved:** with a made-up record only

On a host with `quiet "2"`, or with apt's newer output, the real summary line is missing. If an upgraded package then prints `0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.`, the record becomes class "quiet". Without that line it is class "patch". So the statement that text can only move a record towards "patch" is not fully true.

An attacker gains nothing: a package script already runs as root. **Smallest fix:** a line that starts with `Unpacking ` or `Setting up ` makes the record class "patch". Or limit the statement.

#### S1-08 (LOW): The docs promise that a limit of 12 or less never refuses early

**Location:** `docs/ops/os-maintenance.md:640`, and "ends by itself within the hour" at `:625`
**Proved:** the early refusal, yes; the longer wait after a clock change, by reading

**Trigger:** limit 12 and two quiet runs within the hour whose records are 1.5 MB each, for example because a repository fills the output with `<`. The next run is refused with `maintenance history has no room`. After a clock that went back, the same can happen and last longer than an hour. The ADD names both cases; the docs do not.

**Smallest fix:** add "except with very large records or after the clock went back", and "or in less than a day if the clock went back".

#### S1-09 (LOW, older than this slice): A start can be refused because `update.json` is replaced at that moment

**Location:** `internal/maintenance/rotate_linux.go:86`, through `validateFile`
**Proved:** yes, with the real binaries

`riot-agent-apply` replaces `update.json` without the lock when it is deferred. If that happens between opening and checking the file, its link count is 0 and the start is refused with `unsafe regular file ownership, mode or links`.

**Trigger:** three loops of `riot-agent-apply` beside maintenance starts: 3 of 690 starts. In a tight loop on a memory-backed disk it was 557 of 2,000 checks. The refusal comes before any package command, deletes nothing, and the next start works. The previous helper makes the same check. `riot` gains nothing new, because the same loops also keep the lock busy.

**Smallest fix:** read `update.json` once more when its link count is 0.

#### S1-10 (LOW, test only): The full-disk test fills whatever directory it is given

**Location:** `internal/maintenance/history_edges_linux_test.go:141`
**Proved:** by reading

The test needs only root and `RIOT_SMALL_FS`. It does not check for a container or a small file system. With `RIOT_SMALL_FS` set to a directory on a real disk, it fills that disk. If the second case fails early, the filler file stays. CI does not set the variable, so it never runs there.

**Smallest fix:** require `/.dockerenv` and a small tmpfs, and remove the filler file with `t.Cleanup`.

### Tested and not verified

- **Tested as root in containers without network:** the whole suites of `internal/maintenance` (203 pass) and `cmd/riot-maintenance` (29 pass), none fails. Skipped: the two tool tests, which were run separately as above, and tests that need a normal account, a namespace fixture or a known defect.
- **Not verified:** the workflow on GitHub itself, a real clock change, a real start by systemd, the race detector, arm builds and the installer suite. The installer did not change in this round.
