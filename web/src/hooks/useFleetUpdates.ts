import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import { normalizeFleetUpdates } from '../utils/fleetUpdates'

/** Where the fleet updates answer is cached. The page, the tiles and the device table share it. */
export const FLEET_UPDATES_KEY = 'fleet-updates'

interface Options {
  /** Limits the answer to one device (the device page). */
  deviceId?: string
  /** A live WebSocket pushes changes elsewhere, so the poll can be slower. */
  wsConnected?: boolean
  enabled?: boolean
}

/**
 * GET /api/v1/fleet/updates (PATCH-DASH-001). Refreshes every 60 s, or every 120 s with a live
 * WebSocket, like patch status. A failed request is an error state for the caller; it is never
 * turned into an empty answer.
 */
export function useFleetUpdates({ deviceId, wsConnected = false, enabled = true }: Options = {}) {
  return useQuery({
    queryKey: [FLEET_UPDATES_KEY, deviceId ?? 'all'],
    queryFn: async () => normalizeFleetUpdates(await api.getFleetUpdates(deviceId)),
    refetchInterval: wsConnected ? 120_000 : 60_000,
    enabled,
  })
}
