import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { ArrowUpRight, CircleAlert, LoaderCircle } from 'lucide-react'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { api, isUnauthorized } from '@/lib/api'
import type { Change, Network, Settings } from '@/lib/api'
import { addressLink, isActive } from '@/lib/network'
import { ErrorMessage, errorMessage } from './feedback'

const labels: Record<Change['state'], string> = {
  preparing: 'Applying trial',
  awaiting_confirmation: 'Confirm IP change',
  confirming: 'Saving configuration',
  cancelling: 'Restoring configuration',
  confirmed: 'Configuration saved',
  cancelled: 'Configuration restored',
  expired: 'Trial expired. Configuration restored.',
  failed: 'IP change failed',
}

export function NetworkSettings({
  onUnauthorized,
}: {
  onUnauthorized: (state: 'signed-out') => void
}) {
  const [network, setNetwork] = useState<Network | null>(null)
  const [change, setChange] = useState<Change | null>(null)
  const [mode, setMode] = useState<Settings['mode']>('dhcp')
  const [address, setAddress] = useState('')
  const [gateway, setGateway] = useState('')
  const [dns, setDNS] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [offline, setOffline] = useState(false)
  const active = isActive(change)

  useEffect(() => {
    const request = new AbortController()
    let timer: ReturnType<typeof setTimeout> | undefined
    async function refresh() {
      try {
        const snapshot = await api<Network>('/network', {
          signal: request.signal,
        })
        if (request.signal.aborted) return
        setNetwork(snapshot)
        setChange(snapshot.change)
        setOffline(false)
      } catch (error) {
        if (request.signal.aborted) return
        if (isUnauthorized(error)) onUnauthorized('signed-out')
        else setOffline(true)
      } finally {
        if (!request.signal.aborted)
          timer = setTimeout(refresh, active ? 1200 : 5000)
      }
    }
    void refresh()
    return () => {
      request.abort()
      if (timer) clearTimeout(timer)
    }
  }, [active, onUnauthorized])

  async function update(path: string, init: RequestInit) {
    setPending(true)
    setError('')
    try {
      setChange(await api<Change>(path, init))
    } catch (error) {
      if (isUnauthorized(error)) onUnauthorized('signed-out')
      else setError(errorMessage(error))
    } finally {
      setPending(false)
    }
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (mode === 'static' && !address.trim()) {
      setError('Enter an IPv4 address and prefix.')
      return
    }
    const settings: Settings =
      mode === 'dhcp'
        ? { mode }
        : {
            mode,
            address: address.trim(),
            gateway: gateway.trim() || undefined,
            dns: dns.split(/[\s,\uFF0C]+/).filter(Boolean),
          }
    void update('/changes', { method: 'POST', body: JSON.stringify(settings) })
  }

  const reconnect =
    active && !import.meta.env.DEV
      ? addressLink(change?.settings.address, location.href)
      : null

  return (
    <section aria-label="Host IP settings" className="min-w-0 space-y-3">
      <ErrorMessage message={error} />
      {offline && (
        <p role="status" className="px-3 text-sm text-muted-foreground">
          Reconnecting…
        </p>
      )}
      <Card className="shadow-sm">
        <CardHeader>
          <CardTitle>Host IP settings</CardTitle>
          <div className="flex flex-wrap gap-x-2 text-xs text-muted-foreground">
            {network?.interface && <span>{network.interface}</span>}
            <span className="font-mono">
              {network
                ? network.ipv4.join(' · ') || 'No IPv4 address'
                : 'Loading…'}
            </span>
          </div>
        </CardHeader>
        <CardContent className="space-y-3">
          {change && (
            <Alert
              variant={change.state === 'failed' ? 'destructive' : 'default'}
            >
              <CircleAlert aria-hidden="true" />
              <AlertTitle>{labels[change.state]}</AlertTitle>
              {(active || change.error) && (
                <AlertDescription className="grid gap-2">
                  {change.error && <span>{change.error}</span>}
                  {active &&
                    change.settings.mode === 'static' &&
                    (reconnect ? (
                      <a
                        href={reconnect}
                        className="inline-flex w-fit items-center gap-1 font-medium text-primary"
                      >
                        Open {change.settings.address?.split('/')[0]}
                        <ArrowUpRight className="size-3.5" aria-hidden="true" />
                      </a>
                    ) : (
                      <span className="font-mono">
                        {change.settings.address}
                      </span>
                    ))}
                  {active && change.settings.mode === 'dhcp' && (
                    <span>Find the new IP in your router’s DHCP leases.</span>
                  )}
                  {active && change.deadline && (
                    <span>
                      Confirm by{' '}
                      {new Date(change.deadline).toLocaleTimeString('en', {
                        hour12: false,
                      })}
                      .
                    </span>
                  )}
                  {change.state === 'awaiting_confirmation' && !offline && (
                    <div className="flex flex-wrap gap-2">
                      <Button
                        type="button"
                        disabled={pending}
                        onClick={() =>
                          void update('/changes/' + change.id + '/confirm', {
                            method: 'POST',
                          })
                        }
                      >
                        Confirm
                      </Button>
                      <Button
                        type="button"
                        variant="outline"
                        disabled={pending}
                        onClick={() =>
                          void update('/changes/' + change.id, {
                            method: 'DELETE',
                          })
                        }
                      >
                        Roll back
                      </Button>
                    </div>
                  )}
                </AlertDescription>
              )}
            </Alert>
          )}
          {!active && (
            <form onSubmit={submit} className="grid gap-4" noValidate>
              <fieldset
                className="grid grid-cols-2 gap-1 rounded-full border bg-card p-1 shadow-xs"
                disabled={pending}
              >
                <legend className="sr-only">Address assignment</legend>
                <Button
                  type="button"
                  className="rounded-full"
                  variant={mode === 'dhcp' ? 'secondary' : 'ghost'}
                  aria-pressed={mode === 'dhcp'}
                  onClick={() => setMode('dhcp')}
                >
                  DHCP
                </Button>
                <Button
                  type="button"
                  className="rounded-full"
                  variant={mode === 'static' ? 'secondary' : 'ghost'}
                  aria-pressed={mode === 'static'}
                  onClick={() => setMode('static')}
                >
                  Static IP
                </Button>
              </fieldset>
              {mode === 'static' && (
                <>
                  <div className="grid gap-2">
                    <Label htmlFor="address">IPv4 address / prefix</Label>
                    <Input
                      id="address"
                      placeholder="192.168.1.30/24"
                      required
                      value={address}
                      onChange={(event) => setAddress(event.target.value)}
                    />
                  </div>
                  <div className="grid gap-2">
                    <Label htmlFor="gateway">Gateway</Label>
                    <Input
                      id="gateway"
                      placeholder="192.168.1.1"
                      value={gateway}
                      onChange={(event) => setGateway(event.target.value)}
                    />
                  </div>
                  <div className="grid gap-2">
                    <Label htmlFor="dns">DNS servers</Label>
                    <Input
                      id="dns"
                      placeholder="192.168.1.1, 1.1.1.1"
                      value={dns}
                      onChange={(event) => setDNS(event.target.value)}
                    />
                  </div>
                </>
              )}
              <Button type="submit" disabled={pending || offline || !network}>
                {pending && (
                  <LoaderCircle className="animate-spin" aria-hidden="true" />
                )}
                Try configuration
              </Button>
            </form>
          )}
        </CardContent>
      </Card>
    </section>
  )
}
