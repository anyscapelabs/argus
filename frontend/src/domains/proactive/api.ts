import * as service from '../../../bindings/github.com/anyscapelabs/argus/Services/Proactive/service.js'
import type { ProactiveView } from '../../../bindings/github.com/anyscapelabs/argus/Services/Shared/models.js'

export type { ProactiveView }
export const proactive = service

export const kindLabels: Record<string, string> = {
  file_move: 'Shall I file this?',
  routine: 'A routine I noticed',
  reminder: 'A reminder I noticed',
  inbox_archive: 'Archive mail',
  inbox_trash: 'Trash mail',
  inbox_label: 'Label mail',
  inbox_draft: 'Draft a reply',
}

export function kindLabel(kind: string): string {
  return kindLabels[kind] ?? 'A suggestion'
}

// Confidence is a coarse "how sure am I" hint, not a probability the user
// must interpret. Three buckets are enough to colour the card.
export function confidenceLabel(confidence: number): { label: string; tone: string } {
  if (confidence >= 0.9) return { label: 'Very confident', tone: 'text-success' }
  if (confidence >= 0.75) return { label: 'Confident', tone: 'text-info' }
  return { label: 'Worth a look', tone: 'text-secondary' }
}
