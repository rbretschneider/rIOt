# Implementation Report

Story ID: PATCH-DASH-001, slice 5 (Web, reading)
Engineer: Senior Dev Agent (Frontend Engineer)
Date: 2026-12-15
Branch: `feat/patch-dash-s5-web`

Detected stack: React 18 + TypeScript (strict) + Vite, Tailwind with the design tokens in `index.css`, react-router v6, @tanstack/react-query, vitest + Testing Library. Web files only: no Go, agent, migration or dependency change.

## Completed Components

| File | Action | Notes |
|---|---|---|
| `web/src/types/models.ts` | modified | `UpdateHost`, `UpdateItem`, `FleetUpdatesResponse` and the state, reason, type and family unions |
| `web/src/api/client.ts` | modified | `getFleetUpdates(deviceId?)` |
| `web/src/api/demo-client.ts`, `demo-data.ts` | modified | Demo hosts for every state, invented names; 404 for an unknown device |
| `web/src/utils/updatesUrlState.ts` | new | URL filter parse and serialize, bounds, ignored-value notice |
| `web/src/utils/fleetUpdates.ts` | new | The one calculation (`itemTotal`), tiles, host state, words for ages and reasons, row arrangement |
| `web/src/hooks/useFleetUpdates.ts` | new | One React Query key; 60 s refetch, 120 s with a live WebSocket |
| `web/src/components/updates/HostState.tsx` | new | State pill, ages, reasons |
| `web/src/components/updates/UpdateTiles.tsx` | new | Five tiles, all-items link, error panel |
| `web/src/components/updates/UpdatesTable.tsx` | new | Windowed table, flags as words, plain-text cells |
| `web/src/components/updates/UpdateFilters.tsx` | new | Search, toggle groups (`aria-pressed`), server multi-select, group switch |
| `web/src/components/updates/DeviceUpdates.tsx` | new | Device page table |
| `web/src/pages/Updates.tsx`, `web/src/App.tsx` | new, modified | `/updates` route |
| `web/src/components/layout/AppShell.tsx` | modified | Updates item under Infrastructure |
| `web/src/pages/FleetOverview.tsx` | modified | Tiles replace the "OS Updates" card |
| `web/src/pages/DeviceDetail.tsx` | modified | "Pending Updates" replaced by the Updates section; Patch everything wording |
| `web/src/components/docker/DataTable.tsx` | modified | Optional `fullRow`, `ariaLabel`, `scrollbar-thin` |
| `web/src/utils/patchFlow.ts`, `SecurityScoreModal.tsx`, `pages/LearnMore.tsx` | modified | "Patch everything"; old `security` mode label |
| `web/src/test/fleetUpdatesFixtures.ts` | new | Test builders |
| `CHANGELOG.md`, `README.md` | modified | Unreleased entries; new "Fleet updates page" section; Patch renamed |

## Test Summary

| AC / area | Test file | Tests | Status |
|---|---|---|---|
| One calculation, tiles, counting, host state, words, arrangement | `utils/fleetUpdates.test.ts` | 66 | pass |
| URL filters, bounds, unknown values | `utils/updatesUrlState.test.ts` | 11 | pass |
| Tiles, caveats, error, links | `components/updates/UpdateTiles.test.tsx` | 15 | pass |
| AC-005, AC-008, AC-009 state pill, ages, reasons | `components/updates/HostState.test.tsx` | 11 | pass |
| Updates page: filters in URL, notices, empty states, windowing, plain text | `pages/Updates.test.tsx` | 39 | pass |
| AC-004, AC-008, AC-017, AC-020, AC-024 device page | `pages/DeviceDetail.updates.test.tsx` | 10 | pass |
| AC-012, AC-016, AC-017, AC-027 landing page | `pages/FleetOverview.updates.test.tsx` | 6 | pass |
| AC-015, AC-056 DataTable full row, scrollbar, window | `components/docker/DataTable.fullrow.test.tsx` | 6 | pass |
| AC-019 navigation | `components/layout/AppShell.updates.test.tsx` | 4 | pass |
| AC-017 client | `api/client.updates.test.ts` | 4 | pass |
| AC-059 demo | `api/demoFleetUpdates.test.ts` | 8 | pass |
| AC-035 old mode label | `components/SecurityScoreModal.label.test.tsx` | 4 | pass |

