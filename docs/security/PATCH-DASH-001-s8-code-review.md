# Security Code Review: PATCH-DASH-001 slice 8, plan library

- **Story:** PATCH-DASH-001, slice 8 (AD-002 to AD-005, AD-013)
- **Reviewer:** Security Researcher Agent
- **Date:** 2026-12-15
- **Reviewed:** `957f364..27da48f`
- **Verdict:** **APPROVED WITH CONDITIONS** (first round; the second round, on `c3d185d`, is section 9)

No finding is CRITICAL or HIGH, because nothing in the helper calls this code yet. The slice may be merged.
**No part of it may be wired in before S8-01 to S8-05 are closed.** Slice 9 keeps its own security review of the code.

No path was found by which a request, or the agent account, gets a name, version, option or path into an apt command
when the steps are called in the designed order. The open points are of two kinds: apt text that contradicts itself is
accepted in places, and the interface lets a caller leave out a check without noticing.

## 1. How this was checked

**Run by the reviewer**, in a temporary copy and in `--network none` containers:

| Check | Result |
|---|---|
| `go test -race`, root, amd64, packages `maintenance` and `riot-maintenance` | Pass. This includes the tests that prove nothing is wired in |
| Lock, journal and reader tests on emulated 32-bit ARM | Pass, including the struct layout and the killed-parent test |
| `go vet` for amd64, arm64, arm and 386, package `maintenance` | Clean |
| Version comparison against `dpkg --compare-versions` | 4,000 random pairs, 0 differences |
| `apt-mark hold` and `dpkg --set-selections` while the three locks are held | Both refused, on both releases. The agent account cannot change holds during a run |
| Whole pipeline with a pinned family member, real install, apt 3.0.4 | Approved and installed: S8-03 |
| Embedded key, two-line label, moved list directory, failing list read | S8-05, S8-08, S8-11, S8-04 |
| Contradictory or incomplete inputs to the pure functions | S8-02, S8-04, S8-07, S8-09, S8-10, S8-12 |

**Read only:** everything else cited below.

## 2. Findings

| ID | Severity | Title | Close before |
|---|---|---|---|
| S8-01 | MEDIUM | A caller can skip checks without noticing | Slice 9 calls the library |
| S8-02 | MEDIUM | apt text that contradicts itself counts as proof | same |
| S8-03 | MEDIUM | A pinned family member counts as current | same; the architect decides |
| S8-04 | MEDIUM | A package list that was read only in part looks complete | same |
| S8-05 | MEDIUM | One third-party source can switch off Security only | same |
| S8-06 | LOW | Real list file names are refused | Slice 9 is done |
| S8-07 | LOW | The empty archive row matches unlabelled repositories | same |
| S8-08 | LOW | A repository label can break a plan line and forge the architecture | same |
| S8-09 | LOW | The 256 MiB limit is per list, and 0 means "all of it" | same |
| S8-10 | LOW | Security only compares families and left-out names by name, not by instance | same |
| S8-11 | LOW | The locks assume apt's default directories | same |
| S8-12 | LOW | Small robustness points | same |

### MEDIUM

#### S8-01: A caller can skip checks without noticing

- **Location:** `planargv.go:163-165`, `:198-235`; `aptplan.go:706`, `:753-761`, `:818`, `:892`, `:977`; `aptstate.go:200`, `:215`; `reader_linux.go:90`

**Description.** Every check is a separate function. No later step needs the result of an earlier one.

| Left out by the caller | What the library does |
|---|---|
| `CheckFullPlan` (R12) | `SelectedTarget` approves. With `Remv shim-signed` in F, `grub-common` was approved alone, because `EvaluateFamily` ignores removals (`families.go:260`, `:279`) and then finds the removed member "current" |
| `StateRefusal` (R14) | `SelectedTarget` approves `grub-common` while `shim-signed` is half-configured. Unfinished packages are not in `Installed()`, so the family rule does not see them |
| `JournalRefusal` | Nothing notices |
| The second simulation, or `CompareProof` | `InstallCommand` builds a command from any list of strings. `PlanCommandAllowed` then accepts it, because it compares with the same list |
| The locks | `RunPlanCommand` runs the install with `Files` empty |

