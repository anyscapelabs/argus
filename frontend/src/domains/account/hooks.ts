import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ARGUS_API_URL, entitlements, getKeyStatus, signOut } from './api'

// Auth failures (bad key, revoked key, unverified email) are fatal; retrying
// them just burns the 24h rate-limit budget. Everything else (boot with the
// backend cold, a dropped connection) is worth two more attempts.
const NON_RETRYABLE = /(invalid|revoked|expired|401|403|not valid|no longer valid|not verified)/i
function retryUnlessAuthFailure(failureCount: number, error: unknown): boolean {
  const message = errorMessage(error)
  if (NON_RETRYABLE.test(message)) return false
  return failureCount < 2
}

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) {
    const m = (error as { message: unknown }).message
    if (typeof m === 'string') return m
  }
  return String(error)
}

export type PairingState =
  | { status: 'pending' }
  | { status: 'absent' }
  | { status: 'invalid'; message: string }
  | { status: 'valid' }

export function useAccount(enabled = true) {
  return useQuery({
    queryKey: ['account', 'entitlements', ARGUS_API_URL],
    enabled,
    queryFn: async () => {
      const res = await entitlements()
      if (res.error) throw new Error(res.error.message)
      return res.account
    },
    staleTime: 60_000,
    retry: retryUnlessAuthFailure,
  })
}

export function usePairing(initialReady: boolean) {
  const qc = useQueryClient()
  const status = useQuery({
    queryKey: ['account', 'key-status'],
    enabled: initialReady,
    staleTime: Infinity,
    queryFn: async () => {
      const res = await getKeyStatus()
      if (res.error) throw new Error(res.error.message)
      return res.status?.hasKey ?? false
    },
  })

  const check = useAccount(status.data === true)

  const leave = useMutation({
    mutationFn: async () => {
      const res = await signOut()
      if (res.error) throw new Error(res.error.message)
    },
    onSuccess: async () => {
      await qc.cancelQueries()
      qc.setQueryData(['account', 'key-status'], false)
      qc.removeQueries({ predicate: q => q.queryKey[1] !== 'key-status' })
    },
  })

  const computing = status.isPending
  // A key that exists but has not yet been (re)confirmed counts as pending —
  // this covers the post-save moment before the entitlements proof lands.
  const pairing: PairingState = computing
    ? { status: 'pending' }
    : status.isError
      // A keyring/storage failure is not "no key": surface it instead of
      // masquerading as an unpaired machine.
      ? {
          status: 'invalid',
          message:
            errorMessage(status.error) ||
            'Your credentials could not be read from this device.',
        }
      : !status.data
        ? { status: 'absent' }
        : check.isPending
          ? { status: 'pending' }
          : check.isError
            ? { status: 'invalid', message: errorMessage(check.error) || 'Your account could not be verified.' }
            : { status: 'valid' }

  return { pairing, leave, account: pairing.status === 'valid' ? check.data : undefined }
}
