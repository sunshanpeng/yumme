import * as React from "react"
import { Check } from "lucide-react"

import { cn } from "../../lib/utils"

// 基于原生 checkbox（peer sr-only）构建设计系统样式，保留 100% 表单/读屏与测试选择器兼容。
const Checkbox = React.forwardRef<HTMLInputElement, React.ComponentProps<"input">>(
  ({ className, ...props }, ref) => (
    <span className={cn("relative inline-flex size-4 shrink-0 items-center justify-center align-middle", className)}>
      <input
        ref={ref}
        type="checkbox"
        className="peer absolute inset-0 z-10 m-0 size-full cursor-pointer opacity-0 disabled:cursor-not-allowed"
        {...props}
      />
      <span
        aria-hidden="true"
        className="pointer-events-none flex size-4 items-center justify-center rounded-[4px] border border-input bg-card text-primary-foreground shadow-xs transition-colors peer-hover:border-border-strong peer-focus-visible:border-ring peer-focus-visible:ring-2 peer-focus-visible:ring-ring/20 peer-checked:border-primary peer-checked:bg-primary peer-disabled:cursor-not-allowed peer-disabled:opacity-50 [&_svg]:opacity-0 peer-checked:[&_svg]:opacity-100"
      >
        <Check className="size-3 transition-opacity" strokeWidth={3} />
      </span>
    </span>
  )
)
Checkbox.displayName = "Checkbox"

export { Checkbox }