A request name passes `ValidToken`. `InstallCommand(request.Packages)` therefore compiles, passes `PlanCommandAllowed`
and runs.

**Scenario.** Slice 9 or 10 forgets one call, or returns early on one path. All tests with a healthy plan stay green.
This is not far-fetched: the slice's own fixture pipeline (`full()` and `target()` in `aptplan_fixture_linux_test.go`)
never calls `CheckFullPlan`. Only the test for that rule does.

**Smallest fix.** These properties must hold by construction:
1. A target can only come from a state that passed all three state tests and from a full plan without a removal or downgrade.
2. The download and install commands can only be built from a target that the second simulation has confirmed. Plain strings must not be accepted.
3. `PlanCommandAllowed` refuses download and install without that confirmation.
4. The commands of the locked section cannot run without the held locks.

The cheapest part is worth doing in any case: both target builders run the R12 test and refuse unfinished packages themselves.

#### S8-02: apt text that contradicts itself counts as proof

- **Location:** `aptplan.go:361-365`, `:606-627`

**Description.** `Proof` turns apt's summary into "this member is current". It is the only place where apt's text helps
an approval (ADD 12.4 rule 22), so it must be strict. Three contradictions pass:

| Input | Result |
|---|---|
| The summary says `2 upgraded`, but only one `Inst` line was read | `systemd` approved without `libsystemd0` |
| The summary says `3 to remove`, but there is no `Remv` line | `CheckFullPlan` finds nothing |
| A kept-back block with an unreadable name, and `0 not upgraded` | "Current", because the unreadable name is not stored and the map is empty (`:611`) |
| A kept-back name that matches no installed instance, for example `libsystemd0:amd64` on amd64 | "Current", because the lookup finds no match |

**Scenario.** Any fault that loses or damages one line of F makes an incomplete family look complete. No way for a
repository to cause this was found. The damage would come from an apt change, a host setting or bad luck.

**Smallest fix.**
1. If a summary was read, its upgraded, new and removed counts must equal the parsed lines, in F and in P. Otherwise R16.
2. Any kept-back block together with `0 not upgraded` proves nothing.
3. Every kept-back token must resolve to an installed instance, else the block proves nothing.

#### S8-03: A pinned family member counts as current

- **Location:** `aptplan.go:610-614`, `families.go:290-300`, `aptplan.go:925`; ADD AD-013 "Proof that a package is current"

**Description.** If the admin pins a member to its old version, apt's candidate is the installed version. apt then
does not count it as "not upgraded" and prints no kept-back block. The library reads `0 not upgraded` as "nothing
newer exists". The code follows the ADD here. The gap is in the design, and it is the same case as SEC-015 with a pin
instead of a hold: "If root cannot tell whether a newer version is available, the family is incomplete."

**Evidence.** `shim-fix` pinned to version 1, version 2 of both packages available:

```text
1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.
Inst grub-fix [1] (2 ... [all])
APPROVED [grub-fix], install rc=0, grub-fix=2 shim-fix=1
```

apt 2.6.2 prints the same simulation. In Security only, root even holds the contradiction in its hands: the index
offers the newer `shim`, the result lists it as left out, and the family is still approved.

It is MEDIUM for the same reasons as SEC-015: Patch everything leaves the same state on such a host, and it needs a pin.

**Smallest fix.**
1. Security only: a family is incomplete when a counted or dropped index offers a higher version of a member that F does not move. This costs no command.
2. Patch selected: the architect decides. Either the result and the docs state that pins are not seen, or the family is incomplete when a pin applies to a member.

#### S8-04: A package list that was read only in part looks complete

- **Location:** `reader_linux.go:86-89`, `:126-138`; `aptindex.go:593-612`, `:644-646`

**Description.** `RunPlanCommand` reports a failed or timed-out command in `PlanOutput`, "the parsers refuse them".
With a `Sink` there is no parser that gets the `PlanOutput`. `IndexReader.Finish` cannot know how the command ended.

**Evidence.**

```text
command exits 100 after one stanza : err=<nil> Finish=<nil> exit=100
command times out after one stanza : err=<nil> Finish=<nil> timedOut=true
```

