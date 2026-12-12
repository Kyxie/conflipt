import type { Change } from './api.ts'

export function isActive(change: Change | null) {
  return (
    change !== null &&
    ['preparing', 'awaiting_confirmation', 'confirming', 'cancelling'].includes(
      change.state,
    )
  )
}

export function addressLink(
  address: string | undefined,
  currentURL: string,
  tab: 'network' | 'jobs' = 'network',
) {
  const ip = address?.split('/')[0]
  if (
    !ip ||
    !/^\d{1,3}(\.\d{1,3}){3}$/.test(ip) ||
    ip.split('.').some((octet) => Number(octet) > 255)
  )
    return null

  const target = new URL(currentURL)
  if (target.hostname === ip) return null
  target.hostname = ip
  target.pathname = '/'
  target.search = tab === 'network' ? '?tab=network' : ''
  target.hash = tab === 'jobs' ? '#jobs' : ''
  return target.toString()
}
