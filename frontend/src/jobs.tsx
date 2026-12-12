import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { ArrowUpRight, LoaderCircle } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { api, isUnauthorized } from '@/lib/api'
import type { Job, JobInput, JobsStatus } from '@/lib/api'
import { addressLink } from '@/lib/network'
import { ErrorMessage, errorMessage } from './feedback'

const newJob: JobInput = {
  address: '',
  start: '04:00',
  end: '07:00',
  enabled: true,
}

function HomeAddress({ address }: { address: string }) {
  const link = import.meta.env.DEV
    ? null
    : addressLink(address, location.href, 'jobs')
  const ip = address.split('/')[0]

  return link ? (
    <a
      href={link}
      className="inline-flex items-center gap-1 font-mono text-primary hover:underline"
    >
      {ip}
      <ArrowUpRight className="size-3.5" aria-hidden="true" />
    </a>
  ) : (
    <span className="font-mono">{ip}</span>
  )
}

function jobLabel(job: Job, status: JobsStatus) {
  if (status.activeJobId === job.id) {
    return status.run?.applied.split('/')[0] === job.address
      ? 'Running'
      : status.error
        ? 'Blocked'
        : 'Starting'
  }
  return job.enabled ? 'Scheduled' : 'Paused'
}

export function Jobs({
  onUnauthorized,
}: {
  onUnauthorized: (state: 'signed-out') => void
}) {
  const [status, setStatus] = useState<JobsStatus | null>(null)
  const [draft, setDraft] = useState<JobInput>(newJob)
  const [editing, setEditing] = useState<string | null>(null)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [offline, setOffline] = useState(false)

  useEffect(() => {
    if (pending) return
    const request = new AbortController()
    let timer: ReturnType<typeof setTimeout> | undefined
    async function refresh() {
      try {
        const snapshot = await api<JobsStatus>('/jobs', {
          signal: request.signal,
        })
        if (request.signal.aborted) return
        setStatus(snapshot)
        setOffline(false)
      } catch (error) {
        if (request.signal.aborted) return
        if (isUnauthorized(error)) onUnauthorized('signed-out')
        else setOffline(true)
      } finally {
        if (!request.signal.aborted) timer = setTimeout(refresh, 3000)
      }
    }
    void refresh()
    return () => {
      request.abort()
      clearTimeout(timer)
    }
  }, [onUnauthorized, pending])

  function clearDraft() {
    setEditing(null)
    setDraft(newJob)
  }

  async function update(path: string, init: RequestInit) {
    setPending(true)
    setError('')
    try {
      setStatus(await api<JobsStatus>(path, init))
      setOffline(false)
      return true
    } catch (error) {
      if (isUnauthorized(error)) onUnauthorized('signed-out')
      else setError(errorMessage(error))
      return false
    } finally {
      setPending(false)
    }
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const saved = await update(editing ? '/jobs/' + editing : '/jobs', {
      method: editing ? 'PUT' : 'POST',
      body: JSON.stringify({ ...draft, address: draft.address.trim() }),
    })
    if (saved) clearDraft()
  }

  const active = status?.jobs.find((job) => job.id === status.activeJobId)
  const releasing =
    status?.run && status.run.applied.split('/')[0] !== active?.address

  return (
    <div className="max-w-4xl space-y-4">
      <div className="flex flex-wrap gap-x-4 gap-y-1 text-sm text-muted-foreground">
        {status && (
          <span>
            Home IP <HomeAddress address={status.home} />
          </span>
        )}
        {status && <span className="ml-auto">{status.timezone}</span>}
      </div>
      <ErrorMessage message={error || status?.error || ''} />
      {(offline || releasing) && (
        <p role="status" className="text-sm text-muted-foreground">
          {offline ? 'Reconnecting…' : 'Releasing the job IP…'}
        </p>
      )}
      <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,320px)_minmax(0,1fr)]">
        <Card className="shadow-sm">
          <CardHeader>
            <CardTitle>{editing ? 'Edit job' : 'New job'}</CardTitle>
          </CardHeader>
          <CardContent>
            <form
              className="grid gap-4"
              onSubmit={(event) => void submit(event)}
            >
              <div className="grid gap-2">
                <Label htmlFor="job-address">Container IPv4 address</Label>
                <Input
                  id="job-address"
                  placeholder="192.168.5.80"
                  value={draft.address}
                  onChange={(event) =>
                    setDraft({ ...draft, address: event.target.value })
                  }
                  required
                />
              </div>
              <div className="grid grid-cols-2 gap-3">
                <div className="grid gap-2">
                  <Label htmlFor="job-start">Start time</Label>
                  <Input
                    id="job-start"
                    type="time"
                    value={draft.start}
                    onChange={(event) =>
                      setDraft({ ...draft, start: event.target.value })
                    }
                    required
                  />
                </div>
                <div className="grid gap-2">
                  <Label htmlFor="job-end">End time</Label>
                  <Input
                    id="job-end"
                    type="time"
                    value={draft.end}
                    onChange={(event) =>
                      setDraft({ ...draft, end: event.target.value })
                    }
                    required
                  />
                </div>
              </div>
              <div className="flex flex-wrap gap-2">
                <Button
                  type="submit"
                  className="flex-1"
                  disabled={pending || !status || offline}
                >
                  {pending && (
                    <LoaderCircle className="animate-spin" aria-hidden="true" />
                  )}
                  {editing ? 'Save changes' : 'Create daily job'}
                </Button>
                {editing && (
                  <Button
                    type="button"
                    variant="outline"
                    onClick={clearDraft}
                    disabled={pending}
                  >
                    Cancel
                  </Button>
                )}
              </div>
            </form>
          </CardContent>
        </Card>

        <Card className="gap-0 shadow-sm">
          <CardHeader className="pb-4">
            <CardTitle>Daily schedules</CardTitle>
          </CardHeader>
          <CardContent>
            {!status?.jobs.length ? (
              <p className="text-sm text-muted-foreground">
                {status ? 'No scheduled jobs yet.' : 'Loading jobs…'}
              </p>
            ) : (
              <ul className="divide-y border-t">
                {status.jobs.map((job) => {
                  const label = jobLabel(job, status)
                  const { id, ...input } = job
                  return (
                    <li key={id} className="space-y-2 py-3 last:pb-0">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="font-mono">{job.address}</span>
                        <Badge
                          variant={
                            label === 'Running' ? 'default' : 'secondary'
                          }
                        >
                          {label}
                        </Badge>
                      </div>
                      <p className="text-sm tabular-nums text-muted-foreground">
                        {job.start} – {job.end}
                        {job.end < job.start && ' next day'}
                      </p>
                      <div className="flex flex-wrap gap-1">
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          aria-label={'Edit job for ' + job.address}
                          disabled={pending || offline}
                          onClick={() => {
                            setEditing(id)
                            setDraft(input)
                            document.getElementById('job-address')?.focus()
                          }}
                        >
                          Edit
                        </Button>
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          aria-label={
                            (job.enabled ? 'Pause' : 'Enable') +
                            ' job for ' +
                            job.address
                          }
                          disabled={pending || offline}
                          onClick={() =>
                            void update('/jobs/' + id, {
                              method: 'PUT',
                              body: JSON.stringify({
                                ...input,
                                enabled: !input.enabled,
                              }),
                            }).then((saved) => {
                              if (saved && editing === id) clearDraft()
                            })
                          }
                        >
                          {job.enabled ? 'Pause' : 'Enable'}
                        </Button>
                        <Button
                          type="button"
                          size="sm"
                          variant="ghost"
                          aria-label={'Delete job for ' + job.address}
                          disabled={pending || offline}
                          onClick={() =>
                            void update('/jobs/' + id, {
                              method: 'DELETE',
                            }).then((saved) => {
                              if (saved && editing === id) clearDraft()
                            })
                          }
                        >
                          Delete
                        </Button>
                      </div>
                    </li>
                  )
                })}
              </ul>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  )
}