Existing tests changed for the rename and the new section: `DeviceDetail.extra`, `DeviceDetail.flows`, `DeviceDetail.patchflow`, `FleetOverview.states`, `utils/extraUpdaters`, `utils/patchFlow`, `PatchConfirmOptions`.

## Test Run Output

New tests (12 files):

```
Test Files  12 passed (12)
     Tests  184 passed (184)
```

Full frontend suite (`npm run test:run`, baseline before changes was 133 files, 2416 tests):

```
Test Files  145 passed (145)
     Tests  2601 passed (2601)
```

Type check `npx tsc --noEmit`: exit 0, no output.
Production build `npm run build`: exit 0 (`dist/` is git-ignored and not committed; the existing chunk-size warning is unchanged).
`go build ./...`: exit 0 (embedded `web/dist` is ignored). The Go tests were not run: no Go file changed.
Linter: the project has no lint script; `tsc` strict is the check.
The stderr noise in the suite is the same files and counts as before, apart from `useFleetMetrics.test.ts` (18 before, 21 now; timing-related warnings in a file this slice does not touch).

## Deviations from ADD

1. `DataTable` gets `ariaLabel` and `fullRow` (not named in the ADD) so a group header and a host status line can span the row. The ADD's `rowLabel` and `selectionState` props are not added: they serve the selection boxes of slice 10.
2. `labels.ts` is untouched; the old-mode label and its confirmation are constants in `patchFlow.ts` next to the other patch wording.
3. The row-count line reads "N rows." and the table draws about 40 of them. Changed after the visual check: the tile notes are shorter and no longer in the warning colour, hosts without a report are counted on the Can't tell tile only, the columns are narrower so that the flags fit at 1440 pixels, and the device page offers no host status filter.
4. Status rows are hidden when a type or flag filter excludes them; a note with a "Show those hosts" link takes their place. The device page has no status rows, because the host-state block already states the reasons.
5. Tile caveats count every Can't tell host (conservative), not only those that contribute a number.
6. Wording the FRD does not give: `lists_unknown` reads "Package list freshness not reported", `list_age_future` reads "Package list time is ahead of the clock".
7. Demo: no Windows or macOS device (adding devices would disturb the demo parity tests). The Not supported host is `nas-synology`. The demo `getPatchStatus` still lists it as apt (small inconsistency).
8. The device page Updates section now shows for any device when the `updates` feature is on (the old table showed only with telemetry).

## Notes for QA

- The server answer of slice 4 had everything needed. Observed, not changed: `not_selectable_reason` for kernels is `reboot_class`; `family` labels are not sent yet (slice 8); `actions` availability is not rendered in this slice; `update_reason` is not projected.
- Demo (`VITE_DEMO=true`): `/`, `/updates`, `/updates?type=package&flag=security`, `/updates?type=status&state=cant_tell`, `/updates?type=status&state=not_supported`, `/updates?group=server`, `/updates?type=bogus` (notice), and the device pages for proxmox-01 (every item type), k3s-worker-01 (up to date), k3s-worker-02 (agent only), pi-cameras (older agent), pi-dns (check failed), backup-server (old lists), desktop-dev (no data), nas-synology (not supported).
- Check at phone width, with the keyboard only, and with a screen reader: tile links, `aria-pressed` filters, the `aria-live` total line.
- Older tests that do not mock `getFleetUpdates` render the tiles' error panel quietly; that is test setup, not a product defect.
- The commit trailer uses `Claude Opus 5.5` as the task instruction names.

## Fixed after QA

QA findings Q-01 to Q-09 and mutation M48 were fixed in the same branch (see the "Fixed after QA" note in `docs/qa/PATCH-DASH-001-s5-qa-report.md`). New: `normalizeFleetUpdates` and `DataQuality.known` in `utils/fleetUpdates.ts`, `reason` on ignored URL values, `title` on cut status text. New tests: `utils/fleetUpdates.normalize.test.ts` (9), `pages/Updates.afterqa.test.tsx` (6). Final run: 148 files, 2643 tests passing; `tsc` and production build clean.
