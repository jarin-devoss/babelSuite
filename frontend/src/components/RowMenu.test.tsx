import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { RowMenu } from './RowMenu'

async function openMenu(action = vi.fn()) {
  const user = userEvent.setup()
  const { container } = render(<RowMenu items={[{ label: 'Delete', danger: true, action }]} />)
  await user.click(screen.getByRole('button', { name: 'Row actions' }))
  const menu = container.querySelector<HTMLElement>('.row-menu__dropdown')
  return { user, container, menu, action }
}

describe('RowMenu', () => {
  it('places the menu on the screen from its button, so a table cell cannot clip it', async () => {
    const { menu } = await openMenu()

    expect(menu).not.toBeNull()
    expect(menu!.style.top).not.toBe('')
    expect(menu!.style.right).not.toBe('')
  })

  it('asks before a dangerous item runs', async () => {
    const { user, action } = await openMenu()

    await user.click(screen.getByRole('button', { name: 'Delete' }))
    expect(action).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Yes' }))
    expect(action).toHaveBeenCalledOnce()
  })

  it('closes when the page scrolls, as the menu would not follow its row', async () => {
    const { container } = await openMenu()

    fireEvent.scroll(window)

    expect(container.querySelector('.row-menu__dropdown')).toBeNull()
  })
})
