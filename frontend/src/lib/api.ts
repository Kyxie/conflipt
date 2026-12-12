export type Device = {
  ip: string
  mac?: string
  vendor?: string
  local?: boolean
}

export type Discovery = {
  devices: Device[]
  subnets: string[]
  scannedAt: string
}

export type Settings = {
  mode: 'dhcp' | 'static'
  address?: string
  gateway?: string
  dns?: string[]
}

export type Change = {
  id: string
  state:
    | 'preparing'
    | 'awaiting_confirmation'
    | 'confirming'
    | 'cancelling'
    | 'confirmed'
    | 'cancelled'
    | 'expired'
    | 'failed'
  settings: Settings
  deadline?: string
  error?: string
}

export type Network = {
  interface: string
  ipv4: string[]
  change: Change | null
}

export class ApiError extends Error {
  constructor(
    public readonly status: number,
    message: string,
  ) {
    super(message)
  }
}

export async function api<T = void>(
  path: string,
  init?: RequestInit,
): Promise<T> {
  const headers = new Headers(init?.headers)
  if (init?.body) headers.set('Content-Type', 'application/json')
  const response = await fetch(`/api${path}`, { ...init, headers })

  if (!response.ok) {
    const payload = await response.json().catch(() => null)
    throw new ApiError(response.status, payload?.error ?? 'request failed')
  }
  if (response.status === 204) return undefined as T
  return response.json() as Promise<T>
}

export function isUnauthorized(error: unknown) {
  return error instanceof ApiError && error.status === 401
}
