import type { AuthResponse } from './types'
import { apiErrorCounter } from '../telemetry'

type QueryValue = string | number | boolean | null | undefined
type QueryParams = Record<string, QueryValue | QueryValue[]>

export class ApiError extends Error {
  status: number

  constructor(message: string, status: number) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

const API_BASE = (import.meta.env.VITE_API_URL ?? 'http://localhost:8090').replace(/\/$/, '')
const SESSION_KEY = 'babelsuite.session'
export const SESSION_CHANGED_EVENT = 'babelsuite:session-changed'
const GET_CACHE_TTL_MS = 5000
const CHANGE_REQUIRED = 'change-required'
const WEAK_ADMIN = 'weak-admin'

/** What the page keeps of a session between visits: who it is, and what it may not do yet. */
interface StoredSession {
  user: AuthResponse['user']
  workspace: AuthResponse['workspace']
  expiresAt: string
  restrictions?: string[]
}

const inflightGetRequests = new Map<string, Promise<unknown>>()
const cachedGetResponses = new Map<string, { expiresAt: number; value: unknown }>()

export function encodeQueryString(params: QueryParams = {}) {
  const pairs: string[] = []

  for (const key of Object.keys(params).sort()) {
    const values = Array.isArray(params[key]) ? params[key] : [params[key]]
    for (const value of values) {
      if (value === undefined || value === null || value === '') {
        continue
      }
      pairs.push(`${encodeURIComponent(key)}=${encodeURIComponent(String(value))}`)
    }
  }

  return pairs.join('&')
}

export function buildApiPath(path: string, params: QueryParams = {}) {
  const query = encodeQueryString(params)
  if (!query) {
    return path
  }

  return `${path}${path.includes('?') ? '&' : '?'}${query}`
}

// What the page remembers of a session is who is signed in, never the token: the
// token lives in an HttpOnly cookie the browser sends and no script can read.
export function getSession(): AuthResponse | null {
  const raw = window.localStorage.getItem(SESSION_KEY)
  if (!raw) {
    return null
  }

  try {
    const stored = JSON.parse(raw) as StoredSession & { token?: unknown }
    // A session kept by an older version held its token here. That token is not
    // sent any more, so the session is over: drop it, and the token with it.
    if (stored.token !== undefined || !stored.user) {
      window.localStorage.removeItem(SESSION_KEY)
      return null
    }
    const restrictions = stored.restrictions ?? []
    return {
      user: stored.user,
      workspace: stored.workspace,
      expiresAt: stored.expiresAt,
      passwordChangeRequired: restrictions.includes(CHANGE_REQUIRED) || undefined,
      weakAdminPassword: restrictions.includes(WEAK_ADMIN) || undefined,
    }
  } catch {
    window.localStorage.removeItem(SESSION_KEY)
    return null
  }
}

export function saveSession(session: AuthResponse) {
  clearRequestCache()
  // The two limits a session can carry are flags, kept as a list of names.
  const restrictions: string[] = []
  if (session.passwordChangeRequired) restrictions.push(CHANGE_REQUIRED)
  if (session.weakAdminPassword) restrictions.push(WEAK_ADMIN)
  const remembered: StoredSession = {
    user: session.user,
    workspace: session.workspace,
    expiresAt: session.expiresAt,
    restrictions,
  }
  window.localStorage.setItem(SESSION_KEY, JSON.stringify(remembered))
  window.dispatchEvent(new Event(SESSION_CHANGED_EVENT))
}

export function clearSession() {
  clearRequestCache()
  window.localStorage.removeItem(SESSION_KEY)
  window.dispatchEvent(new Event(SESSION_CHANGED_EVENT))
}

// Ends the session on the server, which is what clears the cookie, and then here.
export async function signOut() {
  const headers = buildRequestHeaders({ method: 'POST' })
  await ensureCSRFToken(headers)
  await fetch(`${API_BASE}/api/v1/auth/sign-out`, { method: 'POST', headers, credentials: 'same-origin' }).catch(() => undefined)
  clearSession()
}

export function handleUnauthenticated() {
  // The sign-in pages and the single sign-on callback explain a refusal themselves.
  const alreadyOnAuth = window.location.pathname.startsWith('/sign-') || window.location.pathname.startsWith('/auth/')
  if (!alreadyOnAuth) {
    clearSession()
    const returnTo = encodeURIComponent(window.location.pathname + window.location.search)
    window.location.replace(`/sign-in?returnTo=${returnTo}`)
  }
}

export function buildStreamUrl(path: string, params: QueryParams = {}) {
  const base = API_BASE || (typeof window !== 'undefined' ? window.location.origin : '')
  const url = new URL(path, base)
  appendQueryParams(url.searchParams, params)
  return url
}

export async function request<T>(path: string, init: RequestInit = {}) {
  const method = (init.method ?? 'GET').toUpperCase()
  const headers = buildRequestHeaders(init)
  const cacheKey = method === httpMethodGet ? buildGetCacheKey(path, headers) : ''

  if (method === httpMethodGet) {
    const cached = cachedGetResponses.get(cacheKey)
    if (cached && cached.expiresAt > Date.now()) {
      return clonePayload(cached.value as T)
    }

    const inflight = inflightGetRequests.get(cacheKey)
    if (inflight) {
      return clonePayload((await inflight) as T)
    }
  }

  const runRequest = async () => {
    if (method !== httpMethodGet && method !== 'HEAD') {
      await ensureCSRFToken(headers)
    }

    const response = await fetch(`${API_BASE}${path}`, {
      ...init,
      method,
      headers,
      credentials: 'same-origin',
    })

    const text = await response.text()
    const payload = parseResponsePayload(response, text)

    if (!response.ok) {
      const message = extractErrorMessage(path, response, payload)
      apiErrorCounter.add(1, { 'api.path': path, 'http.status_code': response.status })
      if (response.status === 401) {
        handleUnauthenticated()
      }
      throw new ApiError(message, response.status)
    }

    if (typeof payload === 'string') {
      apiErrorCounter.add(1, { 'api.path': path, 'http.status_code': response.status })
      throw new ApiError(extractUnexpectedSuccessMessage(path, response, payload), response.status)
    }

    return payload
  }

  if (method === httpMethodGet) {
    const inflight = runRequest()
    inflightGetRequests.set(cacheKey, inflight)
    try {
      const payload = await inflight
      cachedGetResponses.set(cacheKey, {
        expiresAt: Date.now() + GET_CACHE_TTL_MS,
        value: clonePayload(payload),
      })
      return clonePayload(payload as T)
    } finally {
      inflightGetRequests.delete(cacheKey)
    }
  }

  const payload = await runRequest()
  clearRequestCache()
  return payload as T
}

const httpMethodGet = 'GET'

function appendQueryParams(searchParams: URLSearchParams, params: QueryParams) {
  for (const key of Object.keys(params).sort()) {
    const values = Array.isArray(params[key]) ? params[key] : [params[key]]
    for (const value of values) {
      if (value === undefined || value === null || value === '') {
        continue
      }
      searchParams.append(key, String(value))
    }
  }
}

function buildRequestHeaders(init: RequestInit) {
  const headers = new Headers(init.headers)

  // Asks the server to keep the session's tokens in cookies and out of its answers.
  headers.set('X-BabelSuite-Session', 'cookie')

  if (init.body != null && shouldUseJsonContentType(init.body) && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }

  const csrfToken = readCSRFCookie()
  if (csrfToken && !headers.has('X-CSRF-Token')) {
    headers.set('X-CSRF-Token', csrfToken)
  }

  return headers
}

// The server hands out the CSRF cookie on a read and refuses a write without it.
// A visitor whose first request is a write, such as one who opens a reset link
// from a mail, has no cookie yet, so one read fetches it first. A request with a
// bearer token needs none.
async function ensureCSRFToken(headers: Headers) {
  if (headers.has('Authorization') || headers.has('X-CSRF-Token')) {
    return
  }
  await fetch(`${API_BASE}/api/v1/auth/config`, { credentials: 'same-origin' }).catch(() => undefined)
  const token = readCSRFCookie()
  if (token) {
    headers.set('X-CSRF-Token', token)
  }
}

export function readCSRFCookie(): string {
  const match = document.cookie.match(/(?:^|;\s*)csrf_token=([^;]*)/)
  return match ? decodeURIComponent(match[1]) : ''
}

function shouldUseJsonContentType(body: BodyInit) {
  return typeof body === 'string'
}

function buildGetCacheKey(path: string, headers: Headers) {
  const headerKey = Array.from(headers.entries())
    .filter(([key]) => key.toLowerCase() !== 'authorization')
    .sort(([left], [right]) => left.localeCompare(right))
    .map(([key, value]) => `${key}:${value}`)
    .join('|')

  return `${path}::${headerKey}`
}

function clearRequestCache() {
  inflightGetRequests.clear()
  cachedGetResponses.clear()
}

function clonePayload<T>(value: T): T {
  if (value === null || value === undefined) {
    return value
  }

  if (typeof structuredClone === 'function') {
    return structuredClone(value)
  }

  return JSON.parse(JSON.stringify(value)) as T
}

function parseResponsePayload(response: Response, text: string): unknown {
  const trimmed = text.trim()
  if (!trimmed) {
    return null
  }

  const contentType = response.headers.get('content-type')?.toLowerCase() ?? ''
  const looksJson = contentType.includes('application/json') || trimmed.startsWith('{') || trimmed.startsWith('[')
  if (!looksJson) {
    return trimmed
  }

  try {
    return JSON.parse(trimmed) as unknown
  } catch {
    return trimmed
  }
}

function extractErrorMessage(
  path: string,
  response: Response,
  payload: unknown,
) {
  if (
    payload &&
    typeof payload === 'object' &&
    'error' in payload &&
    typeof payload.error === 'string' &&
    payload.error
  ) {
    return payload.error
  }

  if (typeof payload === 'string') {
    const normalized = normalizePayloadSnippet(payload)
    if (response.status === 404 && normalized.toLowerCase().includes('page not found')) {
      return `The backend at ${API_BASE} does not expose ${path}. You are likely connected to an older BabelSuite server.`
    }

    if (normalized.startsWith('<!doctype html') || normalized.startsWith('<html')) {
      return `The server returned HTML instead of JSON for ${path}. Check VITE_API_URL and make sure the BabelSuite API is running.`
    }

    return `The backend returned a non-JSON ${response.status} response for ${path}: ${truncatePayload(normalized)}`
  }

  return `Request to ${path} failed with status ${response.status}.`
}

function extractUnexpectedSuccessMessage(path: string, response: Response, payload: string) {
  const normalized = normalizePayloadSnippet(payload)
  if (normalized.startsWith('<!doctype html') || normalized.startsWith('<html')) {
    return `Expected JSON from ${path}, but the server returned HTML. Check VITE_API_URL and make sure the API points to the backend, not the frontend dev server.`
  }

  return `Expected JSON from ${path}, but the server returned ${response.headers.get('content-type') || 'text'}: ${truncatePayload(normalized)}`
}

function normalizePayloadSnippet(value: string) {
  return value.replace(/\s+/g, ' ').trim()
}

function truncatePayload(value: string) {
  return value.length > 160 ? `${value.slice(0, 157)}...` : value
}
