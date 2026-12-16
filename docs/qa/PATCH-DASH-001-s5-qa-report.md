# QA Report
**Story ID:** PATCH-DASH-001, slice 5 (Web, reading)
**QA Engineer:** QA Agent
**Date:** 2026-12-15
**Branch:** `feat/patch-dash-s5-web`, commits after 3928ca3, newest "calmer tile notes" (528ed6c), tree clean at start
**Verdict:** FAIL

The slice is well built and its tests are strong (47 of 53 mutations were caught first time; five of the six survivors are closed by QA tests now). The verdict is FAIL because the owner's stated worst case, a page that reads healthy when it is not, still exists in three places (Q-01, Q-02, Q-05), and the story's own rule FR-006 ("a success colour ... only for a host that is up to date") is broken by two of them. All three are small fixes.

---

## Test Run Summary
- `npx tsc --noEmit`: exit 0.
- Full frontend suite: 146 files, 2628 tests, all passing (the engineer's 145 files and 2601 tests, plus QA's 1 file and 27 tests, of which 6 are `it.fails` defect demonstrations). 0 failing, 0 skipped. Run three times (before, after mutations, final): same result, no flaky test seen.
- `npm run build`: exit 0 (existing chunk-size warning only). Demo build (`VITE_DEMO=true vite build`): exit 0.
- `go build ./...`: exit 0. Go tests not run: no Go file changed in this slice.
- Coverage figure: not produced (no coverage run requested).

## AC Coverage Audit

