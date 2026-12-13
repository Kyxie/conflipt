import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { FormEvent } from 'react'
import {
  ArrowLeft,
  CalendarClock,
  ChevronRight,
  LoaderCircle,
  LockKeyhole,
  LogOut,
  Network,
  Settings as SettingsIcon,
  SlidersHorizontal,
} from 'lucide-react'
import { Button, buttonVariants } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { api, ApiError, isUnauthorized } from '@/lib/api'
import { Devices } from './devices'
import { ErrorMessage, errorMessage } from './feedback'
import { Jobs } from './jobs'
import { NetworkSettings } from './network-settings'

type Page = 'jobs' | 'devices' | 'settings' | 'ip'

const desktopMediaQuery = '(min-width: 64rem)'
const navigationItem =
  'flex min-h-14 flex-col items-center justify-center gap-1 text-xs font-medium text-muted-foreground aria-[current=page]:text-primary focus-visible:outline-2 focus-visible:outline-ring focus-visible:outline-offset-[-2px] lg:min-h-10 lg:flex-row lg:gap-2 lg:rounded-lg lg:px-4 lg:text-sm lg:hover:bg-muted lg:aria-[current=page]:bg-secondary'
const settingsRow =
  'flex min-h-12 w-full items-center gap-3 px-4 py-3 text-left text-sm font-medium outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset'

function currentPage(): Page {
  switch (location.hash) {
    case '#jobs':
      return 'jobs'
    case '#settings':
      return 'settings'
    case '#settings/ip':
      return 'ip'
    case '#devices':
      return 'devices'
    default:
      return new URLSearchParams(location.search).get('tab') === 'network'
        ? 'ip'
        : 'jobs'
  }
}

function subscribeDesktop(onChange: () => void) {
  const media = window.matchMedia(desktopMediaQuery)
  media.addEventListener('change', onChange)
  return () => media.removeEventListener('change', onChange)
}

function isDesktop() {
  return window.matchMedia(desktopMediaQuery).matches
}

