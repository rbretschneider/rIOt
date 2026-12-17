import type { UpdateActionAvailability } from '../types/models'

// PATCH-DASH-001 slice 6: the words for the refusals of the host-level rules. The server and the
// agent send the same texts (internal/models/patch_refusal.go); this table only backs a code that
// arrives without a message, so nobody ever reads a raw code. Slices 9 and 10 add the rest.

const HOST_REFUSALS: Record<string, string> = {
  refused_patching_off: 'Patching is turned off on this agent (commands.allow_patching: false).',
  refused_agent_too_old: 'The agent must be updated to use this action.',
  refused_helper_too_old: 'The maintenance helper on this host is too old. Re-run install.sh as root on this host.',
  refused_not_apt: 'This action is only supported on apt hosts.',
  refused_offline: 'This host is offline.',
  refused_busy: 'Nothing was installed. Another package operation is running on this host.',
  refused_check_too_soon: 'Checked recently. Try again in a few minutes.',
  refused_run_limit: 'Too many maintenance runs on this host in the last hour. Try again later.',
  refused_security_set_unknown: 'Nothing was installed. rIOt could not prove which updates are security updates on this host.',
  refused_package_state_broken: 'Nothing was installed. The package state needs repair. Use Repair package state first. If that is not enough, use Patch everything.',
  refused_refresh_failed: 'Nothing was installed. The package lists could not be refreshed.',
  refused_plan_unverified: 'Nothing was installed. The planned change could not be verified.',
  refused_incomplete_family: 'Nothing was installed. Packages of one family must be upgraded together. Use Patch everything.',
}

const GENERIC = 'This action cannot be started on this host right now.'

/** Plain words for a refusal code. An unknown code gives a generic sentence, never the code. */
export function refusalText(code: string | undefined): string {
  return (code && HOST_REFUSALS[code]) || GENERIC
}

/** The sentence under a button that cannot be used: the server's message, or the table's. */
export function unavailableText(a: UpdateActionAvailability): string {
  const message = a.message?.trim()
  return message ? message : refusalText(a.code)
}

/** What a user reads when the server refuses a request outright (the 4xx answer of the command endpoint). */
export function refusalFromError(error: unknown): string | null {
  if (typeof error !== 'object' || error === null) return null
  const e = error as { code?: unknown; message?: unknown }
  if (typeof e.code === 'string' && e.code.startsWith('refused_')) {
    return typeof e.message === 'string' && e.message.trim() ? e.message : refusalText(e.code)
  }
  return null
}

/** The sentence about automatic patching that goes with Check now (FR-048). */
export const AUTO_PATCH_CHECK_NOTE =
  'Automatic patching is on for this host. Updates found by Check now may then be installed by its normal automatic patching.'

/** How a finished Security only run is shown: a success, a notice (it did what it could and left something out), or a failure. */
export type PatchResultKind = 'success' | 'notice' | 'failure'

/** The kind of a result step of Security only (PATCH-DASH-001 slice 9), or null for any other step. */
export function securityResultKind(step: string | undefined | null): PatchResultKind | null {
  switch (step) {
    case 'installed':
    case 'nothing_to_do':
      return 'success'
    case 'installed_left_out':
    case 'security_left_out':
      return 'notice'
    case 'download_failed':
    case 'install_failed':
    case 'verify_failed':
      return 'failure'
    default:
      return step?.startsWith('refused_') ? 'failure' : null
  }
}

/** The sentence that is added after a successful repair: a repair installs no pending update. */
export const REPAIR_NOT_UPDATED_NOTE = 'Pending updates were not installed.'

/** The two sentences of the Security only dialog. */
export const SECURITY_ONLY_DIALOG = [
  'Security only installs the security updates that rIOt can prove from this host\u2019s own package lists, and nothing else.',
  'Other updates, held packages and kernel or GPU packages are left out, and the host is not rebooted.',
] as const

/** The two sentences of the Repair package state dialog. */
export const REPAIR_DIALOG = [
  'This runs apt\u2019s own repair of the package state (finishing unfinished packages and fixing broken dependencies).',
  'It installs no pending update, but it can install packages that unfinished packages need.',
] as const