| AC | Status | Evidence | Gap |
|---|---|---|---|
| AC-004 | COVERED | HostState.test, DeviceDetail.updates.test; mutations M06, M12, M40, M44 caught | none |
| AC-005 | COVERED | fleetUpdates.test boundaries, HostState.test; M38, M39, M40 caught | none |
| AC-008 | COVERED | M35, M42 caught | Q-01 below is the same idea at fleet level |
| AC-009 | COVERED | M31 caught. M32 (pill trusting the server flag) survived, now caught by QA test | none after QA test |
| AC-010 | COVERED | M01, M02, M03 caught | none |
| AC-012 | COVERED | M36, M37, M41 caught. Original test used one simple fleet; QA added a mixed fleet (summary rows, stale list, count 0, two architectures, unchecked containers, Not supported, no report) for all five tiles | none |
| AC-013 | COVERED | M21 (stale chip) survived, now caught | none |
| AC-014, AC-015 | COVERED | M09, M37 caught | Q-02 (colour) |
| AC-016 | COVERED | M07, M08, M10, M11, M12 caught | Q-01, Q-02 |
| AC-017 | PARTIAL | M13, M14, M15, M33 caught. M34 (tiles' failed-refresh note) survived, now caught | device page has no failed-refresh note (Q-05) |
| AC-018 | COVERED | M41 caught | none |
| AC-019 | COVERED | M46 (navigation) caught | none |
| AC-020 | COVERED | M16 to M20, M23, M26, M27 caught. M24 (tie-break) and M25 (sort by Available) survived, now caught | repeated keys give no notice (Q-04) |
| AC-021 | COVERED | M13, M14, M27 caught | none |
| AC-022 | COVERED | container and agent links tested | none |
| AC-024 | COVERED | M44, M50, M51, M52 caught | none |
| AC-027, AC-035 | COVERED | M28, M29, M29b, M30, M49 caught. M48 (first sentence of the confirmation) survived: only "not security-only" is asserted | note N-03 |
| AC-054 | COVERED | M45 caught; markup, bidi and control characters inert | none |
| AC-056 | COVERED | QA test: 500 hosts and 11,000 items: the grid has at most 80 rows, first rows in about 0.1 s of jsdom time | none |
| AC-058 | COVERED | keyboard, names, `aria-live` tested by the engineer; read statically by QA | screen reader not run |

AC-006, 007 and the server ACs belong to other slices.

## Mutation Results

All mutations were made one at a time in production files and undone each time. Suite used: the 12 slice files, the existing DeviceDetail and FleetOverview suites, the API tests.

| ID | Rule broken | Result |
|---|---|---|
| M01 | security total uses `count` not `security_count` | caught (2) |
| M02, M03, M04 | summary rows count 1; count 0 counts 1; status rows always count | caught (5, 3, 4) |
| M05, M06 | unknown package state kept as is / read as Known | caught (1, 36) |
| M07, M08, M09, M10 | caveats: hosts with old data, oldest age, containers unchecked, no-report count | caught (3, 2, 1, 1) |
| M11 | success colour on any zero | caught (3) |
| M12 | "0 known" dropped | caught (3) |
| M13, M14 | the three empty messages: up-to-date always shown; "Nothing matches" replaced | caught (1, 3) |
| M15 | request failure turned into an empty answer | caught (6) |
| M16, M17, M43 | URL: unknown values silent; unknown host silent; unknown host empties table | caught (2, 1, 1) |
| M18, M19, M20 | URL: sort direction, group, length cap | caught (5, 4, 1) |
| M21 | "Lists out of date" chip removed | survived, QA test added, now caught |
| M22 | "Security not reported" chip removed | caught (1) |
| M23, M26, M27 | sort direction; group total; status rows last | caught (2, 1, 1) |
| M24, M25 | sort tie-break removed; Available sorts by Installed | survived, QA tests added, now caught |
| M28, M29, M29b, M30, M49 | renamed labels: button, dialog title, dialog button, old security mode label, stale hint | caught (28, 2, 11, 1, 1) |
| M31 | up to date ignores items | caught (2) |
| M32 | pill trusts server `up_to_date` flag | survived, QA test added, now caught |
| M33 | page failed-refresh note removed | caught (1) |
| M34 | tiles failed-refresh note removed | survived, QA test added, now caught |
| M35, M36, M37, M38, M39, M40, M41, M42 | Not supported text; Can't tell tile filter; Reboots tile; reason ages; future time; only first reason; all-items total; Not supported counted as Can't tell | caught |
| M44 | device page hides state block when empty | caught (4) |
| M45 | item name rendered as HTML | caught (1) |
| M46 | navigation entry removed | caught (3) |
| M47 | duplicate item key collapsed | caught (1) |
| M48 | confirmation sentence 1 of old security mode changed | survived (weak assertion, note N-03) |
| M50, M51, M52 | held list, hold warning, other updaters removed from the device page | caught |

## Test Quality Findings
- N-01: the engineer's tile-versus-page test (`Updates.test.tsx`, AC-012) uses one tidy fleet. QA's mixed-fleet test replaces the doubt; it passes, so the shared calculation holds for summary rows, stale lists, count 0 and two architectures.
- N-02: the sort test checked only the length for Installed, Type and Source. Fixed by QA tests.
- N-03: `SecurityScoreModal.label.test` and `patchFlow.test` assert the label and "not security-only" but not the rest of the confirmation sentence. Low.
- Tests that render the tiles without mocking `getFleetUpdates` show the error panel quietly (engineer noted this). Harmless.

## Adversarial Findings (defects)

Severity scale: High = a page reads healthy or complete when it is not; Medium = misleading but visible; Low = robustness or wording.

| ID | Sev | Defect | How to reproduce | Test |
|---|---|---|---|---|
| Q-01 | High | Landing tiles show every zero in the success colour when all hosts are Not supported (for example one Windows machine). Nothing was checked; the tile reads green "0". `valueClass` in `UpdateTiles.tsx` tests only `quality.cantTell === 0 && hostCount > 0`. FR-006 and AC-008 ("never reads as up to date"). | Answer with only `notSupportedHost` entries, render `UpdateTiles`, look for `.text-success-fg`. | `Updates.qa.test.tsx`, "shows no success colour when every host is Not supported" (it.fails) |
| Q-02 | High | The Containers tile shows a green "0" while the line under it says "N containers could not be checked". The zero is the case FR-011 and AC-015 warn about. `valueClass` ignores `quality.containersUnchecked`. | Known host with `containers_unchecked: 4` and no outdated container. | "shows no success colour on the Containers tile while containers could not be checked" (it.fails) |
| Q-05 | High | The device page has no failed-refresh note. After one good load and a failed refresh it keeps the badge "Up to date" and the table, with no hint. The state was computed by the server at load time, so it ages silently (after 24 h it should read Can't tell). The tiles and the `/updates` page both say so; `DeviceUpdates.tsx` does not pass `query.isError`. | Mock one good answer then a rejection, refetch, look for "refresh failed" on the device section. | "says so on the device page, not only on the tiles and the updates page" (it.fails) |
| Q-03 | Medium | `/updates` with only Not supported hosts shows the green line "Everything rIOt can check is up to date." (`updates-all-current`). Nothing can be checked, so the line is empty comfort. | Answer with one Not supported host, open `/updates`. | "does not say 'Everything rIOt can check is up to date' when nothing can be checked" (it.fails) |
| Q-04 | Low | Repeated URL keys (`?type=reboot&type=package`): only the first is read and no notice says the second was ignored. A link edited by hand or built by another tool shows a smaller view than it asks for. FR-017 asks for a notice on ignored values. The 200-character cap on `q` is also silent. | Open `/updates?type=reboot&type=package`. | "does not drop a repeated key silently" (it.fails) |
| Q-06 | Low | An item without `count` or `security_count` (a field missing from a different server) gives `Math.max(0, undefined)`, so the tiles print "NaN" (and the page total too). Visible, not deceptive, but the unknown-field requirement is only met for state, item type and reason. | Item with no `count` field, render tiles. | "never prints NaN when an item arrives without count fields" (it.fails) |
| Q-07 | Low | `hosts`, `items` or `reasons` as `null` (not `[]`) blank the whole React tree: there is no error boundary anywhere in the app, and `UpdateTiles` sits on the Devices page, so a bad answer takes the device list with it. The slice-4 server always sends arrays, so this needs a faulty or different server. Found by a scratch test (blank body); no committed test. | Mock `{hosts: null}` or `items: null`; render `Updates` or `UpdateTiles`. | none (documentation only) |
| Q-08 | Low | Documentation still shows the old names. `README.md` line 3028: security fix button "Patch Now" with `mode: security` (now "Upgrade without adding packages (not security-only)"). Line 3327: stale-list dialog text "Running Patch refreshes them first" (code now says "Running Patch everything"). Line 3467: label example `Patch (3 + DietPi)` (code produces `Patch everything (3 + DietPi)`). | grep README for "Patch Now" and "Patch (". | none |
| Q-09 | Low | In the table, a Can't tell status line and a group header truncate with CSS (`truncate`) and carry no `title`. At phone width several reasons ("all must be shown", FR-008) are cut off visually; the text is in the DOM, so screen readers read all of it. Not verifiable in jsdom. | Open `/updates` at 360 px with a host with three reasons. | none |
| Q-10 | Low | Host names are not cleaned of bidirectional controls on the server (only package text is), and the table renders them as is (inert as markup, but a right-to-left override reorders the visible name). AC-054 asks for inert text, which holds. A test confirms the character reaches the DOM. | Host name containing U+202E. | scratch only |

Probed and sound: unknown package state, item type and reason read as Can't tell / shown as given and not counted as up to date; mixed-fleet tile numbers equal the page totals for all five tiles; items with count 0 add nothing; two architectures of one package are two rows and count 2; markup, control and encoded characters in the URL stay text, very long unknown values are cut in the notice, a malformed percent escape does not throw; 500 hosts and 11,000 items draw at most about 80 rows, grouped too; the failed first load shows the error panel on tiles, page and device section; Windows and macOS stay Not supported and outside the Can't tell count; held list, hold warning, Other updaters, Review Patches, Update All Devices, Update All, patch badge and the Patch everything label survive (M50 to M52 and the existing DeviceDetail suites).

Note, not a defect: the Security tile counts only packages the server flags `yes`. Packages with `security: unknown` (marked "Security not reported" in the table) are counted in Package updates but never in Security updates, and the tile does not say how many there are on a Known host. Within the FRD table; worth a follow-up.

## Tests Added by QA

All in `web/src/pages/Updates.qa.test.tsx` (27 tests, marked "Added by QA Engineer"). Six are `it.fails`: they pass while the defect exists and go red when it is fixed, which is the signal to change them to `it`.

| Block | Tests | Covers |
|---|---|---|
| tile equals page for mixed data | 6 | AC-012 |
| URL state with odd values | 6 (1 it.fails) | AC-017/020, Q-04 |
| 500 hosts and 11,000 items | 2 | AC-056, NFR-006 |
| missing or unknown fields | 2 (1 it.fails) | FR-006, Q-06 |
| a zero must not read as healthy | 3 (3 it.fails) | FR-006, Q-01, Q-02, Q-03 |
| failed refresh on the device page | 1 (it.fails) | AC-017, Q-05 |
| sorting, tie-break, stale chip, tiles refresh note, Up to date pill | 7 | AC-020, AC-013, AC-017, AC-009 (mutation survivors) |

## Deviations from ADD
- None new. The engineer's listed deviations (DataTable `ariaLabel` and `fullRow` instead of `rowLabel` and `selectionState`; Not supported demo host; device page shows the section for any device with the `updates` feature on) are acceptable for a reading slice.

## Deviations from FRD
- FR-006 (Q-01, Q-02): success colour on zeros that old, missing or unchecked data could hide. Open.
- FR-017 (Q-04): repeated keys ignored without a notice. Open, low.
- FR-014 / AC-017 spirit (Q-05): a failed refresh on the device page is not shown.
- README (Q-08): old names still visible; the story renames them.

## Verdict Rationale
FAIL: Q-01, Q-02 and Q-05 are each a way for a surface the owner decides from to read healthy when it is not, and Q-01 and Q-02 contradict FR-006 directly. Tests are green because the defect-demonstration tests are `it.fails`. Everything else (calculation, state reading, caveats, error state, URL parsing, labels, preserved device-page content, performance) holds up under mutation.

## Action Required (for senior_dev, before re-review)
1. `web/src/components/updates/UpdateTiles.tsx`, `valueClass`: a zero is success-coloured only when the fleet has at least one Known host, `cantTell === 0`, and (for the Containers tile) `containersUnchecked === 0`. When every host is Not supported, use the neutral colour. Then change the Q-01 and Q-02 tests to `it`.
2. `web/src/components/updates/DeviceUpdates.tsx`: pass `query.isError` and show the same "The latest refresh failed" note (role status, warn colour) above the state block. Change the Q-05 test to `it`.
3. `web/src/pages/Updates.tsx`: show `updates-all-current` only when at least one host is Known (and not only Not supported). Change the Q-03 test to `it`.
4. `web/src/utils/updatesUrlState.ts` and `Updates.tsx`: report repeated keys (use `getAll`) and a cut `q` in the notice. Change the Q-04 test.
5. `web/src/utils/fleetUpdates.ts`: read a missing `count`, `security_count` and `containers_unchecked` as 0 (`?? 0`), and treat `null` `items`/`reasons`/`hosts` as empty; change the Q-06 test. Optionally add an error boundary around `UpdateTiles` so a bad answer cannot blank the Devices page (Q-07).
6. `README.md` lines 3028, 3327, 3467: use the new names.
7. Optional: `title` on the truncated status and group lines (Q-09); strip bidirectional controls from host names on the server (Q-10).

## What could not be tested
- Real layout: phone width, truncation, focus ring appearance and contrast (jsdom has no layout). Q-09 is from reading the classes.
- A real screen reader, and real keyboard focus order in a browser; only the roles, names, `aria-pressed` and `aria-live` were checked in tests.
- Real timing: 11,000 items were measured in jsdom only (about 0.1 s to the first rows); a browser was not used.
- A live server and the Go handler end to end (no live host was contacted; the Go tests were not run because no Go file changed).
- The demo pages by eye; the demo build compiles and its data tests pass.

## Fixed after QA (senior dev, 2026-12-15)

Q-01 to Q-09 are fixed; the six `it.fails` demonstrations are plain `it` tests. Q-10 is left to the server fix. Full frontend suite: 148 files, 2643 tests passing; `tsc` and `npm run build` clean.

- Q-01, Q-02: a zero is green only with at least one Known host, no Can't tell host, and (Containers tile) no unchecked containers.
- Q-03: `/updates` shows the all-clear only with a Known host and no failed refresh. With only Not supported hosts it says "rIOt collects no package data on these systems".
- Q-04: repeated keys and a cut search text (and a host list cut at 50) are named in the notice.
- Q-05: the device page shows the failed-refresh note; its empty-state "Everything is up to date" is not shown while a refresh has failed.
- Q-06, Q-07: the answer is normalised once in `useFleetUpdates` (`normalizeFleetUpdates`); a Known host without its items becomes Can't tell. No error boundary was added.
- Q-08: the three README spots use the new names (a fourth, `Patch (DietPi)`, too).
- Q-09: the status text and the group summary carry a `title` with the full text.
- Note: the Q-05 test's query `findByText('Up to date')` matched two elements (the pill and the summary line) and had been failing for that reason; it now uses `findAllByText`. The assertion is unchanged.

---

## Second round (QA, 2026-12-15, fixes ba3d6c6 and server merge bed8221)

**Verdict: PASS WITH NOTES.** Q-01 to Q-10 and M48 are fixed and each fix has a named test that fails when the fix is reverted. Two small holes remain in `normalizeFleetUpdates` (Q-11, Q-12). Both need an answer that the slice-4 server never sends, so they do not block.

### Runs
- `tsc --noEmit`: exit 0. `npm run build`: exit 0. `go build ./...`: exit 0. `go test` of `updatesview` and `handlers`: ok (covers Q-10).
- Full frontend suite: 149 files, 2651 tests passing (the engineer's 148 files and 2643 tests, plus QA's `Updates.qa2.test.tsx` with 8 tests, 2 of them `it.fails`). 0 failing, 0 skipped.

### Revert checks (each fix undone alone, then restored)
| Fix | Reverted change | Result |
|---|---|---|
| Q-01 | success colour without the Known-host condition | caught (2) |
| Q-02 | Containers tile ignores unchecked containers | caught (1) |
| Q-03 | all-clear without Known host / nothing-collected note removed | caught (2 / 1) |
| Q-03, Q-05 | all-clear, page empty state and device empty text ignore a failed refresh | R04, R06, R07 survived the engineer's tests; now caught by QA tests |
| Q-04 | repeated key, cut `q`, cut host list not reported | caught (2, 1, 1) |
| Q-05 | device-page note removed | caught (1) |
| Q-06, Q-07 | normalisation not applied; count default; Known host without items; null hosts; null reasons | caught (1, 2, 1, 1, 1) |
| Q-09 | title on the status text | caught (1) |
| Q-09 | title on the group summary | R18 survived; now caught by a QA test |
| M48 | first sentence of the old-mode confirmation | caught (1) |

### The edits to tests
- `Updates.qa.test.tsx`, `it.fails` to `it`: justified, the six defects are fixed and the assertions are unchanged.
- `findByText('Up to date')` to `findAllByText('Up to date')`: justified. The developer is right: the pill and the summary line both read "Up to date", so my query threw "multiple elements" and the `it.fails` test passed for the wrong reason (QA error). The assertion that matters (`refresh failed` appears) is unchanged, and reverting the fix (R03) now fails it for the right reason.
- `fleetUpdates.test.ts`: adds `known: 0` to the expected `dataQuality([])`, which is the new field. Justified; no check weakened.
- `SecurityScoreModal.label.test.tsx`: adds an assertion (M48). Strengthens.

### `normalizeFleetUpdates`
- Missing `package_state`: read as Can't tell by `hostState`; tile counts it, no green (tested).
- Missing or null `hosts`, `reasons`, `items`: read as empty; a Known host without `items` becomes Can't tell "No update data" (tested).
- Missing `containers_unchecked`: read as 0, so the Containers tile can be green when the field is simply absent. A choice, not a defect for this server (Go always sends it); documented by a test (note N-04).
- **Q-11 (Low, fixed after this round: only a host with no listed item reads "Up to date"):** an item without `count` becomes count 0, but it stays in the list. On a Known host with `up_to_date: true` that makes `isUpToDate` true, so the pill reads "Up to date" beside a listed item. Should be: an item whose count is missing counts as 1 (or the host becomes Can't tell). Test: `Updates.qa2.test.tsx`, "does not call a Known host up to date when an item it lists has no count" (`it.fails`).
- **Q-12 (Low, fixed after this round: such an answer shows the error state):** a `null` answer (not `{hosts: null}`) becomes an empty fleet, so the page says "No devices yet" and the tiles read as an empty fleet instead of the error state. Neutral colour, but it is the "could not load" case reading as "nothing there". Should be: throw in `normalizeFleetUpdates` when the answer is not an object, so the query shows the error. Test: same file, "shows an error, not 'No devices yet', when the whole answer is null" (`it.fails`).

### Still open
- Q-11, Q-12 (above). Both low, both need a faulty or different server.
- Not checked: real layout and screen reader (same limits as round one); the `title` of Q-09 is verified in the DOM only.

### Tests added in this round
`web/src/pages/Updates.qa2.test.tsx` (8 tests, "Added by QA Engineer"): device page and `/updates` after a failed refresh (4 tests), group summary title, missing `package_state`, missing `containers_unchecked`, and the two `it.fails` for Q-11 and Q-12.
