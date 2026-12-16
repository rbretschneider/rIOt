# QA Report: PATCH-DASH-001, slice 4 (Server data)

**Story ID:** PATCH-DASH-001 (slice 4: ingest limits and `GET /api/v1/fleet/updates`)
**QA Engineer:** QA Agent
**Date:** 2026-12-15
**Branch / range:** `feat/patch-dash-s4-server-data`, commits after `83a29e8` (2f162ac to 3928ca3), plus the QA tests of this report
**Verdict:** PASS WITH NOTES

---

## Test Run Summary

Own throwaway PostgreSQL 16 (`postgres:16-alpine`, tmpfs, `fsync=off`, 127.0.0.1:55448, stopped afterwards). No live host or database was touched.

- `go vet ./...`: clean (run twice).
- First full run, before any QA test: every package `ok`, no failure.
- Second full run, with the 30 QA tests (`go test ./... -count=1 -json`): 7,070 pass events (tests and subtests), 0 failing, 19 skipped, no build failure. The 19 skips are Linux-only or disposable-PostgreSQL tests in other slices' packages (`extraupd`, `agent`, `collectors`, two `db` tests that need another environment variable); none belongs to this slice.
- Slice tests as delivered: 47 `updatesview`, 21 handlers, 17 PostgreSQL, 2 router. All pass.
- QA tests added: 30 (12 `updatesview`, 5 + 5 handlers, 8 PostgreSQL). All pass; the new `updatesview`, handlers and FleetUpdates/UpdatesIngest tests were run twice with the same result.
- Coverage figure: not produced (not requested by the repository CI for this slice).
- Flaky tests: none seen. The 50-host timing test (`PD_AC056_FiftyHostsOf200ItemsUnderOneSecond`) has a wall-clock limit of 1 s and a measured 0.2 to 0.3 s; it is the only candidate for a slow-CI flake.

## AC Coverage Audit

The ACs below are the ones the implementation report claims for slice 4 (FRD Section 9 numbering). "Mutation" means a named test failed when the rule was broken (see the mutation table).

| AC | Status | Tests | Gap description |
|----|--------|-------|-----------------|
| AC-003 failed check is Can't tell | COVERED | `state_test` AC003, `view_test` AC003 | killed by U5 mutation |
| AC-004 zero from old lists | COVERED | `state_test` AC004 x3, `view_test` AC004 | killed by U3 and U4 mutations |
| AC-005 age boundaries | COVERED | `state_test` AC005 ReportAge, ListAge | exact 24 h / 7 d inclusive, +1 min exclusive; `>` to `>=` killed |
| AC-006 future list time | COVERED | `state_test` AC006, pg AC006 (updates and, added by QA, Docker) | 5 min inclusive, 5 min 1 s Can't tell; Docker section guard was untested before QA |
| AC-007 no data | COVERED | `state_test`, `view_test`, pg AC007 (QA added non-object `updates`) | |
| AC-008/AC-072 not supported | COVERED | `state_test` AC008/AC072, `view_test` AC008, pg AC007 | QA added: a report on a Windows/macOS host lists no items (was a surviving mutant) |
| AC-009 up to date only when Known and nothing outdated | COVERED | `view_test` AC009, `handlers` AC015 | |
| AC-010 old agent totals, auto_patch | COVERED | `view_test` AC010 x3, handlers AC010 | QA added: unknown or empty stored automation mode reads as off |
| AC-011 limits at ingest and in SQL | COVERED | `updates_ingest_test` x8, pg AC011 | Before QA the SQL cuts were not distinguishable from the Go cuts (see Test Quality). QA added a raw-projection test and a realistic before/after test |
| AC-012/013/014 one answer, counting, kernel only | COVERED | `view_test`, `fleet_updates_test`, pg AC012 | QA added a 3,000-round property test of the sums |
| AC-015/016 containers, allowlist only | COVERED | `view_test`, pg AC015 | |
| AC-017/018/019 errors are 500, 404, no request text | COVERED | `fleet_updates_test` AC017, AC012 | QA added hostile and odd device IDs (HTTP and PostgreSQL) and the 5 s deadline |
| AC-026 session gate | COVERED | `router_fleet_updates_test` x2 | moving the route out of the admin group killed |
| AC-035/037/039 availability, order, Check now 10 min | COVERED | `availability_test`, handlers AC039, pg AC039 | QA added R3 before R1, unreported allow_patching, retry_after_s rounding, newest check wins |
| AC-054 reboot/release/extra/agent count 1 | COVERED | `view_test` AC018 | QA added: a release upgrade that is not `available` is no item |
| AC-056 size and speed | COVERED | handlers AC056, pg AC056 x3 | measured in this run (below) |
| AC-072/073 OS from device row, repair suggested | COVERED | `view_test`, handlers AC073, pg AC073 | QA added: a cancelled or expired newest run does not hide a failed one |

