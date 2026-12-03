import { useEffect, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { useQueryClient } from '@tanstack/react-query'
import {
  asTakeoverState,
  pendingTakeovers,
  respondTakeover,
  startBrowserStream,
  stopBrowserStream,
  type TakeoverDecision,
  type TakeoverRequestView,
  type TakeoverState,
  type TakeoverStatus,
} from './api'

// The browser handover flow: the live card the backend holds, its events, and
// the decide handler. The card never decides for itself: every button tells
// the backend, and the backend answers with the state the card then shows.
// That is also what makes a failed hand-over visible — the settled status
// arrives with its reason, and the conversation keeps a notice row for it
// whether or not this window is still open.
export function useTakeoverFlow(agentID = 'default') {
  const [takeover, setTakeover] = useState<TakeoverRequestView | null>(null)
  const [takeoverState, setTakeoverState] = useState<TakeoverState>('requested')
  const [takeoverError, setTakeoverError] = useState<string>()
  const [takeoverBusy, setTakeoverBusy] = useState(false)
  const [frame, setFrame] = useState<string | undefined>()
  const qc = useQueryClient()
  const noticesKey = ['chat', agentID, 'notices']

  useEffect(() => {
    pendingTakeovers(agentID).then((l) => {
      const v = l && l[0]
      if (!v) return
      setTakeover(v)
      setTakeoverState(v.state)
      setTakeoverError(undefined)
    }).catch(() => {
      // A backend that is not up yet has no card to restore, and the events
      // will raise one the moment it does.
    })
    const unsubs = [
      Events.On('browser:takeover:requested', (event: any) => {
        const payload = (event?.data ?? event) as TakeoverRequestView
        if (!payload?.request_id || payload.agent_id !== agentID) return
        setTakeover(payload)
        setTakeoverState(asTakeoverState(payload.state))
        setTakeoverError(undefined)
      }),
      Events.On('browser:screencast:frame', (event: any) => {
        const payload = (event?.data ?? event) as { agent_id?: string; image?: string }
        if (!payload?.image || (payload.agent_id && payload.agent_id !== agentID)) return
        setFrame(payload.image)
      }),
      Events.On('browser:takeover:status', (event: any) => {
        const payload = (event?.data ?? event) as TakeoverStatus
        if (!payload?.request_id || payload.agent_id !== agentID) return
        const state = asTakeoverState(payload.state)
        // A state the UI does not know is treated as still asking, so the card
        // stays where the user can answer it instead of vanishing on them.
        if (state === 'requested') return
        if (state === 'active') {
        setTakeoverState('active')
          setTakeoverBusy(false)
          setTakeoverError(payload.error)
          return
        }
        // done | declined. The card's job ends here rather than staying up with
        // a settled pill, because the backend writes a notice row at the same
        // instant and the weave puts it exactly where the ask was: two rows
        // about one handover is one more than the user needs.
        setTakeover(null)
        setTakeoverState('requested')
        setTakeoverError(undefined)
        setTakeoverBusy(false)
        qc.invalidateQueries({ queryKey: noticesKey })
      }),
    ]
    return () => unsubs.forEach((u) => u && u())
  }, [agentID, qc])

  // While the user is driving, stream the live tab. The effect is keyed on the
  // state so taking over starts it and finishing or declining stops it; the
  // cleanup covers the card unmounting mid-stream.
  useEffect(() => {
    if (takeoverState !== 'active') {
      setFrame(undefined)
      return
    }
    startBrowserStream(agentID).catch(() => {
      // No live frame is not fatal: the still screenshot stays visible.
    })
    return () => {
      stopBrowserStream().catch(() => {})
    }
  }, [takeoverState, agentID])

  const decide = (decision: TakeoverDecision) => {
    if (!takeover || takeoverBusy) return
    setTakeoverBusy(true)
    respondTakeover(takeover.request_id, decision)
      .catch((err) => {
        setTakeoverError(err.message)
      })
      .finally(() => setTakeoverBusy(false))
  }

  return { takeover, takeoverState, takeoverError, takeoverBusy, frame, decide }
}
