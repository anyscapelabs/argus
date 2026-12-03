import { useEffect, useState } from 'react'
import { FiFolder, FiInbox, FiRepeat, FiBell, FiInfo } from 'react-icons/fi'
import ProactiveList from '../components/proactive/ProactiveList'
import { loadPreferences, markPreferenceDirty, savePreference } from '../domains/preferences/api'
import * as InboxService from '../../bindings/github.com/anyscapelabs/argus/Services/Inbox/service.js'
import * as RoutinesService from '../../bindings/github.com/anyscapelabs/argus/Services/Routines/service.js'

type FlagKey =
  | 'organizer.enabled'
  | 'organizer.auto'
  | 'inbox.enabled'
  | 'inbox.auto'
  | 'routines.enabled'
  | 'smart_reminders.enabled'

const DEFAULTS: Record<FlagKey, boolean> = {
  'organizer.enabled': false,
  'organizer.auto': false,
  'inbox.enabled': false,
  'inbox.auto': false,
  'routines.enabled': false,
  'smart_reminders.enabled': false,
}

// The backend stores every flag as the string "true"/"false" and treats a
// missing key as off, so the page mirrors that exactly.
function parseFlags(all: Record<string, string>): Record<FlagKey, boolean> {
  const out = { ...DEFAULTS }
  for (const key of Object.keys(DEFAULTS) as FlagKey[]) {
    if (all[key] === 'true') out[key] = true
    else if (all[key] === 'false') out[key] = false
  }
  return out
}

export default function Assistant({ agentID }: { agentID: string }) {
  const [flags, setFlags] = useState<Record<FlagKey, boolean>>(DEFAULTS)
  const [loaded, setLoaded] = useState(false)
  const [checkBusy, setCheckBusy] = useState<Record<'inbox' | 'routines', boolean>>({ inbox: false, routines: false })
  const [checkError, setCheckError] = useState<Record<'inbox' | 'routines', string>>({ inbox: '', routines: '' })

  useEffect(() => {
    let live = true
    loadPreferences()
      .then((all) => {
        if (!live) return
        setFlags(parseFlags(all))
        setLoaded(true)
      })
      .catch((err) => console.warn('could not load assistant preferences', err))
    return () => {
      live = false
    }
  }, [])

  const toggle = (key: FlagKey, next: boolean) => {
    markPreferenceDirty(key)
    setFlags((prev) => ({ ...prev, [key]: next }))
    savePreference(key, next ? 'true' : 'false').catch((err) =>
      console.warn(`could not save ${key}`, err),
    )
  }

  const checkNow = async (kind: 'inbox' | 'routines') => {
    setCheckBusy((prev) => ({ ...prev, [kind]: true }))
    setCheckError((prev) => ({ ...prev, [kind]: '' }))
    try {
      const res = kind === 'inbox' ? await InboxService.CheckNow() : await RoutinesService.CheckNow()
      if (!res.ok) throw new Error(res.error?.message ?? 'Could not start a check')
    } catch (err) {
      setCheckError((prev) => ({ ...prev, [kind]: err instanceof Error ? err.message : String(err) }))
    } finally {
      setCheckBusy((prev) => ({ ...prev, [kind]: false }))
    }
  }

  const checkButton = (kind: 'inbox' | 'routines') => (
    <button
      type="button"
      disabled={checkBusy[kind]}
      onClick={() => void checkNow(kind)}
      className="shrink-0 cursor-pointer rounded-full border border-secondary px-3 py-1 text-xs font-medium text-secondary transition-colors hover:bg-hover-secondary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
    >
      {checkBusy[kind] ? 'Checking…' : 'Check now'}
    </button>
  )

  // A child switch (auto-apply) is meaningless while its parent is off, so it
  // is disabled rather than silently effective.
  const set = (
    key: FlagKey,
    label: string,
    description: string,
    icon: React.ReactNode,
    disabled = false,
    action?: React.ReactNode,
    error?: string,
  ) => (
    <div className="flex items-center justify-between gap-4 py-3">
      <div className="flex items-start gap-3">
        <span className={`mt-0.5 ${flags[key] && !disabled ? 'text-info' : 'text-secondary'}`}>{icon}</span>
        <div>
          <p className="text-sm font-medium text-primary">{label}</p>
          <p className="text-xs text-secondary">{description}</p>
          {error && <p role="alert" className="mt-1 text-xs text-danger">{error}</p>}
        </div>
      </div>
      <div className="flex shrink-0 items-center gap-2">
        {action}
        <Toggle
          checked={flags[key] && !disabled}
          disabled={disabled || !loaded}
          label={label}
          onChange={(checked) => toggle(key, checked)}
        />
      </div>
    </div>
  )

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto bg-primary">
      <div className="mx-auto flex w-full max-w-4xl flex-1 flex-col gap-7 px-5 pb-10 pt-2 sm:px-8">
        <header className="flex max-w-2xl flex-col gap-1">
          <h1 className="text-2xl font-medium tracking-tight text-primary">Assistant</h1>
          <p className="text-sm leading-6 text-secondary">
            Background help that watches for you, but always asks first. Turn an area on and Argus
            will start proposing actions; nothing is carried out until you approve it.
          </p>
        </header>

        <ProactiveList agentID={agentID} />

        <section className="rounded-2xl border border-primary p-2">
          <div className="px-3 pt-2">
            <h2 className="text-sm font-medium text-primary">Standing help</h2>
            <p className="text-xs text-secondary">Each task below proposes first. “Do it for me” is a separate, explicit opt-in.</p>
          </div>
          <div className="divide-y divide-primary px-3">
            {set('organizer.enabled', 'File my downloads', 'Watches your files and offers to move new ones into sensible folders.', <FiFolder size={16} />)}
            {set('organizer.auto', 'File without asking', 'Apply the folder moves automatically. You can still undo each one.', <FiFolder size={16} />, !flags['organizer.enabled'])}
            {set('inbox.enabled', 'Tidy my inbox', 'Sorts spam and promotions and drafts replies. It never sends mail.', <FiInbox size={16} />, false, checkButton('inbox'), checkError.inbox)}
            {set('inbox.auto', 'Tidy without asking', 'Archives, trashes and labels automatically. Drafts still wait for you.', <FiInbox size={16} />, !flags['inbox.enabled'])}
            {set('routines.enabled', 'Notice routines', 'Suggests turning repeated patterns into a saved routine.', <FiRepeat size={16} />, false, checkButton('routines'), checkError.routines)}
            {set('smart_reminders.enabled', 'Notice reminders', 'Picks up “I’ll follow up on…” from your conversations and offers a reminder.', <FiBell size={16} />)}
          </div>
        </section>

        <div className="flex items-start gap-3 rounded-xl border border-primary px-4 py-3 text-sm text-secondary">
          <FiInfo size={15} className="mt-0.5 shrink-0" />
          <p className="leading-5">
            Deleting is never permanent. Mail is archived or moved to Trash, and files move rather than
            disappear; every applied action keeps an Undo.
          </p>
        </div>
      </div>
    </div>
  )
}

function Toggle({ checked, disabled, label, onChange }: { checked: boolean; disabled: boolean; label: string; onChange: (next: boolean) => void }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={`relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border transition-colors disabled:cursor-not-allowed disabled:opacity-50 ${
        checked ? 'border-accent bg-accent' : 'border-secondary bg-secondary'
      }`}
    >
      <span className={`inline-block h-3.5 w-3.5 rounded-full bg-accent-foreground transition-transform ${checked ? 'translate-x-[18px]' : 'translate-x-0.5'}`} />
    </button>
  )
}
