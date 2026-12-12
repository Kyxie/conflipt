import { useCallback, useEffect, useState } from 'react'
import { Laptop, RefreshCw, Router } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardAction,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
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
              disabled={pending}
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
                  return (
                    <li
                      key={device.ip + '-' + (device.mac ?? '')}
                      className="flex min-w-0 items-center gap-3 px-3 py-3"
                    >
                      <Icon
                        className="size-4 shrink-0 text-muted-foreground"
                        aria-hidden="true"
                      />
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-mono text-sm font-medium">
                            {device.ip}
                          </span>
                          {device.local && (
                            <Badge variant="secondary">This device</Badge>
                          )}
                        </div>
                        {device.mac && (
                          <div className="font-mono text-xs text-muted-foreground">
                            {device.mac}
                          </div>
                        )}
                      </div>
                      {device.vendor && (
                        <span className="max-w-[42%] text-right text-xs break-words text-muted-foreground sm:text-sm">
                          {device.vendor}
                        </span>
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
