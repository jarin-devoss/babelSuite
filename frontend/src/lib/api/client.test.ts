import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { encodeQueryString, buildApiPath, getSession, saveSession, clearSession, request, signOut } from './client'
import type { AuthResponse } from './types'

const fakeSession: AuthResponse = {
  token: 'tok123',
  user: {
    userId: 'u1',
    workspaceId: 'w1',
    username: 'alice',
    email: 'alice@example.com',
    fullName: 'Alice',
    isAdmin: false,
    createdAt: '2024-01-01T00:00:00Z',
  },
  workspace: {
    workspaceId: 'w1',
    slug: 'alice',
    name: "Alice's workspace",
    createdAt: '2024-01-01T00:00:00Z',
  },
  expiresAt: '2024-01-04T00:00:00Z',
}

describe('encodeQueryString', () => {
  it('returns empty string for empty params', () => {
    expect(encodeQueryString({})).toBe('')
  })

  it('encodes a single param', () => {
    expect(encodeQueryString({ foo: 'bar' })).toBe('foo=bar')
  })

  it('sorts params alphabetically', () => {
    expect(encodeQueryString({ z: '1', a: '2' })).toBe('a=2&z=1')
  })

  it('skips null, undefined, and empty-string values', () => {
    expect(encodeQueryString({ a: null, b: undefined, c: '', d: 'keep' })).toBe('d=keep')
  })

  it('encodes array values as repeated keys', () => {
    const result = encodeQueryString({ tags: ['x', 'y'] })
    expect(result).toBe('tags=x&tags=y')
  })

  it('URL-encodes special characters', () => {
    expect(encodeQueryString({ q: 'hello world' })).toBe('q=hello%20world')
  })
})

describe('buildApiPath', () => {
  it('returns path unchanged when no params given', () => {
    expect(buildApiPath('/api/v1/resource')).toBe('/api/v1/resource')
  })

  it('appends a query string when params are provided', () => {
    expect(buildApiPath('/api/v1/resource', { id: '42' })).toBe('/api/v1/resource?id=42')
  })

  it('uses & when path already contains ?', () => {
    expect(buildApiPath('/api/v1/resource?existing=1', { next: '2' })).toBe('/api/v1/resource?existing=1&next=2')
  })
})

describe('session management', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('getSession returns null when nothing is stored', () => {
    expect(getSession()).toBeNull()
  })

  it('saveSession persists and getSession retrieves the session', () => {
    saveSession(fakeSession)
    const retrieved = getSession()
    expect(retrieved).not.toBeNull()
    expect(retrieved?.user.email).toBe('alice@example.com')
  })

  it('never keeps the token in the page, even when it is handed one', () => {
    saveSession(fakeSession)

    const stored = window.localStorage.getItem('babelsuite.session') ?? ''
    expect(stored).not.toContain('tok123')
    expect(stored).not.toContain('token')
    expect(getSession()?.token).toBeUndefined()
  })

  it('keeps the limits a session carries, and only them', () => {
    saveSession({ ...fakeSession, passwordChangeRequired: true })
    expect(getSession()?.passwordChangeRequired).toBe(true)
    expect(getSession()?.weakAdminPassword).toBeUndefined()

    saveSession({ ...fakeSession, weakAdminPassword: true })
    expect(getSession()?.weakAdminPassword).toBe(true)
    expect(getSession()?.passwordChangeRequired).toBeUndefined()

    saveSession(fakeSession)
    expect(getSession()?.passwordChangeRequired).toBeUndefined()
    expect(getSession()?.weakAdminPassword).toBeUndefined()
  })

  it('drops a session an older version kept with its token', () => {
    window.localStorage.setItem('babelsuite.session', JSON.stringify(fakeSession))

    expect(getSession()).toBeNull()
    expect(window.localStorage.getItem('babelsuite.session')).toBeNull()
  })

  it('clearSession removes the stored session', () => {
    saveSession(fakeSession)
    clearSession()
    expect(getSession()).toBeNull()
  })
})

describe('request: the CSRF cookie of a first visit', () => {
  const calls: Array<{ url: string; token: string | null }> = []

  beforeEach(() => {
    calls.length = 0
    clearSession()
    document.cookie = 'csrf_token=; Max-Age=0; path=/'
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({ url, token: new Headers(init?.headers).get('X-CSRF-Token') })
      if (url.endsWith('/api/v1/auth/config')) {
        document.cookie = 'csrf_token=abc; path=/'
      }
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
    }))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    document.cookie = 'csrf_token=; Max-Age=0; path=/'
  })

  it('reads first when a write has no cookie, and sends the token it got', async () => {
    await request('/api/v1/auth/forgot-password', { method: 'POST', body: '{}' })

    expect(calls.map((call) => call.url.replace(/^.*\/api/, '/api'))).toEqual([
      '/api/v1/auth/config',
      '/api/v1/auth/forgot-password',
    ])
    expect(calls[1].token).toBe('abc')
  })

  it('does not read first when the cookie is there', async () => {
    document.cookie = 'csrf_token=already; path=/'

    await request('/api/v1/auth/forgot-password', { method: 'POST', body: '{}' })

    expect(calls).toHaveLength(1)
    expect(calls[0].token).toBe('already')
  })

  it('sends no bearer token, and asks for a cookie session', async () => {
    document.cookie = 'csrf_token=already; path=/'
    const headers: Headers[] = []
    vi.stubGlobal('fetch', vi.fn(async (_url: string, init?: RequestInit) => {
      headers.push(new Headers(init?.headers))
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
    }))
    saveSession(fakeSession)

    await request('/api/v1/executions', { method: 'POST', body: '{}' })

    expect(headers).toHaveLength(1)
    expect(headers[0].get('Authorization')).toBeNull()
    expect(headers[0].get('X-BabelSuite-Session')).toBe('cookie')
    expect(headers[0].get('X-CSRF-Token')).toBe('already')
  })
})

describe('signOut', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    document.cookie = 'csrf_token=; Max-Age=0; path=/'
  })

  it('asks the server to end the session, which clears the cookie, and then forgets it here', async () => {
    document.cookie = 'csrf_token=abc; path=/'
    const sent: Array<{ url: string; method?: string; csrf: string | null }> = []
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      sent.push({ url, method: init?.method, csrf: new Headers(init?.headers).get('X-CSRF-Token') })
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
    }))
    saveSession(fakeSession)

    await signOut()

    expect(sent).toHaveLength(1)
    expect(sent[0].url).toMatch(/\/api\/v1\/auth\/sign-out$/)
    expect(sent[0].method).toBe('POST')
    expect(sent[0].csrf).toBe('abc')
    expect(getSession()).toBeNull()
  })

  it('forgets the session here even when the server cannot be reached', async () => {
    document.cookie = 'csrf_token=abc; path=/'
    vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('network down') }))
    saveSession(fakeSession)

    await signOut()

    expect(getSession()).toBeNull()
  })
})