With such a list, `SecurityTarget` returned an empty target and `NoneAvailableProven()` was **true**. A cut `.lz4` list
makes `apt-helper` exit 100, so the exit code matters. A cut `.gz` list makes it exit **0** with half the text
(both releases), so the exit code alone is not enough either.

**Scenario.** A worn SD card or a time limit cuts the list. The result reads "No security updates are available".

**Smallest fix.**
1. Finishing a list needs the command's `PlanOutput` and fails unless it succeeded.
2. A list whose last line has no line end, or whose last stanza has no closing blank line, is refused. Check first that genuine lists always end that way.
3. `SecurityTarget` accepts only offers that were finished without a fault.

#### S8-05: One third-party source can switch off Security only

- **Location:** `aptindex.go:213-216`

**Description.** A line without a field name refuses the whole output of `apt-get indextargets`. apt prints such lines
in two ordinary cases, and neither needs to touch the Debian archive:

- **An embedded key** (apt 3). A `.sources` file may hold the key itself in `Signed-By:`. apt prints it over several lines, starting with ` .` and ` mDMEY...`.
- **A label of two lines** (both releases). The repository writes `Label: Evil` and ` Foo: bar` in its `Release` file, and apt prints both lines.

**Evidence.** Real apt 3.0.4, both cases: `refused_security_set_unknown: an index target line is unreadable`.

**Scenario.** The operator of one third-party repository adds a second label line. From then on Security only ends with
R13 on every host that uses it, and the message does not name the cause. The embedded key needs no attacker at all.

It fails closed, so nothing wrong is installed. It is MEDIUM because it keeps security fixes away.

**Smallest fix.** A line that starts with a space continues the field before it. That field then has a value that
matches no archive row and no keyring. Such a line can never start a new field, so this adds no way to forge one.

### LOW

#### S8-06: Real list file names are refused

`aptindex.go:165-171`. The grammar has no `:` and no `%`. apt uses both: a source behind a proxy in the address gives
`proxy.example:3142_security.debian.org_dists_..._Packages`, and an underscore in a path becomes `%5f`. AD-003 supports
hosts with a port, so such a host must not get R13 with the wrong text "lies outside /var/lib/apt/lists".
**Fix:** allow both characters. They carry no path meaning, and the `/` stays forbidden.

#### S8-07: The empty archive row matches unlabelled repositories

`aptindex.go:112-123`, `:250-253`. For an unknown system `ArchiveRowFor` returns an empty row and `false`. If the caller
ignores the `false`, `matches` compares nothing but two empty strings, and every repository without `Origin` and `Label`
counts as security. Shown with `ID=raspbian`: one such list was counted, with no error.
**Fix:** a row without a name, or without both codename and suite, matches nothing and gives R13.

#### S8-08: A repository label can break a plan line and forge the architecture

`aptplan.go:291-348`. With a two-line label, real apt prints:

```text
Inst plain [1] (2 Evil 1/x [amd64])
 Foo: bar:stable [all])
```

The package is `all`, but the parser reads `amd64` and ignores the second line. F and P agree, so the install starts and
the comparison afterwards reports a failure that the repository chose. It can also make its package match an entry of the
security list, which is only the known wrong label. A forged `Inst`, `Remv` or summary line is not possible, because a
continued line starts with a space.
**Fix:** after the first plan line, any other line that is not empty refuses with R16. All recorded outputs meet this.

#### S8-09: The 256 MiB limit is per list, and 0 means "all of it"

`aptindex.go:478-483`. AD-003 limits the lists of one run together. Each reader has its own count, the count cannot be
read from outside, and a caller who passes the rest of the budget gets the **full** limit again when the rest is 0.
**Fix:** one budget shared by all readers of a run; 0 left means refuse.

#### S8-10: Security only compares families and left-out names by name, not by instance

`aptplan.go:911-917`, `:937-944`; `aptindex.go:657`. With `libudev1:amd64` in the security list and `libudev1:i386` not,
the family counted as complete and the target was `libudev1` alone. The second instance is not reported as left out.
Two installed instances of one name must have the same version, so the second simulation adds the other one and the
**whole run** ends with R11. That is safe, but one such package blocks all other security updates, where AD-013 wants
the family left out.
**Fix:** both tests use name and architecture.

