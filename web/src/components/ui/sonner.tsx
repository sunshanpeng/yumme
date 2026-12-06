import { Toaster as Sonner, type ToasterProps } from "sonner"

export function Toaster(props: ToasterProps) {
  return (
    <Sonner
      theme="light"
      position="top-right"
      closeButton
      toastOptions={{
        classNames: {
          toast: "group rounded-lg border bg-card text-foreground shadow-md text-sm",
          description: "text-xs text-muted-foreground",
          actionButton: "bg-primary text-primary-foreground",
          cancelButton: "bg-muted text-muted-foreground",
          success: "border-success-border bg-success-surface text-success",
          error: "border-danger-border bg-danger-surface text-destructive",
          warning: "border-warning-border bg-warning-surface text-warning",
          info: "border-info-border bg-info-surface text-info",
        },
      }}
      {...props}
    />
  )
}
