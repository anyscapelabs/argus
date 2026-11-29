import { useEffect, useRef, useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { briefings, type Detail, type Link } from './api'
import { useToday } from './hooks'
import BriefingCard, { button } from './BriefingCard'
import BriefingHistory from './BriefingHistory'

export default function Home({ tenant, requested, onSource, onDiscuss, settings }: { tenant: string; requested?: string; onSource: (l: Link) => void; onDiscuss: (d: Detail) => void; settings: () => void }) {
  const day = useToday(tenant)
  const [selected, select] = useState(requested ?? '')
  useEffect(() => { select(requested ?? '') }, [requested])
  const target = useRef<HTMLDivElement>(null)
  const current = day.data?.rows ?? []
  useEffect(() => { if (selected) target.current?.scrollIntoView({ block: 'start' }) }, [selected, day.data])
  const manual = useMutation({ mutationFn: () => Promise.resolve(briefings.BriefNow()), onSuccess: select })
  const routine = useMutation({ mutationFn: (replace: boolean) => Promise.resolve(briefings.ResolveRoutine(day.data!.routine_id!, replace)) })
  const render = (id: string) => <BriefingCard tenant={tenant} id={id} onSource={onSource} onDiscuss={onDiscuss} />
  return <main className="min-h-0 flex-1 overflow-y-auto p-6"><div className="mx-auto max-w-3xl space-y-5">
    <header className="flex flex-wrap items-center justify-between gap-2"><h1 className="text-xl font-medium">Today’s briefing</h1><div className="flex gap-2"><button className={button} disabled={!day.data?.can_generate || manual.isPending} onClick={() => manual.mutate()}>{manual.isPending ? 'Preparing…' : 'Brief me now'}</button><button className={button} onClick={settings}>Briefing settings</button></div></header>
    {day.isLoading && <p>Loading briefings…</p>}{day.data && !current.length && <p>No briefing saved for today.</p>}
    {[...current].sort((a,b) => Number(a.trigger === 'manual') - Number(b.trigger === 'manual')).map(row => <div key={row.id} ref={row.id === selected ? target : undefined}>{row.trigger === 'manual' && <h2>Since your briefing</h2>}{render(row.id)}</div>)}
    {day.data?.routine_id && <section className="space-y-2 rounded-xl border border-secondary p-4"><p>Argus now has a built-in briefing. Replace your routine?</p><p className="text-sm text-secondary">This pauses your existing morning briefing routine.</p><button className={button} disabled={routine.isPending} onClick={() => routine.mutate(true)}>Yes, pause the routine</button> <button className={button} disabled={routine.isPending} onClick={() => routine.mutate(false)}>Keep my routine</button></section>}
    {day.data && <BriefingHistory tenant={tenant} today={day.data.date} yesterday={day.data.yesterday} select={select} />}
    {selected && !current.some(r => r.id === selected) && <div ref={target}><h2>Saved briefing</h2>{render(selected)}</div>}
    {(day.error || manual.error || routine.error) && <p role="alert">{String(day.error || manual.error || routine.error)}</p>}
  </div></main>
}