#### S8-11: The locks assume apt's default directories

`aptlock_linux.go:39-43`. If the host's configuration sets `Dir::State::Lists`, the helper locks a file that apt does not
use. Shown on apt 3.0.4: an outside `apt-get update` then succeeds while all three locks are held. The lists can change
between the second simulation and the install, which is what SEC-002 closed. The frontend lock still keeps other
installs out, and the comparison afterwards still runs. The same question applies to `Dir::Cache::Archives` and `Dir::State::status`.
**Fix:** slice 9 refuses with R16 when apt's directories are not the ones that are locked and read.

#### S8-12: Small robustness points

| Location | Point | Fix |
|---|---|---|
| `aptstate.go:200`, `:215` | Both functions return `*Refusal`. Stored in an `error`, "no refusal" is not `nil`, and `RefusalCode` then panics. It fails closed, but as a crash | Return `error` |
| `aptplan.go:349-360` | Each `Conf` line searches all plan lines. At the limit of 20,000 lines this took 5.5 s on emulated 32-bit ARM | Use a lookup table |
| `aptplan.go:325` | A repeated `Conf` line is accepted; AD-002 refuses duplicates | Refuse it |
| `aptlock_linux.go:196-200` | If another program creates the lock file in the same moment, the answer is R16 and not "busy" | Try again |
| `aptlock_linux.go:244-258` | A crash between creating the cache directory and setting its mode leaves 0750 for good, because existing directories keep their mode. This is SEC-020 in a very small window | Note it, or accept 0755 only for a directory that root created |
| `reader_linux.go:172-181` | Any fault in `/etc/os-release` leads to the other file. A derivative whose link points elsewhere is then read as plain Debian | Fall back only when the file is a link or is missing |

## 3. Answers to the questions

| Question | Answer |
|---|---|
| Can an input get something forbidden approved? | Not a removal, downgrade, new package or foreign repository, **if all steps are called**. Request names are only compared; tokens come from apt. An incomplete family can be approved: S8-02 and S8-03 |
| Does missing or contradictory information approve? | Cut, late and interrupted output of a parsed command is refused everywhere. Contradictory summaries are not: S8-02. A failed list read is not: S8-04 |
| Is the archive rule sound? | Yes, within the limit that the design states: without a named key a copy can still get a wrong label. It cannot add a package |
| Are locks, descriptors, directories, modes, links and child processes safe? | Yes. Parents are walked without links, files are checked on the descriptor, duplicates are closed on every path, locks are never released early, and the layout is right on 32-bit ARM. Rest: S8-11 and S8-12 |
| Is everything bounded? | Yes for waits, buffers, loops and files. Exceptions: S8-09, and the slow loop in S8-12. The number of left-out names is bounded only by the installed packages, so slice 9 must limit it in the record |

**The deviations**

| # | Judgement |
|---|---|
| 2, a held member always blocks | **Accepted.** It is stricter than the ADD and can only refuse. The cost: a held package that is already current blocks its family until it is released. The docs must say so. The reason given, that held packages are not counted reliably, is not needed and the recordings do not show it |
| 3, key rule among matching stanzas only | **Accepted.** It does not widen what counts as the archive: origin, label and codename must match first. Read literally, the ADD would refuse a genuine host whose main archive names its key (M8). The price is known: there, a copy without a key counts too, and the result says that the key is not named |
| 4, empty row fields are ignored | **Accepted for the two real rows.** Each still names one exact field, codename or suite. Only the empty row is a hole: S8-07 |
| 5, apt 3's other summary is not read | **Accepted.** It only refuses |
| 6, unfinished packages named before the audit | **Accepted.** Same code |
| 7, extra readers | **Accepted**, with the os-release point of S8-12 |
| 1, 8, 9, 10 | **Accepted.** No security effect |
| Finding 3 of the report: the state query can fail before the journal is read | **Safe.** Both answers refuse. Only R14 offers the repair, so slice 9 must read the journal first |

## 4. Duties of slice 9

The library cannot enforce these today. Those marked * should be made impossible to skip (S8-01).

