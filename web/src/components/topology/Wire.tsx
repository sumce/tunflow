import { BaseEdge, type EdgeProps, type Edge, Position, getSmoothStepPath } from '@xyflow/react'
import type { Point } from '../../lib/policy'
import { autoPath, pathThrough, type Obstacle } from './editing'

type WireData = {
  obstacles?: Obstacle[]
  points: Point[]
  move: (index: number, x: number, y: number) => void
  stop: () => void
  insert?: () => void
}
export function Wire(props: EdgeProps<Edge<WireData>>) {
  const {
    sourceX: x,
    sourceY: y,
    targetX,
    targetY,
    sourcePosition,
    targetPosition,
    style,
    markerEnd,
    data,
    selected,
  } = props
  const points = data?.points ?? []
  const a = { x, y },
    b = { x: targetX, y: targetY }
  const route =
    !points.length && sourcePosition === Position.Right && targetPosition === Position.Left
      ? autoPath(a, b, props.source, props.target, data?.obstacles ?? [])
      : undefined
  const path = points.length
    ? pathThrough(a, b, points)
    : (route?.path ?? getSmoothStepPath({ ...props, borderRadius: 0 })[0])
  const plus = route?.center ?? { x: (x + targetX) / 2, y: (y + targetY) / 2 }
  return (
    <>
      <BaseEdge path={path} markerEnd={markerEnd} style={style} interactionWidth={20} />
      {points.map((p, i) => (
        <circle
          key={i}
          className="tf-bend nodrag nopan"
          cx={p.x}
          cy={p.y}
          r={selected ? 7 : 5}
          onPointerDown={(e) => {
            e.stopPropagation()
            e.currentTarget.setPointerCapture(e.pointerId)
          }}
          onPointerMove={(e) => {
            if (e.currentTarget.hasPointerCapture(e.pointerId)) data?.move(i, e.clientX, e.clientY)
          }}
          onLostPointerCapture={() => data?.stop()}
        />
      ))}
      {selected && data?.insert && (
        <g
          className="tf-insert nopan"
          transform={'translate(' + plus.x + ' ' + plus.y + ')'}
          onClick={(e) => {
            e.stopPropagation()
            data.insert?.()
          }}
        >
          <circle r="12" />
          <path d="M-5 0 H5 M0 -5 V5" />
        </g>
      )}
    </>
  )
}
