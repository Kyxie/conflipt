import { useCallback, useEffect, useState } from 'react'
import { Laptop, Pencil, RefreshCw, Router } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardAction,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { api, isUnauthorized } from '@/lib/api'
import type { Discovery } from '@/lib/api'
import { ErrorMessage, errorMessage } from './feedback'

export function Devices({
  onUnauthorized,
}: {
  onUnauthorized: (state: 'signed-out') => void
}) {
  const [result, setResult] = useState<Discovery | null>(null)
  const [pending, setPending] = useState(true)
  const [error, setError] = useState('')
  const [editor, setEditor] = useState<{ key: string; alias: string } | null>(
    null,
  )
  const [saving, setSaving] = useState(false)

  const scan = useCallback(
    async (signal?: AbortSignal) => {
      setPending(true)
      setError('')
      try {
        setResult(
          await api<Discovery>('/devices/scan', { method: 'POST', signal }),
        )
      } catch (error) {
        if (signal?.aborted) return
        if (isUnauthorized(error)) onUnauthorized('signed-out')
        else setError(errorMessage(error))
      } finally {
        if (!signal?.aborted) setPending(false)
      }
    },
    [onUnauthorized],
  )

  useEffect(() => {
    const request = new AbortController()
    void scan(request.signal)
    return () => request.abort()
  }, [scan])

  async function saveAlias(mac: string, value: string) {
    setSaving(true)
    setError('')
    try {
      const { alias } = await api<{ alias: string }>(
        `/devices/${encodeURIComponent(mac)}/alias`,
        { method: 'PUT', body: JSON.stringify({ alias: value }) },
      )
      setResult(
        (current) =>
          current && {
            ...current,
            devices: current.devices.map((device) =>
              device.mac === mac ? { ...device, alias } : device,
            ),
          },
      )
      setEditor(null)
    } catch (error) {
      if (isUnauthorized(error)) onUnauthorized('signed-out')
      else setError(errorMessage(error))
    } finally {
      setSaving(false)
    }
  }

  const count = result?.devices.length
  return (
    <section aria-label="Device list" className="min-w-0 space-y-3">
      <ErrorMessage message={error} />
      <Card className="min-w-0 shadow-sm" aria-busy={pending}>
        <CardHeader className="items-center">
          {count !== undefined && (
            <CardTitle>
              {count} {count === 1 ? 'device' : 'devices'}
            </CardTitle>
          )}
          {result && (
            <p className="min-w-0 font-mono text-xs break-words text-muted-foreground">
              {result.subnets.join(' · ')}
            </p>
          )}
          <CardAction>
            <Button
              variant="outline"
              size="icon"
              aria-label={pending ? 'Scanning devices' : 'Scan devices'}
              title={pending ? 'Scanning devices' : 'Scan devices'}
              onClick={() => void scan()}
              disabled={pending || editor !== null}
            >
              <RefreshCw
                className={pending ? 'animate-spin' : undefined}
                aria-hidden="true"
              />
            </Button>
          </CardAction>
        </CardHeader>
        {result && (
          <CardContent>
            {count ? (
              <ul
                aria-label="Discovered devices"
                className="divide-y rounded-xl border"
              >
                {result.devices.map((device) => {
                  const Icon = device.local ? Router : Laptop
                  const { ip, mac, alias } = device
                  const key = ip + '-' + (mac ?? '')
                  return (
                    <li key={key} className="min-w-0 space-y-2 px-3 py-3">
                      <div className="flex min-w-0 items-center gap-3">
                        <Icon
                          className="size-4 shrink-0 text-muted-foreground"
                          aria-hidden="true"
                        />
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            {alias ? (
                              <span className="min-w-0 text-sm font-medium wrap-anywhere">
                                {alias}
                              </span>
                            ) : (
                              <span className="font-mono text-sm font-medium">
                                {ip}
                              </span>
                            )}
                            {device.local && (
                              <Badge variant="secondary">This device</Badge>
                            )}
                          </div>
                          <div className="flex flex-wrap gap-x-2 font-mono text-xs text-muted-foreground">
                            {alias && <span>{ip}</span>}
                            {mac && <span>{mac}</span>}
                          </div>
                        </div>
                        {device.vendor && (
                          <span className="max-w-[30%] text-right text-xs wrap-anywhere text-muted-foreground sm:text-sm">
                            {device.vendor}
                          </span>
                        )}
                        {mac && (
                          <Button
                            variant="ghost"
                            size="icon"
                            className="shrink-0"
                            aria-label={`${alias ? 'Edit' : 'Add'} alias for ${ip}`}
                            title={alias ? 'Edit alias' : 'Add alias'}
                            aria-expanded={editor?.key === key}
                            disabled={pending || editor !== null}
                            onClick={() => {
                              setError('')
                              setEditor({ key, alias: alias ?? '' })
                            }}
                          >
                            <Pencil aria-hidden="true" />
                          </Button>
                        )}
                      </div>
                      {mac && editor?.key === key && (
                        <form
                          className="flex flex-wrap items-center gap-2 pl-7"
                          onSubmit={(event) => {
                            event.preventDefault()
                            if (!saving) void saveAlias(mac, editor.alias)
                          }}
                        >
                          <Input
                            aria-label={`Alias for ${ip}`}
                            placeholder="Device alias"
                            className="min-w-32 flex-1"
                            value={editor.alias}
                            onChange={(event) =>
                              setEditor({ key, alias: event.target.value })
                            }
                            disabled={saving}
                            autoFocus
                          />
                          <div className="flex flex-wrap gap-1">
                            <Button type="submit" disabled={saving}>
                              {saving ? 'Saving…' : 'Save'}
                            </Button>
                            {alias && (
                              <Button
                                type="button"
                                variant="ghost"
                                disabled={saving}
                                onClick={() => void saveAlias(mac, '')}
                              >
                                Remove
                              </Button>
                            )}
                            <Button
                              type="button"
                              variant="ghost"
                              disabled={saving}
                              onClick={() => {
                                setError('')
                                setEditor(null)
                              }}
                            >
                              Cancel
                            </Button>
                          </div>
                        </form>
                      )}
                    </li>
                  )
                })}
              </ul>
            ) : (
              <p
                className="rounded-xl border px-3 py-6 text-center text-muted-foreground"
                role="status"
              >
                No devices found
              </p>
            )}
          </CardContent>
        )}
      </Card>
    </section>
  )
}
