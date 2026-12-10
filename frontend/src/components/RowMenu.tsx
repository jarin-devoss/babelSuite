import { useEffect, useRef, useState, type CSSProperties } from 'react'
import { FaEllipsisVertical } from 'react-icons/fa6'

export interface RowMenuItem {
  label: string
  danger?: boolean
  action: () => void
}

// The menu is drawn at a fixed place on the screen, not inside the row, so a
// table cell that hides what overflows it cannot cover the menu. It opens below
// the button, or above it when the window ends first.
function placeBy(trigger: HTMLElement, itemCount: number): CSSProperties {
  const gap = 4
  const rect = trigger.getBoundingClientRect()
  const right = window.innerWidth - rect.right
  const roughHeight = itemCount * 36 + 8
  if (rect.bottom + gap + roughHeight > window.innerHeight && rect.top > roughHeight) {
    return { right, bottom: window.innerHeight - rect.top + gap }
  }
  return { right, top: rect.bottom + gap }
}

export function RowMenu({ items }: { items: RowMenuItem[] }) {
  const [open, setOpen] = useState(false)
  const [confirming, setConfirming] = useState<string | null>(null)
  const [place, setPlace] = useState<CSSProperties>({})
  const ref = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    const handler = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) {
        setOpen(false)
        setConfirming(null)
      }
    }
    // A fixed menu does not move with its row, so it closes when the page does.
    const moved = () => {
      setOpen(false)
      setConfirming(null)
    }
    document.addEventListener('mousedown', handler)
    window.addEventListener('resize', moved)
    window.addEventListener('scroll', moved, true)
    return () => {
      document.removeEventListener('mousedown', handler)
      window.removeEventListener('resize', moved)
      window.removeEventListener('scroll', moved, true)
    }
  }, [open])

  return (
    <div className='row-menu' ref={ref} onClick={(e) => e.stopPropagation()}>
      <button
        type='button'
        className='row-menu__trigger'
        aria-label='Row actions'
        onClick={(e) => {
          e.stopPropagation()
          setPlace(placeBy(e.currentTarget, items.length))
          setOpen((v) => !v)
          setConfirming(null)
        }}
      >
        <FaEllipsisVertical />
      </button>
      {open && (
        <div className='row-menu__dropdown' style={place}>
          {items.map((item) => (
            confirming === item.label
              ? (
                <div key={item.label} className='row-menu__confirm'>
                  <span>Sure?</span>
                  <button type='button' onClick={() => { item.action(); setOpen(false); setConfirming(null) }}>Yes</button>
                  <button type='button' onClick={() => setConfirming(null)}>No</button>
                </div>
              )
              : (
                <button
                  key={item.label}
                  type='button'
                  className={`row-menu__item${item.danger ? ' row-menu__item--danger' : ''}`}
                  onClick={() => item.danger ? setConfirming(item.label) : (item.action(), setOpen(false))}
                >
                  {item.label}
                </button>
              )
          ))}
        </div>
      )}
    </div>
  )
}

export default RowMenu
