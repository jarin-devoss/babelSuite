import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { encodeQueryString, buildApiPath, getSession, saveSession, clearSession, request } from './client'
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
    expect(retrieved?.token).toBe('tok123')
    expect(retrieved?.user.email).toBe('alice@example.com')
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

  it('does not read first for a signed-in write', async () => {
    saveSession(fakeSession)

    await request('/api/v1/executions', { method: 'POST', body: '{}' })

    expect(calls).toHaveLength(1)
  })
})
