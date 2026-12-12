import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import ChangePassword from './ChangePassword'
import { ApiError } from '../lib/api'

const mockNavigate = vi.fn()

vi.mock('react-router-dom', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-router-dom')>()
  return { ...actual, useNavigate: () => mockNavigate }
})

const mockChange = vi.fn()
const mockCurrent = vi.fn()
const mockSave = vi.fn()
const mockSession = vi.fn()

vi.mock('../lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../lib/api')>()
  return {
    ...actual,
    changePassword: (...args: Parameters<typeof actual.changePassword>) => mockChange(...args),
    currentSession: () => mockCurrent(),
    saveSession: (...args: unknown[]) => mockSave(...args),
    getSession: () => mockSession(),
  }
})

async function submit() {
  const user = userEvent.setup()
  render(<MemoryRouter><ChangePassword /></MemoryRouter>)
  await user.type(screen.getByLabelText('Current Password'), 'generated-one')
  await user.type(screen.getByLabelText('New Password'), 'A-better-passw0rd')
  await user.click(screen.getByRole('button', { name: 'Change Password' }))
}

describe('ChangePassword', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockSession.mockReturnValue({ passwordChangeRequired: true })
  })

  it('saves the new session and goes home', async () => {
    mockChange.mockResolvedValue(undefined)
    mockCurrent.mockResolvedValue({ user: { userId: 'u1' } })
    await submit()
    await waitFor(() => expect(mockNavigate).toHaveBeenCalledWith('/', { replace: true }))
    expect(mockChange).toHaveBeenCalledWith('generated-one', 'A-better-passw0rd')
    expect(mockSave).toHaveBeenCalledWith({ user: { userId: 'u1' } })
  })

  it('shows why a password was refused', async () => {
    mockChange.mockRejectedValue(new ApiError('Your current password is incorrect.', 400))
    await submit()
    expect(await screen.findByText('Your current password is incorrect.')).toBeInTheDocument()
    expect(mockSave).not.toHaveBeenCalled()
  })

  it('offers sign-out while the change is required, and a way back otherwise', () => {
    const { unmount } = render(<MemoryRouter><ChangePassword /></MemoryRouter>)
    expect(screen.getByRole('link', { name: 'Sign out' })).toBeInTheDocument()
    unmount()
    mockSession.mockReturnValue({ weakAdminPassword: true })
    render(<MemoryRouter><ChangePassword /></MemoryRouter>)
    expect(screen.getByRole('link', { name: 'Back' })).toBeInTheDocument()
  })
})
