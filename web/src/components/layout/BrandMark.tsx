import { cn } from '../../lib/cn'

/** TunFlow mark: a three-node path on a cyan-to-indigo tile. */
export function BrandMark({ className }: { className?: string }) {
  return (
    <span
      className={cn(
        'relative flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-gradient-to-br from-cyan-400 to-indigo-500 text-slate-950 shadow-[0_10px_30px_-10px_rgba(34,211,238,0.7)]',
        className,
      )}
      aria-hidden="true"
    >
      <svg viewBox="0 0 24 24" fill="none" className="h-[55%] w-[55%]">
        <path
          d="M5.5 17.5 12 6l6.5 11.5"
          stroke="currentColor"
          strokeWidth="2.2"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
        <circle cx="5.5" cy="17.5" r="1.9" fill="currentColor" />
        <circle cx="12" cy="6" r="1.9" fill="currentColor" />
        <circle cx="18.5" cy="17.5" r="1.9" fill="currentColor" />
      </svg>
    </span>
  )
}