1. * Take the three locks after the refresh and hold them until the marks are restored. Pass duplicates to **every** command of the section.
2. * Under the locks, in this order: journal, native architecture, state query, unfinished packages and audit. Do not reuse anything read before the locks.
3. * Run `CheckFullPlan` on F for both actions.
4. * Always run the second simulation under the locks, resolve it against the same state, and run `CompareProof`. Only then download and install, with exactly the tokens of the target.
5. * Test `Succeeded()` for every command without a parser: refresh, list reads, download, install, check and marks. `RunPlanCommand` returns no error for a failed command.
6. * Finish every list reader, and treat any fault in a counted or dropped list as R13.
7. Refuse when the system has no archive row.
8. Refuse when apt's directories are not the default ones (S8-11).
9. Take the fingerprint of the apt configuration, including `/etc/apt/preferences`, before F, and compare it before the download and before the install.
10. After the install, under the same locks: `VerifyInstalled`, audit, journal and `check`. Only all four together give `installed`.
11. Set a timeout for every command, test that 15 minutes remain before the install, and set the package limit from M16.
12. Inject the real `ClassifyPackage` and `CompareDebVersion`. A missing one is a crash, not a refusal.
13. Use `NoneAvailableProven` only when the target is empty and every list was read completely.
14. Limit the number and length of left-out names in the record.
15. State in the result that rebuilt Raspberry Pi packages can sort above the Debian security version and are then not seen (measurements file).
16. Say in the docs that a held member blocks its family, and what pins do (S8-03).

## 5. Conditions

**G** is a plain Go test, **L** is Linux as root, **A** is the real apt fixture.

| # | Finding | Passing test |
|---|---|---|
| C28 | S8-01 | G: no exported way leads to an install command without a confirmed target. F with a removal, and an unfinished package, are refused by both target builders. L: a command of the locked section without locks is refused |
| C29 | S8-02 | G: the four rows of the table refuse, or make the family incomplete |
| C30 | S8-03 | A: a pinned `shim` with a newer version in the security list → Security only leaves the family out and names it. Patch selected behaves as the architect decides |
| C31 | S8-04 | L: list command with exit 100, with a timeout, and with text cut at a stanza end → R13, never "no security updates" |
| C32 | S8-05 | A (trixie): a source with an embedded key. A (both): a two-line label → the Debian security list is still counted, the other one is not |
| C33 | S8-06 to S8-10 | G: one test for each |
| C34 | S8-11 | A: `Dir::State::Lists` moved → refused, nothing installed |

C17 and C18 are **met for holds and for the journal**. The pin case is new and belongs to C30.

## 6. Done well

- Names, never versions, reach apt, and they come after `--`. Every list is rebuilt and compared, not inspected.
- Names, versions, architectures and rows have strict grammars, and one bad row refuses the whole read. The slice's tests for this pass.
- The locks belong to the open file, so a killed helper leaves them with apt.
- Streams are read apart, and cut output is refused and never parsed in part.
- The recorded outputs come from real apt, and they caught an error in the archive rule before this review.

## 7. Not checked

- The implementer's 22 new fixture tests and the fuzz runs were not repeated. Five separate fixture tests were run on apt 3.0.4 instead. The two-line label, the pin and the hold probes ran on both releases.
- Ubuntu: no real archive, no phased updates. Real Proxmox, ZFS, GPU and Raspberry Pi hosts: none.
- 32-bit ARM only under emulation. 386 was only compiled.
- A cut `.xz` list, as one host uses. Whether genuine lists always end with a blank line.
- Moved `Dir::Cache::Archives` and `Dir::State::status`. Only the lists were tested.
- The local tag `debian:bookworm-slim` now points to the 32-bit ARM image. Runs on it are emulated, and an amd64 result for apt 2.6.2 needs a new pull.

## 8. Verdict rationale

**APPROVED WITH CONDITIONS.** The library has no effect at run time, and its core holds: request data selects, and apt
and root decide. S8-02, S8-04 and S8-05 are a few lines each and are best fixed in this slice. S8-01 changes the
interface, which is cheapest now, before slice 9 depends on it. S8-03 needs a decision by the architect.

