// packages/ui/utils/controlToken.ts
// The mxserver control token is a credential the user types once at
// the dashboard login; it lives only in this browser's localStorage.
// It must NEVER be served by the server (the old /config.js injection
// handed full control to anyone who could reach the dashboard port).
export const CONTROL_TOKEN_KEY = 'mxserver-control-token'

export function getStoredControlToken(): string | undefined {
  try {
    return localStorage.getItem(CONTROL_TOKEN_KEY) || undefined
  } catch {
    return undefined
  }
}

export function setStoredControlToken(token: string) {
  try {
    localStorage.setItem(CONTROL_TOKEN_KEY, token)
  } catch {
    // private mode etc.: session simply stays logged out
  }
}

export function clearStoredControlToken() {
  try {
    localStorage.removeItem(CONTROL_TOKEN_KEY)
  } catch {
    // ignore
  }
}
