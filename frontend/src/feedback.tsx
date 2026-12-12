import { CircleAlert } from 'lucide-react'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { ApiError } from '@/lib/api'

export function ErrorMessage({ message }: { message: string }) {
  if (!message) return null

  return (
    <Alert variant="destructive">
      <CircleAlert aria-hidden="true" />
      <AlertDescription>{message}</AlertDescription>
    </Alert>
  )
}

export function errorMessage(error: unknown) {
  return error instanceof ApiError
    ? error.message
    : 'Could not reach the server. Try again.'
}
