import { useRef } from 'react'
import type { RuntimeStatus } from '../../lib/suites'

export interface Box {
  x: number
  y: number
  w: number
  h: number
}

const MAX_W = 180
const MAX_H = 240

const STATUS_FILL: Record<RuntimeStatus | 'pending', string> = {
  pending: '#2b4a61',
  running: '#0DADEA',
  healthy: '#18BE94',
  failed: '#E96D76',
  skipped: '#7c8b98',
}

/**
 * The whole graph in a corner, with a rectangle around what the viewport shows.
 * A press or drag moves the view there. It is a pointer shortcut only: the arrow
 * keys already pan, so it is hidden from assistive technology.
 */
export function DagMiniMap({
  width,
  height,
  steps,
  view,
  onMoveTo,
}: {
  width: number
  height: number
  steps: Array<Box & { id: string; status: RuntimeStatus | 'pending' }>
  /** The visible part of the canvas, in canvas units. */
  view: Box
  /** Centre the view on a point of the canvas. */
  onMoveTo: (x: number, y: number) => void
}) {
  const draggingRef = useRef(false)
  const scale = Math.min(MAX_W / width, MAX_H / height)

  const move = (event: React.PointerEvent<SVGSVGElement>) => {
    const rect = event.currentTarget.getBoundingClientRect()
    onMoveTo((event.clientX - rect.left) / scale, (event.clientY - rect.top) / scale)
  }

  return (
    <svg
      className='dag-minimap'
      data-testid='dag-minimap'
      aria-hidden='true'
      width={width * scale}
      height={height * scale}
      viewBox={`0 0 ${width} ${height}`}
      onPointerDown={(event) => {
        if (event.button !== 0) return
        draggingRef.current = true
        event.currentTarget.setPointerCapture?.(event.pointerId)
        move(event)
      }}
      onPointerMove={(event) => { if (draggingRef.current) move(event) }}
      onPointerUp={() => { draggingRef.current = false }}
      onPointerCancel={() => { draggingRef.current = false }}
    >
      {steps.map((step) => (
        <rect key={step.id} x={step.x} y={step.y} width={step.w} height={step.h} fill={STATUS_FILL[step.status]} />
      ))}
      <rect className='dag-minimap__view' x={view.x} y={view.y} width={view.w} height={view.h} />
    </svg>
  )
}
