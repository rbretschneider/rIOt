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
