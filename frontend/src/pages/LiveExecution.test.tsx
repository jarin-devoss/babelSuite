import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import LiveExecution from './LiveExecution'

const { mockNavigate, mockGetSession, mockUseExecutionStream } = vi.hoisted(() => ({
  mockNavigate: vi.fn(),
  mockGetSession: vi.fn(),
  mockUseExecutionStream: vi.fn(),
}))

vi.mock('react-router-dom', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-router-dom')>()
  return { ...actual, useNavigate: () => mockNavigate }
})

vi.mock('../lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../lib/api')>()
  return {
    ...actual,
    getSession: mockGetSession,
    createExecution: vi.fn(),
    clearSession: vi.fn(),
  }
})

vi.mock('../hooks/useExecutionStream', () => ({
  useExecutionStream: () => mockUseExecutionStream(),
}))

vi.mock('../lib/telemetry', () => ({ recordUnhandledError: vi.fn() }))

// The log draws only the lines in view, and jsdom has no view: draw them all.
vi.mock('@tanstack/react-virtual', () => ({
  useVirtualizer: ({ count }: { count: number }) => ({
    getTotalSize: () => count * 24,
    getVirtualItems: () => Array.from({ length: count }, (_, index) => ({ key: index, index, start: index * 24 })),
    measureElement: () => {},
    scrollToIndex: () => {},
  }),
}))

const defaultStream = {
  execution: null,
  logs: [],
  loading: true,
  error: '',
  paused: false,
  setPaused: vi.fn(),
  refresh: vi.fn(),
  executionStreamState: 'connecting' as const,
  logStreamState: 'connecting' as const,
}

function renderLiveExecution() {
  mockGetSession.mockReturnValue({ token: 't', user: { userId: 'u1', workspaceId: 'w1', isAdmin: false } })
  return render(
    <MemoryRouter initialEntries={['/executions/exec-1']}>
      <LiveExecution />
    </MemoryRouter>
  )
}

describe('LiveExecution', () => {
  beforeEach(() => {
    mockNavigate.mockReset()
    mockUseExecutionStream.mockReturnValue(defaultStream)
  })

  it('renders loading heading when execution is null', () => {
    renderLiveExecution()
    expect(screen.getByRole('heading', { name: /loading execution/i })).toBeInTheDocument()
  })

  it('shows connecting to stream message while loading', () => {
    renderLiveExecution()
    expect(screen.getByText(/connecting to execution stream/i)).toBeInTheDocument()
  })

  it('shows error text when stream has error', () => {
    mockUseExecutionStream.mockReturnValue({
      ...defaultStream,
      loading: false,
      error: 'Execution not found',
    })
    renderLiveExecution()
    expect(screen.getByText('Execution not found')).toBeInTheDocument()
  })

  it('gives the full step name on hover where the log and the step list cut it off', () => {
    const name = 'payment-suite/pre-hook/legacy-ledger-db'
    mockUseExecutionStream.mockReturnValue({
      ...defaultStream,
      loading: false,
      execution: {
        id: 'exec-1',
        status: 'Healthy',
        profile: 'local.yaml',
        backend: 'Local Docker',
        trigger: 'Manual',
        startedAt: '2026-01-01T00:00:00Z',
        events: [],
        artifacts: [],
        suite: {
          id: 'composite',
          title: 'Composite',
          repository: 'localhost:5000/composite',
          topology: [{ id: name, name, kind: 'service', level: 0, dependsOn: [] }],
        },
      },
      logs: [{ source: name, text: 'ready', kind: 'system', level: 'info', timestamp: '' }],
    })
    renderLiveExecution()

    expect(screen.getByText(`[${name}]`)).toHaveAttribute('title', name)
    expect(screen.getByTestId('exec-node')).toHaveAttribute('title', name)
  })
})
