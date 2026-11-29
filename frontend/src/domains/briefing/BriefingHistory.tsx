import { useBriefingHistory } from './hooks'
import { button } from './BriefingCard'

export default function BriefingHistory({ tenant, today, yesterday, select }: { tenant: string; today: string; yesterday: string; select: (id: string) => void }) {
  const history = useBriefingHistory(tenant)
  return <section className="space-y-2"><h2 className="text-lg font-medium">Previous briefings</h2>
    {history.data?.pages.flat().filter(r => r.date !== today).map(r => <button key={r.id} className="block text-left text-sm underline" onClick={() => select(r.id)}>
      {r.date === yesterday ? 'Yesterday' : r.date}{r.trigger === 'manual' ? ' · Since your briefing' : ''}{r.status === 'skipped' ? (r.reason === 'empty' ? ' · No briefing: nothing needed you.' : r.reason === 'past_cutoff' ? ' · Morning window passed' : ' · Some sources were unavailable') : ''}</button>)}
    {history.hasNextPage && <button className={button} disabled={history.isFetchingNextPage} onClick={() => void history.fetchNextPage()}>Older briefings</button>}
    {history.error && <p role="alert">{String(history.error)}</p>}</section>
}
