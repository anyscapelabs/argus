import { useEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { useQueryClient } from '@tanstack/react-query'
import { ARGUS_API_URL, beginSignIn, cancelSignIn, checkSignIn, openExternalURL, type DesktopSignIn } from './api'

const messageOf = (error: unknown) => error instanceof Error ? error.message : String(error)

export function useDeviceSignIn() {
  const qc = useQueryClient()
  const [flow, setFlow] = useState<DesktopSignIn | null>(null)
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const attempt = useRef(0)

  useEffect(() => () => { attempt.current++ }, [])

  async function start() {
    const current = ++attempt.current
    setBusy(true); setMessage('')
    try {
      const next = await beginSignIn()
      if (attempt.current !== current) return
      setFlow(next)
      await openExternalURL(next.verificationURL)
    } catch (error) {
      if (attempt.current === current) setMessage(messageOf(error))
    } finally {
      if (attempt.current === current) setBusy(false)
    }
  }

  async function cancel() {
    attempt.current++
    setFlow(null); setBusy(true); setMessage('')
    try {
      await cancelSignIn()
      await qc.invalidateQueries({ queryKey: ['account'] })
    } catch (error) { setMessage(messageOf(error)) }
    finally { setBusy(false) }
  }

  useEffect(() => {
    if (!flow) return
    const current = attempt.current
    let live = true, polling = false
    let timer: ReturnType<typeof setTimeout>
    const poll = async () => {
      if (!live || polling || current !== attempt.current) return
      polling = true
      clearTimeout(timer)
      try {
        const result = await checkSignIn()
        if (!live || current !== attempt.current) return
        if (result.status === 'pending') { schedule(result.interval ?? flow.interval); return }
        if (result.status === 'approved' && result.account) {
          await qc.cancelQueries()
          if (!live || current !== attempt.current) return
          qc.removeQueries({ predicate: q => q.queryKey[1] !== 'key-status' })
          qc.setQueryData(['account', 'entitlements', ARGUS_API_URL], result.account)
          qc.setQueryData(['account', 'key-status'], true)
        } else {
          setMessage(result.status === 'denied' ? 'Sign-in was declined.' : 'Sign-in expired. Start again to get a new code.')
        }
        setFlow(null)
      } catch (error) {
        if (live && current === attempt.current) { setMessage(messageOf(error)); setFlow(null) }
      } finally { polling = false }
    }
    const schedule = (seconds: number) => { timer = setTimeout(() => void poll(), seconds * 1000) }
    schedule(flow.interval)
    const off = Events.On('account:auth-complete', () => void poll())
    return () => { live = false; clearTimeout(timer); off() }
  }, [flow, qc])

  return { flow, busy, message, start, cancel }
}
