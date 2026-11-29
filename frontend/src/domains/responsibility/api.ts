import * as service from '../../../bindings/github.com/anyscapelabs/argus/Services/Responsibility/service.js'
import * as preferences from '../../../bindings/github.com/anyscapelabs/argus/Services/Preferences/service.js'
export type { Responsibility, Run } from '../../../bindings/github.com/anyscapelabs/argus/Storage/models.js'
export type { ApprovalView } from '../../../bindings/github.com/anyscapelabs/argus/Services/Responsibility/models.js'
export const goals = service
export const flag = 'responsibilities_enabled'
export async function enabled() {
  const res = await preferences.Get(flag)
  if (res.error) throw new Error(res.error.message)
  return res.value === 'true'
}

export interface Notice { kind: 'blocked' | 'approved' | 'cancelled' | 'digest'; responsibility_id: string; approval_id?: string; action_id?: string; receipt?: string; reason?: string }
export function readNotice(raw?: string): Notice | undefined {
  try {
    const card = JSON.parse(raw ?? '')
    if (['blocked', 'approved', 'cancelled', 'digest'].includes(card.kind)) return card
  } catch { /* Keep the backend's readable text if an older card cannot be decoded. */ }
}