## 9. Second round

- **Date:** 2026-12-16
- **Reviewed:** commit `c3d185d`, folder `internal/maintenance` against `27da48f`, and the new step in `ci.yml`
- **Verdict:** **APPROVED WITH CONDITIONS**

All twelve findings are closed or superseded by a smaller one, and so are QA8-D1 and QA8-D2. No way to a download or
install without the second simulation was found. There are ten new findings, all LOW.

- **Merge:** only when the fixture step is green on both releases. At `c3d185d` it is red, because of three faults in tests, not in the library.
- **Slice 9:** may start after the merge. S8-13 to S8-17 must be closed before its worker calls the library.

### 9.1 What was run

| Check | Result |
|---|---|
| `go test ./...` on Windows; `go vet` for amd64, arm64, arm and 386, with and without `aptfixture` | Pass, clean |
| CI at `c3d185d`: race run as root on Linux | Pass |
| CI at `c3d185d`: plan library fixtures | **Fail** on bookworm: `CacheDirModeAndSandbox`, `PinnedMemberSelected`, `MovedAptDirectoriesRefuse`. The loop then stopped, so trixie never ran |
| The same fixtures in local containers, with those three tests corrected in a temporary copy | Bookworm (apt 2.6.2): 30 pass, 2 skip. Trixie (apt 3.0.4): 32 pass |
| Attempts to get round the section, from another package | See 9.4 |
| Own real-apt tests: embedded key, phased updates, journal, changed configuration, faulty look-alike list | See the findings |
| Security only against the real Debian archives, with the DietPi setting and a hostile `/tmp/apt`, up to the installed and verified result | Pass on both releases. No event below `/tmp/apt`, content unchanged |

The three test faults: one test downloads without setting `Confirmed`, one leaves a section open and so keeps the locks,
and one expects output from `apt-config` with `RootDir=/chroot`, which ends with 100. The worktree already held
uncommitted corrections for them during this review. Those are not part of the reviewed commit.

### 9.2 Findings of the first round

| ID | State | Evidence or remainder |
|---|---|---|
| S8-01 | Closed | Closed step types; both target builders test removals and unfinished packages. Small remainders: S8-13, S8-14, S8-17 |
| S8-02 | Closed | The counts must equal the lines; contradictions refuse |
| S8-03 | Closed | Pinned members are refused or left out in all three scenarios, on both releases |
| S8-04 | Closed | A failed or cut list read is R13 |
| S8-05 | Closed | Real embedded key on apt 3: the Debian list still counts and the other does not |
| S8-06, S8-07, S8-08, S8-09, S8-10 | Closed | Go tests |
| S8-11 | Closed | Moved directories refuse. Remainder: S8-16, a change *during* the run |
| S8-12 | Closed | Go tests |
| QA8-D1 | Closed | Any carriage return refuses |
| QA8-D2 | Closed | Kernel families are removed first |

### 9.3 Conditions

"Met" for an A condition means it passed in this review's containers. CI must still show it.

| # | State | Note |
|---|---|---|
| C28 | Met | Repeat for the slice 9 worker |
| C29 | Met | |
| C30 | Met, CI open | Passes on both releases after the correction of the test |
| C31 | Met | |
| C32 | Met by the reviewer's own test, CI open | The committed code has no embedded-key fixture. One was being written |
| C33 | Met | |
| C34 | Met, CI open | Hostile `/tmp/apt` and counter-test pass on both releases |

### 9.4 Answers

**Can a caller reach a download or install without the checks?** Not by accident. Run from a separate package and refused:

- nil and empty values, an empty `Section`, and values of another section
- a second `Prove`, a second `Install`, and a download after `Close` (all steps share that test)
- installing through a copied or overwritten `Section`
- tokens changed inside the `SavePlan` callback

Two targets in one section are possible, but only one can be confirmed. On purpose it is possible: a caller with a `Host`
of its own gets an install without locks (S8-14). Such a caller is code in the root helper and could start apt directly,
so this is a guard against mistakes, not a boundary.

**Is the pin rule sound?** Yes, for apt 2.6.2 and 3.0.4.

