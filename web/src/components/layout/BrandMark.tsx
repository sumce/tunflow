import { cn } from '../../lib/cn'
import logo from '../../../../docs/assets/TunFlow.svg'

export function BrandMark({ className }: { className?: string }) {
  return <img src={logo} alt="" className={cn('h-9 w-9 shrink-0', className)} />
}