No AC of this slice is MISSING. Seven mutation survivors were found on the delivered tests and closed with the QA tests below.

## Mutation Results

One break at a time, the named test run, the file restored (`git status` showed only new test files at the end). "Killed" = at least one named test failed.

| Area | Mutants | First pass | Result |
|---|---|---|---|
| State rules (`state.go`): U1 no data to Known, U2 on/off and `>=`, U3 stale off, unknown off, all package managers, never, U4 old off and `>=`, future off and `>=`, unknown off, U5 off, Not supported Windows, macOS, dnf rule, package-manager rule | 19 | 18 killed | 1 survivor, an equivalent mutant (`IsZero` in the list-age check: a zero time is then "list age old", still Can't tell) |
| Refusals and order (`availability.go`): R5 last, R4 after R2, R2 after R3, R1 before R3, each of R1 to R5 off, R7 boundary and window and all-actions, interval 9 min, singular/plural, minutes rounding, retry rounding | 18 | 15 killed | 3 survivors (R1 before R3, `AllowPatching == nil` refuses, `retry_after_s` rounding): closed by QA tests, then all killed |
| Counting, items, budgets, selectability, repair (`view.go`): stale rule, `total < len`, `more` summary and count, security summary and stale count, per-row security count, UpToDate, items for Not supported, reboot, release status, extra pending, agent item, auto_patch, unchecked, container cap and summary, masking, package and container budgets and constants, name grammar, stale, held, class, apt only, held sets, ID suffix, repair statuses and modes, plumbing of package manager, allow_patching, patch_actions, array fields | about 60 | about 52 killed | 7 survivors: items for Not supported, `total < len`, release status, GPU class, allow_patching plumbing, patch_actions plumbing (only the handler test caught it), `reasons` null instead of array. All closed by QA tests. 1 equivalent (report without `updates_at`) |
| Ingest (`updates_ingest.go`, `handlers.go`): security first, flip, LimitReported, TotalInstalled, security and class clamps, negative and max clamp, class, package manager, kernel version, hold enforcement, reboot reasons and bound, text bound, zero list time, other holds, release upgrade, call removed, call moved after storage | 23 | 19 killed | survivors: max clamp (closed by QA), zero list time (equivalent), `OtherHolds.Status` and `ReleaseUpgrade.Status` cuts (still open, cosmetic) |
| SQL, fleet query: future guard on updates and on Docker, os_family filter, docker flag, lookback 200 to 2000 and to 1, container cap, order of both lookups, object check, 1,000 rows, 1,000 names, `left()` of name, version, source, security, image, package manager, container status, running, unchecked set, host order, device filter, unreadable report handling, Go-side re-cut | 25 | 15 killed | 10 survivors. Docker future guard, non-object `updates` (closed by QA tests); the six SQL `LIMIT` and `left()` cuts survived because Go cuts again after the read (closed by the raw-projection QA test); the Go re-cut is redundant by design (equivalent) |
| SQL, commands: refused-skip off, broken-state exception removed, skip for every mode, skip only `selected`, finished list, order of runs and checks, window, refused checks, cancelled checks, action name, row filter | 12 | 10 killed | 2 survivors (cancelled run counted as finished, newest check order): closed by QA tests. (Four more mutants were redone: three did not apply on the first try because of CRLF line ends, and one had changed the cooldown query instead; the redo is what is counted.) |
| Endpoint and router: 404 off and status, 5 s deadline off and 50 s, command error swallowed, input error as 200, window, auto-patch mode, route gate | 10 | 5 killed | survivors: both deadline mutants (closed by QA), `auto_patch` mode test (closed), log-only change (equivalent), `CheckInterval` window argument (equivalent: `ComputeActions` repeats the same test) |

After the QA tests every mutant that is not named as equivalent or cosmetic above is killed (re-run for each closed survivor).

## Test Quality Findings

1. The PostgreSQL tests of the SQL cuts (`RowsAndTextsAreCutInSQL`) cannot tell the SQL cut from the Go cut that runs after it, so six cuts in the statement (1,000 rows, 1,000 names, `left()` of name, version, source, package manager) could be removed unnoticed. These cuts are what bounds the bytes leaving PostgreSQL. Fixed by a QA test that reads the raw projection column.
2. The handler tests set `allow_patching: true` on every host, never `false`, so the R1 plumbing from the stored report was untested at the endpoint. Fixed.
3. The availability tests never covered an agent that does not report `allow_patching`, and never R3 together with R1. Fixed.
4. The test of the 404 body uses one unknown ID. QA added hostile IDs at both layers.
5. The 5 s timeout of the endpoint was not asserted. Fixed by a deadline spy.
6. `TestFleetUpdateInputs_...FiftyHostsOf200ItemsUnderOneSecond` and `PlanBounds...` assert wall-clock and plan shape; both are stable here, but a slow CI machine can fail the first. Not changed.
7. Mocks: `MockCommandRepo.RecentUpdateCommands` re-implements the SQL in Go. It drifts silently from the real statement; the PostgreSQL tests are what keep them honest. Acceptable, noted.
8. Comment typos and an unrelated whitespace-only gofmt finding: `gofmt -l` lists most files of the repository on this Windows checkout because of CRLF line ends. It is not a defect of this slice; the QA files are gofmt clean.

## Adversarial Findings

Each item says whether a test was written. None is a wrong "nothing to update" in the delivered code.

**Ways a host could read as Known with zero items (all tested or traced, none found):**
- Old agent without the new fields: no `last_check_time`, so `list_age_unknown`, Can't tell (test exists). Old agents never set the field (checked at the base commit).
- Failed check: `check_failed` is set by the collector for a failed `apt list`, `dnf check-update` and `dnf --security`. Can't tell. Tested.
- Stale, unknown or absent freshness; lists older than 7 days; list time 5 min 1 s ahead; report older than 24 h; no report; unreadable stored report (decoded per host, logged, reads as no data; the other hosts are unaffected): all Can't tell. Tested.
- Future-dated snapshot: excluded in SQL for both sections (the Docker guard test is QA's). A snapshot at 4 min 59 s ahead is accepted and reads as a fresh report; this is the same 5 min tolerance used elsewhere.
- Trimmed snapshot: falls back to the newest of the last 200 snapshots that carries an object `updates`; the report age is that snapshot's age. A snapshot with `"updates": null` or a non-object is skipped (QA test; before it, the guard mutant survived).
- Switched-off collector: no section in the last 200 snapshots reads "No update data"; with a section within the lookback the numbers are the last known ones with their true age (up to 24 h still reads Known). This is the rule of the FRD, but it means a host whose updates collector failed or was switched off a few hours ago can still read Known with its last report. Documentation-only finding.
- `os_family` empty: the report is still read (QA test) and the package manager decides. Windows or macOS with an empty `os_family` and no report reads Can't tell, not Not supported, until the device row is filled (as the ADD says).
- `os_family` changed: the query reads the current device row, so the answer follows it.
- dnf: no freshness rule; list age and check failure apply; rows are not selectable; a failed `--security` query makes the check failed. Tested.
- Linux host with a package manager other than apt or dnf (pacman, apk, none found): Not supported, by the FRD.

**Sums against reported totals (property test, 3,000 random reports, with and without row budget and stale lists; plus targeted cases):**
- Consistent reports: sum of `count` equals the reported pending total (or the security total on a stale host), sum of `security_count` equals the reported security total, for more than 1,000 packages, unnamed security updates, two architectures of one package, held packages, stale lists and any budget.
- Finding A (Low, not fixed, documented): if a report's `pending_security_count` is lower than the number of rows it flags as security, the security sum depends on the budget (all rows listed gives the flagged count; cut rows give the reported total). A report from a healthy agent never does this. At ingest the count is clamped only to the total, not raised to the flagged rows. The failure direction can understate security by the number of cut flagged rows. No test (would encode the defect).
- Finding B (Low, not fixed): reports stored before this slice are not clamped. A stored `pending_security_count` larger than `pending_updates` gives a security sum larger than the package sum. Only a hostile or damaged report does this.

**Budget (20,000 package rows, 5,000 containers over all hosts), one hostile or huge host:**
- Hosts are served in hostname order; each host adds at most 1,000 rows (ingest and SQL cut), so one hostile host cannot use more than 1,000 of the 20,000 and 20 such hosts are needed to exhaust it. With the real fleet of 11 hosts the budget cannot be reached.
- A host behind an exhausted budget keeps every total (test added, plus the existing budget tests): its packages appear as "N more packages", and unlisted security updates as "N security updates; this agent does not say which".
- Finding C (Low, not fixed): the answer has no flag that says "this list was cut by the response budget". The security summary text then names the wrong cause ("this agent does not say which"), and the dashboard cannot tell a budget cut from an old agent. The totals, which decide "nothing to update", are right. Recommendation for slice 5: show the summary text as given, and consider a `truncated` field in a later slice.

**Ingest, compared on realistic reports (QA test `RealisticReportsAreStoredUnchanged`):**
- Debian (31 rows, security, kernel and held packages, other holds, release upgrade, reboot reasons), Proxmox VE, Fedora (dnf), Windows and macOS (empty sections) and an old Debian agent: after the cleaning the section equals the section as sent, apart from the row order (security rows first, order kept inside both groups). Nothing the patch badge, scoring, holds, reboot-class gate, extra updaters or alerts read from the section changes.
- Finding D (Info): three cuts can change what an existing consumer sees, only on abnormal reports: more than 1,000 pending rows (the held-with-update warning of the patch badge reads rows, so a held package whose row is cut is not warned about; the total is intact), more than 8 reboot reasons (display text in the reboot event message only; the flag, the kernel flag and the class count are untouched; tested), and 64-character cut of status texts. Not blocking.

**Image masking (probed with 10 forms):** `https://user:pw@host/img` and `?token=...`, `password=...` are masked; the existing containers endpoint uses the same function. Not masked: `user:pw@host/img` without a scheme, `?password=` after a tag, `--password x` and bare provider tokens (`ghp_...`). None of these is a valid image reference, so a real Docker image name cannot carry them. The 128-character cut runs before masking, so a URL credential that straddles the cut leaks its first characters (also not reachable with a valid image reference). Finding E (Low, documentation only). A URL-form test was added.

**`repair_suggested` and last-run facts:** per command state: queued, dispatched, acknowledged, running, verifying, cancelled, expired never count as a finished run (cancelled and expired closed by QA test); succeeded, failed and timed_out do. A refused run of a new mode is skipped except `refused_package_state_broken`; a full run cannot claim a refusal by its step (existing test, mutation killed). `refused_` as a prefix is agent-reported, so a compromised agent can make its own refused Check now not count against the window shown in the answer (Finding F, Info, for slice 6: the server-side limit must not trust the agent-reported step, and the root side enforces its own).
- `repair_suggested` is false for a host with no stored report even when its newest run failed, because the package manager is unknown (Finding G, Info: offered again as soon as a report exists).

**Session, IDs, errors:** the route is in the admin-session group (router test, route-moved mutant killed). Unknown, odd and hostile IDs (SQL text, path, markup, bidi, 100 KB, `%`, `_`, trailing space, other case) give 404 with a fixed body; the NUL byte makes PostgreSQL refuse, which is a 500 with a fixed body that does not repeat the request text (the cause stays in the log). `?device=` empty means all hosts.

**Query on a large table (measured here, warm cache, tmpfs, 40-row sections, so a lower bound):**

| Case | Time of `GetFleetUpdateInputs` |
|---|---|
| 11 hosts, 5,000 snapshots each (55,000 rows) | 13 to 17 ms; plan: Seq Scan on `devices` only, no Seq Scan on snapshots, 9 ms execution |
| 500 hosts (11 deep, 489 with 60 snapshots; 84,340 rows) | 360 to 400 ms; 271 ms execution |
| 11 Linux hosts that never report updates, 250 snapshots of about 60 KB | 100 to 185 ms, about 10 to 17 ms per host (the lookback of 200 is detoasted) |
| 500 such hosts (extrapolated, not run) | about 5 to 8 s, past the 5 s deadline |

Finding H (Low, scale): a fleet with hundreds of Linux hosts that never carry an updates section in their last 200 snapshots (updates collector off) costs the whole lookback each, and could pass the 5 s deadline. The result is then a 500 "failed to get updates" (loud, never a wrong number). Not a risk for the 11-host fleet or for any host that reports. Behaviour at the deadline was tested with a real PostgreSQL context that is already expired: the call returns an error at once, the handler answers 500 with the fixed body, and the pool is usable afterwards.
- Worst-case answer size, measured by the delivered test: 9.8 MB for 11 hosts, 18.8 MB for 500 hosts at the limits (ADD estimated about 14 MB). The 20 MB test limit is above the ADD figure; the architect should accept or lower it (the implementation report already says so).

## Tests Added by QA

All tests carry the comment "Added by QA Engineer" and an AC reference, and follow the naming of the existing tests.

| File | Tests | Covers |
|------|-------|--------|
| `internal/server/updatesview/view_qa_test.go` | 12 | AC-026 (R3 before R1; unreported allow_patching; report flags reach the actions), AC-039 (retry rounding), AC-009 (arrays never null), AC-019 (GPU class), AC-018 (release not available), AC-008 (Not supported lists nothing), AC-011 (total below rows), AC-015 (URL image masked), AC-010 (property test of the sums, 3,000 seeded rounds), AC-056 (host behind an exhausted budget keeps totals) |
| `internal/server/handlers/fleet_updates_qa_test.go` | 5 | AC-026 R1 from the report, AC-010 unknown automation mode is off, AC-039 window of 10 minutes, AC-019 hostile device IDs, AC-056 5 s deadline |
| `internal/server/handlers/updates_ingest_qa_test.go` | 5 | AC-011/AC-004 realistic Debian, Proxmox, Fedora, Windows, macOS and old-agent reports stored unchanged; only the row order changes; reboot reason cut leaves decision fields alone; count boundaries; hostile counts stay consistent |
| `internal/server/db/telemetry_updates_qa_pg_test.go` | 8 | AC-006 future Docker section, AC-007 non-object `updates`, AC-073 cancelled and expired runs, AC-039 newest check, AC-019 hostile IDs as parameters, AC-056 expired deadline, AC-072 empty `os_family`, AC-011 raw projection cut in SQL |

Re-run of the closed survivors with the new tests: all killed (the only ones still alive are the equivalent and cosmetic ones named in the mutation table).

## Deviations from ADD

1. Response budget of 5,000 containers over all hosts is added (the ADD has only the per-host 200). Reported by the engineer. Benign and bounded.
2. Measured worst-case size 18.8 MB for 500 hosts against "about 14 MB" in the ADD. Reported by the engineer, not changed. Confirmed here.
3. Availability covers only the host-level refusals R5, R4, R2, R3, R1, R7. Request-level refusals belong to slices 6, 9 and 10. As stated in the ADD slice table.
4. A report without `updates_at` and a report that cannot be decoded both read as "No update data". The ADD says "any failure answers 500". The engineer changed it on review so that one unreadable report cannot hide the whole fleet. The direction is safe (Can't tell, never zero) and is better than the ADD text; the ADD should be amended.
5. Server-side security-first reorder and extra count clamps beyond `LimitReported`. Reported, tested.
6. Container `update_reason` is not projected (the contract has no field). Matches Section 6.1.
7. Nothing else differs. The refusal order, the codes, the HTTP shapes, the state rules, the age limits, the counting table and the SQL shape of the ADD are implemented as written.

## Deviations from FRD

None found. Section 4 states, the counting rules (AD-009 table), FR-004, FR-005, FR-019, FR-020 and the Section 7 bounds hold in the code and are pinned by tests that fail when broken. The FRD rules about the dashboard (FR-006 wording, FR-023 messages, FR-011 notes) are for slice 5 and were not tested here.

## Verdict Rationale

PASS WITH NOTES. Every claimed AC is covered by tests that fail when the rule is broken (mutation checked); the full suite and `go vet` are green; no implementation deviates from the FRD; no path was found in which an old agent, a failed check, stale or missing lists, a trimmed or future-dated snapshot, a skewed clock, an unreadable report, an empty or changed `os_family`, a switched-off collector or a dnf host reads as "known, nothing to update". The seven weak spots found in the delivered tests were closed with QA tests rather than left open. The notes below are not blocking.

## Notes for follow-up (none blocks the slice)

1. Finding C: no field or accurate text says that a host's list was cut by the response budget; the security summary then says "this agent does not say which". Totals are right. Slice 5 should render the summary text as given; a `truncated` flag could follow.
2. Finding A and B: the security sum can be lower than the flagged rows when a report is inconsistent (budget cut), and higher than the package sum for an unclamped old stored report. Hostile or damaged data only. Consider raising `pending_security_count` to the flagged rows at ingest and clamping at read.
3. Finding H: the lookback of 200 snapshots per host and section is costly for hosts that never report `updates`; fine for this fleet, revisit before the fleet has hundreds of hosts.
4. Finding D: document that more than 1,000 pending rows narrow the held-with-update warning of the patch badge.
5. Finding E: masking runs after the 128-character cut and handles URL forms only; image references cannot carry credentials, so this is theoretical.
6. Finding F: slice 6 must enforce the Check now limit without trusting the agent-reported `step`.
7. Finding G: `repair_suggested` is false for a host with no stored report.
8. The 20 MB test limit for the worst-case answer is above the ADD estimate of 14 MB; the architect should accept or lower it. The answer is not compressed.
9. The ADD text for AD-009 ("any failure answers 500") should be amended for the unreadable stored report.
10. A report that is up to 24 hours old still reads Known when the updates collector fails or is switched off after that report; it is shown with its true age.

## What could not be tested

- Any live host, live database or real fleet data (not allowed). The 500-host and non-reporting-host timings are synthetic, on a warm-cache tmpfs database; cold-disk and real TOAST behaviour is extrapolated.
- `-race` (Windows build without CGO) and the Linux-only skips of other slices.
- The dashboard (slice 5): wording of "0 known", status rows, tiles and the one `itemTotal` function.
- That `SendCommand` (slice 6) uses the same `ComputeActions`: the function exists and is tested, the shared use is not yet there.
- Real apt and dnf output (slice 3 and the apt fixture), the helper and the agent: only their reports were used.
- Behaviour behind the production reverse proxy (compression, timeouts) and with a real OIDC or API-key session beyond the router gate test.
