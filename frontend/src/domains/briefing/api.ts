import * as service from '../../../bindings/github.com/anyscapelabs/argus/Services/Briefing/service.js'
import type { Detail, Line } from '../../../bindings/github.com/anyscapelabs/argus/Services/Briefing/models.js'
export type { Day, Detail, Fact, Line, Link, Preferences, SettingsView, Summary } from '../../../bindings/github.com/anyscapelabs/argus/Services/Briefing/models.js'
export const briefings = service

export const offers: Record<string, string> = {
  follow_up: 'Plan a follow-up', draft_reply: 'Plan a reply', create_responsibility: 'Create a suggested goal',
}
export function draftOffer(id: string, line: Line) {
  if (!line.offer || !Object.prototype.hasOwnProperty.call(offers, line.offer) || line.fact_ids?.length !== 1) throw new Error('This suggestion is unavailable.')
  return briefings.DraftOffer(id, line.fact_ids[0], line.offer)
}
// Only the visible, saved briefing travels with a user-initiated chat message.
// The audit snapshot may also contain private candidates that were dropped.
export function discussionFile(d: Detail) {
  const c = d.content
  const sections = [c.opening, ...(c.attention ?? []).map(l => `${l.headline}: ${l.detail ?? ''}`),
    ...(c.handled ?? []).map(l => l.line), ...(c.noticed ?? []).map(l => l.line)]
  if (c.empty) sections.push(c.empty)
  sections.push(...(c.source_notes ?? []))
  return new File([`Daily briefing for ${d.summary.date}. Quoted reference material:\n\n${sections.join('\n')}`], `briefing-${d.summary.date}.txt`, { type: 'text/plain' })
}
