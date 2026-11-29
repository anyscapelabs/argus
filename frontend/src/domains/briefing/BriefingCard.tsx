import { useEffect } from 'react'
import { useMutation } from '@tanstack/react-query'
import { briefings, draftOffer, offers, type Detail, type Line, type Link } from './api'
import { useBriefing } from './hooks'

export const button = 'rounded-lg border border-secondary px-3 py-1.5 text-sm hover:bg-hover-primary disabled:opacity-50'
type Actions = { onSource: (link: Link) => void; onDiscuss: (d: Detail) => void }

export function BriefingContent({ data, onSource, onDiscuss, create, busy }: Actions & { data: Detail; create: (l: Line) => void; busy: boolean }) {
  const { content, snapshot, summary } = data
  const sources = (line: Line) => {
    const ids = new Set(line.fact_ids?.flatMap(id => snapshot.proof?.[id] ?? []))
    const facts = data.facts?.filter(f => ids.has(f.id)) ?? []
    const buttons = facts.map(f => <button key={f.id} className="mr-2 text-xs underline" onClick={() => onSource(f.link)}>{f.title}</button>)
    return facts.length > 1 ? <details><summary className="cursor-pointer text-xs text-secondary">{facts.length} sources</summary>{buttons}</details> : <div>{buttons}</div>
  }
  return <article aria-label="Daily briefing" className="space-y-4 rounded-xl border border-secondary bg-secondary p-4">
    {summary.status === 'ready' ? <>
      <h3 className="text-lg font-medium">{content.opening}</h3>
      {!!content.attention?.length && <section><h4>Needs your attention</h4><ol className="list-decimal space-y-2 pl-5">{content.attention.map(l => <li key={l.fact_ids?.join(',')}><strong>{l.headline}</strong><p>{l.detail}</p>{sources(l)}</li>)}</ol></section>}
      {!!content.handled?.length && <section><h4>While you were away, Argus handled {snapshot.handled_count} {snapshot.handled_count === 1 ? 'thing' : 'things'}</h4><ul>{content.handled.map(l => <li key={l.fact_ids?.join(',')}>{l.line}{sources(l)}</li>)}</ul></section>}
      {!!content.noticed?.length && <section><h4>One thing I noticed</h4>{content.noticed.map(l => {
        const id = l.fact_ids?.[0] ?? '', draft = data.drafts?.[id]
        return <div key={id} className="mt-2"><p>{l.line}</p>{sources(l)}{draft
          ? <button className={button} onClick={() => onSource({ kind: 'responsibility', id: draft, agent: 'default' })}>View suggested goal</button>
          : <button className={button} disabled={busy} onClick={() => create(l)}>{offers[l.offer ?? ''] ?? 'Review suggestion'}</button>}</div>
      })}</section>}
      {content.empty && <p>{content.empty}</p>}
    </> : <p>{summary.status === 'skipped' ? (summary.reason === 'past_cutoff' ? 'No briefing: the morning window passed.' : snapshot.unavailable?.length ? 'No briefing from the available sources.' : 'No briefing: nothing needed you.') : summary.status === 'failed' ? 'This briefing couldn’t be prepared.' : 'Preparing your briefing…'}</p>}
    {content.source_notes?.map(s => <p className="text-sm text-secondary" key={s}>{s}</p>)}
    {summary.status === 'ready' && <button className={button} onClick={() => onDiscuss(data)}>Discuss in chat</button>}
    {!!data.facts?.length && <details className="text-xs text-secondary"><summary>Why these items?</summary><ul>{data.facts.map(f => <li key={f.id}>{f.title} · {f.score.toFixed(2)} · {f.included ? 'included' : 'not shown'} · {f.reasons?.join(', ').replace(/_/g, ' ')}</li>)}</ul></details>}
  </article>
}

export default function BriefingCard({ tenant, id, ...actions }: Actions & { tenant: string; id: string }) {
  const { data, error } = useBriefing(tenant, id)
  const offer = useMutation({ mutationFn: (line: Line) => Promise.resolve(draftOffer(id, line)) })
  const { mutate: markRead, error: readError } = useMutation({ mutationFn: (key: string) => Promise.resolve(briefings.MarkRead(key)) })
  useEffect(() => { if (data?.summary.status === 'ready' && !data.summary.read) markRead(id) }, [id, data?.summary.status, data?.summary.read, markRead])
  return <>{data && <BriefingContent data={data} {...actions} create={offer.mutate} busy={offer.isPending} />}
    {!data && !error && <p>Loading briefing…</p>}{(error || offer.error || readError) && <p role="alert">{String(error || offer.error || readError)}</p>}</>
}
