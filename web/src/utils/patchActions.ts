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