export function App() {
  const [session, setSession] = useState<
    'checking' | 'signed-out' | 'signed-in'
  >('checking')
  const [page, setPage] = useState(currentPage)
  const desktop = useSyncExternalStore(subscribeDesktop, isDesktop)
  const heading = useRef<HTMLHeadingElement>(null)
  const [lockPending, setLockPending] = useState(false)
  const [lockError, setLockError] = useState('')
  const settingsVisible = page === 'settings' || page === 'ip'

  useEffect(() => {
    const request = new AbortController()
    api('/session', { signal: request.signal }).then(
      () => setSession('signed-in'),
      () => {
        if (!request.signal.aborted) setSession('signed-out')
      },
    )
    return () => request.abort()
  }, [])

  useEffect(() => {
    const navigate = () => setPage(currentPage())
    window.addEventListener('hashchange', navigate)
    return () => window.removeEventListener('hashchange', navigate)
  }, [])

  useEffect(() => {
    if (!desktop && session === 'signed-in') heading.current?.focus()
  }, [desktop, page, session])

  async function lock() {
    setLockPending(true)
    setLockError('')
    try {
      await api('/logout', { method: 'POST' })
      history.replaceState(null, '', '/#jobs')
      setPage('jobs')
      setSession('signed-out')
    } catch (error) {
      if (isUnauthorized(error)) setSession('signed-out')
      else setLockError(errorMessage(error))
    } finally {
      setLockPending(false)
    }
  }

  if (session === 'checking') {
    return (
      <p
        className="mx-auto mt-8 max-w-md px-4 text-sm text-muted-foreground sm:mt-24 sm:px-5"
        role="status"
      >
        Connecting…
      </p>
    )
  }

  if (session === 'signed-out') {
    return <Unlock onUnlock={() => setSession('signed-in')} />
  }

  return (
    <main className="mx-auto max-w-6xl px-3 pt-6 pb-[calc(5rem+env(safe-area-inset-bottom))] sm:px-8 sm:pt-12 lg:pb-12">
      <nav
        aria-label="Main navigation"
        className="fixed inset-x-0 bottom-0 z-10 grid grid-cols-3 border-t bg-card pb-[env(safe-area-inset-bottom)] lg:static lg:mb-8 lg:flex lg:w-fit lg:gap-1 lg:rounded-xl lg:border lg:p-1"
      >
        <a
          href="#jobs"
          aria-current={page === 'jobs' ? 'page' : undefined}
          className={navigationItem}
        >
          <CalendarClock className="size-5 lg:size-4" aria-hidden="true" />
          Jobs
        </a>
        <a
          href="#devices"
          aria-current={page === 'devices' ? 'page' : undefined}
          className={navigationItem}
        >
          <Network className="size-5 lg:size-4" aria-hidden="true" />
          Devices
        </a>
        <a
          href="#settings"
          aria-current={settingsVisible ? 'page' : undefined}
          className={navigationItem}
        >
          <SettingsIcon className="size-5 lg:size-4" aria-hidden="true" />
          Settings
        </a>
      </nav>
      <h1
        ref={heading}
        tabIndex={-1}
        className="mb-5 text-2xl font-semibold tracking-tight outline-none sm:mb-8 sm:text-4xl"
      >
        {page === 'jobs' ? 'Jobs' : page === 'devices' ? 'Devices' : 'Settings'}
      </h1>
      <div>
        {page === 'jobs' && <Jobs onUnauthorized={setSession} />}
        {settingsVisible && (
          <div className="min-w-0 max-w-lg space-y-3">
            {page === 'ip' ? (
              <>
                <a
                  href="#settings"
                  aria-label="Back to settings"
                  className={buttonVariants({
                    variant: 'ghost',
                    size: 'lg',
                    className: 'min-h-11',
                  })}
                >
                  <ArrowLeft aria-hidden="true" /> Settings
                </a>
                <NetworkSettings onUnauthorized={setSession} />
              </>
            ) : (
              <>
                <ErrorMessage message={lockError} />
                <Card className="gap-0 py-0 shadow-sm">
                  <ul aria-label="Settings menu" className="divide-y">
                    <li>
                      <a href="#settings/ip" className={settingsRow}>
                        <SlidersHorizontal
                          className="size-4 text-muted-foreground"
                          aria-hidden="true"
                        />
                        <span className="flex-1">IP settings</span>
                        <ChevronRight
                          className="size-4 text-muted-foreground"
                          aria-hidden="true"
                        />
                      </a>
                    </li>
                    <li>
                      <button
                        type="button"
                        onClick={() => void lock()}
                        disabled={lockPending}
                        className={
                          settingsRow + ' cursor-pointer disabled:opacity-50'
                        }
                      >
                        {lockPending ? (
                          <LoaderCircle
                            className="size-4 animate-spin text-muted-foreground"
                            aria-hidden="true"
                          />
                        ) : (
                          <LogOut
                            className="size-4 text-muted-foreground"
                            aria-hidden="true"
                          />
                        )}
                        Lock dashboard
                      </button>
                    </li>
                  </ul>
                </Card>
              </>
            )}
          </div>
        )}
        {page === 'devices' && <Devices onUnauthorized={setSession} />}
      </div>
    </main>
  )
}

function Unlock({ onUnlock }: { onUnlock: () => void }) {
  const [password, setPassword] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if ([...password].length < 6) {
      setError('Enter at least 6 characters.')
      return
    }
    setPending(true)
    setError('')
    try {
      await api('/login', {
        method: 'POST',
        body: JSON.stringify({ password }),
      })
      onUnlock()
    } catch (error) {
      if (isUnauthorized(error)) setError('Incorrect password.')
      else if (error instanceof ApiError && error.status === 429)
        setError('Too many attempts. Try again in a minute.')
      else setError(errorMessage(error))
    } finally {
      setPending(false)
    }
  }

  return (
    <main className="mx-auto mt-8 max-w-md px-4 sm:mt-24 sm:px-5">
      <Card className="shadow-sm">
        <CardHeader>
          <div className="mb-3 grid size-10 place-items-center rounded-xl bg-secondary text-primary">
            <LockKeyhole className="size-5" aria-hidden="true" />
          </div>
          <CardTitle>
            <h1 className="text-xl">Unlock dashboard</h1>
          </CardTitle>
        </CardHeader>
        <CardContent>
          <form className="grid gap-4" onSubmit={submit} noValidate>
            <div className="grid gap-2">
              <Label htmlFor="dashboard-password">Password</Label>
              <Input
                id="dashboard-password"
                type="password"
                autoComplete="current-password"
                minLength={6}
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                required
              />
            </div>
            <ErrorMessage message={error} />
            <Button type="submit" disabled={pending || !password}>
              {pending && (
                <LoaderCircle className="animate-spin" aria-hidden="true" />
              )}
              Unlock
            </Button>
          </form>
        </CardContent>
      </Card>
    </main>
  )
}
