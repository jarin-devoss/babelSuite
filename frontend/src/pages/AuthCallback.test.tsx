import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import AuthCallback from './AuthCallback'

const { mockNavigate, mockExchangeSsoCode, mockSaveSession } = vi.hoisted(() => ({
  mockNavigate: vi.fn(),
  mockExchangeSsoCode: vi.fn(),
  mockSaveSession: vi.fn(),
}))

vi.mock('react-router-dom', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-router-dom')>()
  return { ...actual, useNavigate: () => mockNavigate }
})

vi.mock('../lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../lib/api')>()
  return {
    ...actual,
    exchangeSsoCode: mockExchangeSsoCode,
    saveSession: mockSaveSession,
  }
})

vi.mock('../lib/telemetry', () => ({
  authEventCounter: { add: vi.fn() },
  setUserContext: vi.fn(),
  recordUnhandledError: vi.fn(),
}))

function renderCallback(search = '') {
  return render(
    <MemoryRouter initialEntries={[{ pathname: '/auth/callback', search }]}>
      <AuthCallback />
    </MemoryRouter>
  )
}

describe('AuthCallback', () => {
  beforeEach(() => {
    mockNavigate.mockReset()
    mockExchangeSsoCode.mockReset()
    mockSaveSession.mockReset()
  })

  it('shows completing SSO message initially', () => {
    mockExchangeSsoCode.mockReturnValue(new Promise(() => {}))
    renderCallback('?code=abc')
    expect(screen.getByText(/completing single sign-on/i)).toBeInTheDocument()
  })

  it('shows error when error param is present', async () => {
    renderCallback('?error=Access+denied')
    await waitFor(() => {
      expect(screen.getByText('Access denied')).toBeInTheDocument()
    })
  })

  it('shows error when no code in params', async () => {
    renderCallback('?foo=bar')
    await waitFor(() => {
      expect(screen.getByText(/did not include a sign-in code/i)).toBeInTheDocument()
    })
  })

  it('navigates to / on successful code exchange', async () => {
    mockExchangeSsoCode.mockResolvedValue({
      user: { userId: 'u1', workspaceId: 'w1', isAdmin: false },
    })
    renderCallback('?code=valid-code')
    await waitFor(() => {
      expect(mockNavigate).toHaveBeenCalledWith('/', { replace: true })
    })
    expect(mockExchangeSsoCode).toHaveBeenCalledWith('valid-code')
  })

  it('navigates to return_url when provided', async () => {
    mockExchangeSsoCode.mockResolvedValue({
      user: { userId: 'u1', workspaceId: 'w1', isAdmin: false },
    })
    renderCallback('?code=t&return_url=%2Fcatalog')
    await waitFor(() => {
      expect(mockNavigate).toHaveBeenCalledWith('/catalog', { replace: true })
    })
  })

  it('shows error when the code exchange throws', async () => {
    mockExchangeSsoCode.mockRejectedValue(new Error('network failure'))
    renderCallback('?code=bad')
    await waitFor(() => {
      expect(screen.getByText(/could not finish signing you in/i)).toBeInTheDocument()
    })
  })
})
