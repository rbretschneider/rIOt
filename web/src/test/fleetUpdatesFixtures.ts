import type { FleetUpdatesResponse, UpdateHost, UpdateItem } from '../types/models'

// Builders for the answer of GET /api/v1/fleet/updates. Host names are invented.

export const NOW = Date.parse('2026-12-15T12:00:00Z')
export const NOW_ISO = '2026-12-15T12:00:00Z'

export const minutesAgo = (n: number) => new Date(NOW - n * 60_000).toISOString()
export const hoursAgo = (n: number) => new Date(NOW - n * 3_600_000).toISOString()
export const daysAgo = (n: number) => new Date(NOW - n * 86_400_000).toISOString()

const TOO_OLD = {
  available: false,
  code: 'refused_helper_too_old',
  message: 'The maintenance helper on this host is too old. Re-run install.sh as root on this host.',
}

export function item(over: Partial<UpdateItem> & Pick<UpdateItem, 'id' | 'type' | 'name'>): UpdateItem {
  return {
    security: 'no',
    held: false,
    summary: false,
    lists_out_of_date: false,
    selectable: false,
    count: 1,
    security_count: 0,
    ...over,
  }
}

export function pkg(name: string, over: Partial<UpdateItem> = {}): UpdateItem {
  return item({
    id: `pkg:${name}`,
    type: 'package',
    name,
    installed: '1.0-1',
    available: '1.0-2',
    source: 'stable',
    selectable: true,
    ...over,
  })
}

export function securityPkg(name: string, over: Partial<UpdateItem> = {}): UpdateItem {
  return pkg(name, { source: 'stable-security', security: 'yes', security_count: 1, ...over })
}

export function host(hostname: string, over: Partial<UpdateHost> = {}): UpdateHost {
  return {
    device_id: `dev-${hostname}`,
    hostname,
    status: 'online',
    os_family: 'linux',
    os_name: 'Debian GNU/Linux 13',
    package_state: 'known',
    reasons: [],
    up_to_date: false,
    updates_at: minutesAgo(5),
    lists_refreshed_at: hoursAgo(1),
    package_manager: 'apt',
    auto_patch: false,
    repair_suggested: false,
    containers_unchecked: 0,
    actions: { security_only: TOO_OLD, selected: TOO_OLD, check: TOO_OLD },
    items: [],
    ...over,
  }
}

/** A Known host with nothing out of date. */
export const upToDateHost = (hostname: string) => host(hostname, { up_to_date: true })

/** A Can't tell host. */
export const cantTellHost = (hostname: string, reasons: UpdateHost['reasons'], over: Partial<UpdateHost> = {}) =>
  host(hostname, { package_state: 'cant_tell', reasons, ...over })

export const notSupportedHost = (hostname: string, over: Partial<UpdateHost> = {}) =>
  host(hostname, { package_state: 'not_supported', os_family: 'windows', os_name: 'Windows 11', package_manager: '', updates_at: null, lists_refreshed_at: null, ...over })

export const answer = (...hosts: UpdateHost[]): FleetUpdatesResponse => ({ generated_at: NOW_ISO, hosts })

/** One item of every type on a Known host (AC-019). */
export function everyTypeHost(hostname = 'alpha'): UpdateHost {
  return host(hostname, {
    items: [
      securityPkg('openssl'),
      pkg('curl'),
      pkg('nginx', { held: true, selectable: false, not_selectable_reason: 'held' }),
      pkg('linux-image-amd64', { class: 'kernel', selectable: false, not_selectable_reason: 'reboot_class', security: 'yes', security_count: 1, source: 'stable-security' }),
      item({ id: 'reboot', type: 'reboot', name: 'Reboot required' }),
      item({ id: 'release', type: 'release', name: 'Debian 14', available: 'Debian 14' }),
      item({ id: 'extra:dietpi', type: 'extra', name: 'DietPi', installed: '9.20.1', available: '10.8.2' }),
      item({ id: 'container:c1', type: 'container', name: 'web', source: 'registry.example/web:1' }),
      item({ id: 'agent', type: 'agent', name: 'rIOt agent', installed: '2.90.0', available: '2.91.0' }),
    ],
  })
}

/** An old agent: 30 updates, 7 of them security, no per-package flags (AC-010). */
export function oldAgentHost(hostname = 'oldie'): UpdateHost {
  return host(hostname, {
    package_state: 'cant_tell',
    reasons: ['list_age_unknown'],
    lists_refreshed_at: null,
    items: [
      item({ id: 'summary:more', type: 'package', name: '30 more packages', security: 'unknown', summary: true, count: 30 }),
      item({ id: 'summary:security', type: 'package', name: '7 security updates; this agent does not say which', security: 'yes', summary: true, count: 0, security_count: 7 }),
    ],
  })
}

/** Stale lists: 38 updates, 3 of them security; only the 3 are listed (AC-013). */
export function staleHost(hostname = 'stale'): UpdateHost {
  return host(hostname, {
    package_state: 'cant_tell',
    reasons: ['lists_stale'],
    items: [
      securityPkg('a', { lists_out_of_date: true }),
      securityPkg('b', { lists_out_of_date: true }),
      securityPkg('c', { lists_out_of_date: true }),
    ],
  })
}