- The three options switch off every tested pin. An empty `APT::Default-Release=` does not swallow the next argument.
- Evidence 2 ("no pins") also holds for phased updates: apt names the deferred package, and the family is refused.
- One assumption remains. If an apt version ignored the options, the plan without pins would equal F, and a pinned member would be "current". This was confirmed by feeding F to the rule. The implementer's statement that the rule does not depend on this is wrong. The fixture is therefore the proof, and must run for every release that the archive table accepts.
- Ubuntu and Raspberry Pi OS are unproven.

**Is the directory rule sound for the DietPi setting?** Yes. apt does not open, read or create anything below `/tmp/apt`
during the refresh, list reads, both simulations, download, install, check and marks. The option
`-o Dir::Cache=/var/cache/apt` is not needed. The committed fixture skips the list reads and uses `file:` sources only.
This review covered both gaps once.

**Does the eighth host block slice 9?** No, agreed. The C34 result matters here, because a host with the DietPi setting is
*accepted* by the rule, not refused. Speed is the remaining unknown: a planning command that is too slow refuses, and the
install keeps its reserve.

**The CI step:** it is confined well (no network, read-only mount, disposable container) and fits the 15 minutes of the
job. See S8-22.

### 9.5 New findings

All are **LOW**.

#### S8-13: Empty values say "no security updates"

- **Where:** `aptindex.go:750`, `section.go:648`
- **Problem:** `NoneAvailableProven()` is true for an empty `LeftOutSummary`, a nil or empty `Target`, and a target of Patch selected. No list was read in any of these cases. Confirmed by test.
- **Scenario:** The worker mishandles an error of `TargetSecurity`, and the owner of an unpatched host reads that nothing is available.
- **Smallest fix:** Only a value made by `TargetSecurity` can answer true. `Target.security` exists and is unused.

#### S8-14: A locked command can run without lock descriptors

- **Where:** `section.go:302-313`, `section_linux.go:35-43`
- **Problem:** The number of descriptors is never tested. A section whose host returned none installed normally in a test. `LinuxHost.Run` accepts every sealed command. The test that allows only one `Host` (`section_test.go:322`) reads only this package, so it would not see one in `planrun`.
- **Scenario:** A wrapper host in slice 9, written for logging, loses the descriptors. If the helper is then killed, apt runs on without the locks, and a second run starts beside it.
- **Smallest fix:** The section and `LinuxHost.Run` refuse a locked command without three open descriptors. The test scans the whole module.

#### S8-15: The early check leaves out the journal

- **Where:** `section.go:366`
- **Problem:** AD-005 and section 5 of the ADD want the journal read first, and R14 left to the locked step while another program holds the package lock. `EarlyCheck` does neither. With a damaged journal it answered R16 instead of R14 in a test.
- **Scenario:** An unattended upgrade is running. The owner is told that the package state is broken, and repairs a healthy host.
- **Smallest fix:** Read the journal first, and skip R14 while the package lock is busy.

#### S8-16: A changed apt configuration is not noticed during a run

- **Where:** `section_linux.go:86`, `aptsources.go:60`, order in `section.go:398-428`
- **Problem:** The fingerprint covers sources and preferences, but not `/etc/apt/apt.conf` and `apt.conf.d`. It is also taken after the directory check. In a test, `Dir::Cache::archives` was moved after `ReadState`. Download and install both went on.
- **Scenario:** Configuration management writes an apt setting during the run. apt then works in a directory that the locks do not guard. Only root can do this.
- **Smallest fix:** Cover both places in the fingerprint, and take it before `apt-config dump`.

#### S8-17: A failed install can return a proof of success

- **Where:** `section.go:782`, `section.go:792-826`
- **Problem:** `Verify` ignores how the install command ended. After a command that never started, it returned a `VerifiedInstall` in a test, because the versions matched. `Started` is always true, against its comment.
- **Scenario:** The install is stopped at its time limit while a trigger runs, and the record says `installed`.
- **Smallest fix:** `Verify` gives no `VerifiedInstall` unless the command succeeded, and `Started` tells the truth.

#### S8-18: The limits after the install exceed their budget

