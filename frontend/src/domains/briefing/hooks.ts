import { useInfiniteQuery, useQuery, type QueryClient } from '@tanstack/react-query'
import { Events } from '@wailsio/runtime'
import { briefings } from './api'

export function subscribeBriefings(qc: QueryClient) {
  const updated = Events.On('briefing:updated', () => { void qc.invalidateQueries({ queryKey: ['briefing'] }) })
  const connected = Events.On('integrations:changed', () => { void qc.invalidateQueries({ queryKey: ['briefing'] }) })
  return () => { updated(); connected() }
}
export function useToday(tenant: string) {
  return useQuery({ queryKey: ['briefing', tenant, 'today'], enabled: !!tenant, queryFn: () => briefings.Today() })
}
export function useBriefing(tenant: string, id: string) {
  return useQuery({ queryKey: ['briefing', tenant, id, 'detail'], enabled: !!tenant && !!id, queryFn: () => briefings.Get(id) })
}
export function useBriefingSettings(tenant: string) {
  return useQuery({ queryKey: ['briefing', tenant, 'settings'], enabled: !!tenant, queryFn: () => briefings.Settings() })
}
export function useBriefingHistory(tenant: string) {
  return useInfiniteQuery({ queryKey: ['briefing', tenant, 'history'], enabled: !!tenant, initialPageParam: '',
    queryFn: async ({ pageParam }) => (await briefings.History(pageParam)) ?? [],
    getNextPageParam: page => page.length === 20 ? page[page.length - 1].id : undefined })
}
