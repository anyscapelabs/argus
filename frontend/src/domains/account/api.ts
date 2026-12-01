import { Browser } from '@wailsio/runtime'
import * as AccountService from '../../../bindings/github.com/anyscapelabs/argus/Services/Account/service.js'
import type { DesktopSignIn, EntitlementsView, KeyStatusResult, SaveAccountKeyResult } from '../../../bindings/github.com/anyscapelabs/argus/Services/Shared/models.js'

// The backend the agent pairs with. Override with VITE_ANYSCAPE_GATEWAY_URL
// (preferred) or the deprecated VITE_ARGUS_API_URL when pointing at a
// non-default Anyscape Gateway deployment.
export const ARGUS_API_URL: string =
  import.meta.env.VITE_ANYSCAPE_GATEWAY_URL ??
  import.meta.env.VITE_ARGUS_API_URL ??
  'https://api.anyscapelabs.com'

// The web console (dashboard) origin, where billing and settings live.
export const CONSOLE_URL: string =
  import.meta.env.VITE_ANYSCAPE_CONSOLE_URL ?? 'https://console.anyscapelabs.com'

export async function getKeyStatus(): Promise<KeyStatusResult> {
  return AccountService.GetKeyStatus()
}

export const beginSignIn = () => AccountService.BeginSignIn(ARGUS_API_URL)
export const checkSignIn = AccountService.CheckSignIn
export const cancelSignIn = AccountService.CancelSignIn

export async function signOut(): Promise<SaveAccountKeyResult> {
  return AccountService.DeleteKey()
}

export async function entitlements(): Promise<EntitlementsView> {
  return AccountService.Entitlements(ARGUS_API_URL)
}

export async function openDashboard(path: string): Promise<void> {
  const url = `${CONSOLE_URL}${path}`.replace(/([^:])\/{2,}/g, '$1/')
  await openExternalURL(url)
}

export async function openExternalURL(url: string): Promise<void> {
  try {
    await Browser.OpenURL(url)
  } catch {
    window.open(url, '_blank', 'noopener,noreferrer')
  }
}

export type { DesktopSignIn, EntitlementsView, KeyStatusResult, SaveAccountKeyResult }