- **Where:** `section.go:34`, `section.go:792`, `section.go:832`
- **Problem:** The 15 seconds apply to each command, not to each step. `Verify` can take 2:15 and `RestoreMarks` 2:00, together 4:15. The ADD allows 3:15. With an install stopped at 30:00, the worst case is about 36:00 against the unit's 35:00.
- **Scenario:** systemd kills the helper while it restores marks, and no result is written.
- **Smallest fix:** One deadline for each step. The budget test counts every command.

#### S8-19: A look-alike source can still switch off Security only

- **Where:** `section.go:544`, `aptindex.go:700`
- **Problem:** A fault in a *dropped* list ends the whole run. A third-party source with the names of the security archive, its own key, and no blank line at the end of its list gave R13 on apt 3.0.4.
- **Scenario:** The operator of a configured third-party repository blocks Security only on that host. Patch everything still works. The real Debian lists end correctly.
- **Smallest fix:** The architect accepts this in AD-003, or a fault in a dropped list only counts as "a list was dropped" and makes pins not known.

#### S8-20: The security archive is called "another source"

- **Where:** `aptindex.go:382`
- **Problem:** apt reports `Site: http://deb.debian.org/debian-security`. `sourceLabel` accepts only a host without a path, so both real archives gave "another source". The tests use sites without a path.
- **Scenario:** The owner cannot tell the Debian archive from a look-alike in the result. On apt 2.6 a look-alike counts as security, so the name is the only hint.
- **Smallest fix:** Cut the path after the host, and test with a recorded real site.

#### S8-21: Slice 9 cannot reach what it must show

- **Where:** `aptindex.go:370`, `planargv.go:127`
- **Problem:** `KeySentence` sits on a private type. `StrictRefreshCommand` is exported, but nothing exported can run it, so slice 9 would build a runner of its own.
- **Scenario:** The warning that apt 2.6 reports no keys is left out. A look-alike list without a reported key then counts as security with no notice; this was seen on bookworm.
- **Smallest fix:** `SecurityLists` gives the key sentence, and the library offers the refresh as a step.

#### S8-22: The CI step can hide a release

- **Where:** `ci.yml:150`
- **Problem:** The first failing image stops the loop. Skipped tests count as passed, and the binary skips itself when its guards fail.
- **Scenario:** The guard changes, all fixtures skip, and the proof for C30 and C34 is gone while CI stays green.
- **Smallest fix:** Run both images always, and fail on any skip that is not one of the two expected ones on bookworm.

### 9.6 Duties of slice 9

The section now takes over duties 1 to 6, 8 to 10 and 12 of section 4. These remain:

1. Close S8-13 to S8-17 first. Close S8-18, S8-20 and S8-21 within the slice.
2. Use `NewLinuxHost()` only, with no wrapper and no `Host` of its own. A test asserts it for the whole module.
3. Call `Close` on every path, and only after the marks are restored.
4. Stop at the first error of any step. Never read a value that came with an error.
5. Write `installed` only with a `VerifiedInstall` **and** a command that succeeded.
6. Say "No security updates are available" only for a target of `TargetSecurity` that is empty and proven.
7. Pass the package limit of 110 and the end time from `planbudget.go`. The budget test counts every command, including the steps after the install.
8. Inject the real `ClassifyPackage` and `CompareDebVersion`, and test that they are the ones used.
9. Run the strict refresh before the locks, and stop when it fails.
10. Report a missing archive row as R13.
11. Show the key sentence and the sources, above all on apt 2.6.
12. Limit left-out names in the record to 100, and their length.
13. Say in the result that rebuilt Raspberry Pi packages can hide a security update. Describe held and pinned members in the docs.
14. Run the C30 and C34 fixtures through the worker, including the list reads. Add a fixture for each release before the archive table accepts it.
15. Have the code of the slice reviewed for security.

### 9.7 Still not proven

- A green CI run. This review used its own corrected copy of three tests.
- The corrections that were uncommitted in the worktree. They were seen only in part.
- Ubuntu and Raspberry Pi OS with real apt. Real Proxmox, ZFS and GPU hosts. The eighth host.
- Pins other than the three scenarios, for example by origin or with a negative priority.
- Real apt on ARM. Only vet was run for ARM in this round.
