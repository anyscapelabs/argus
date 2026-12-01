import { openExternalURL } from '../domains/account/api'
import { useDeviceSignIn } from '../domains/account/useDeviceSignIn'

export default function SignIn({ initialError }: { initialError?: string }) {
  const { flow, busy, message, start, cancel } = useDeviceSignIn()

  return (
    <div className="flex flex-1 flex-col items-center justify-center px-6 pb-12">
      <div className="flex w-full max-w-xs flex-col items-center text-center">
        <div className="flex items-center justify-center gap-3">
          <img
            src="/argus-logo.svg"
            alt="Argus"
            className="h-9 w-9 shrink-0 select-none"
          />
          <h1
            className="text-[32px] leading-none tracking-tight text-primary"
            style={{ fontFamily: "'Geist Pixel Square', monospace" }}
          >
            Argus
          </h1>
        </div>

        <p className="mt-3 text-sm leading-relaxed text-secondary">
          Your always-on companion for everyday work.
        </p>

        <div className="mt-8 flex w-full flex-col gap-3">
          {flow ? <>
            <p role="status" className="text-sm text-secondary">Approve the matching code in your browser.</p>
            <p className="font-mono text-xl tracking-widest text-primary">{flow.userCode}</p>
            <button type="button" className="text-sm text-primary underline" onClick={() => void openExternalURL(flow.verificationURL)}>Open browser again</button>
            <button type="button" className="text-sm text-secondary" onClick={() => void cancel()}>Cancel</button>
          </> : <button
            type="button"
            disabled={busy}
            onClick={() => void start()}
            className="flex h-10 w-full cursor-pointer items-center justify-center rounded-full bg-accent px-4 text-sm font-medium text-accent-foreground transition-colors hover:bg-hover-accent"
          >
            {busy ? 'Opening sign-in…' : 'Sign in'}
          </button>}
          {(message || (!flow && initialError)) && <p role="alert" className="text-sm text-secondary">{message || initialError}</p>}
        </div>
      </div>
    </div>
  )
}
