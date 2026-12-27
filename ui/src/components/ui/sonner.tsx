import {
  CircleCheckIcon,
  InfoIcon,
  Loader2Icon,
  OctagonXIcon,
  TriangleAlertIcon,
} from "lucide-react"
import { Toaster as Sonner, type ToasterProps } from "sonner"

// The theme comes from the caller (Layout's useTheme) rather than next-themes,
// which this app does not use.
const Toaster = ({ theme = "system", ...props }: ToasterProps) => {
  return (
    <Sonner
      theme={theme}
      className="toaster group"
      icons={{
        success: <CircleCheckIcon className="size-4 text-success" />,
        info: <InfoIcon className="size-4 text-info" />,
        warning: <TriangleAlertIcon className="size-4 text-warning" />,
        error: <OctagonXIcon className="size-4 text-destructive" />,
        loading: <Loader2Icon className="size-4 animate-spin" />,
      }}
      // A plain sheet: the state is told by the icon, not by painting the box.
      toastOptions={{
        classNames: {
          toast: "!w-fit !max-w-full !gap-2.5 !px-3.5 !py-2.5 !shadow-md sm:!ml-auto max-sm:!w-full focus-visible:!outline-2 focus-visible:!outline-offset-2 focus-visible:!outline-solid focus-visible:!outline-ring",
          title: "!text-sm !font-medium",
          description: "!text-[13px] !text-muted-foreground",
          actionButton: "!h-7 !rounded-md !border !border-input !bg-transparent !px-2.5 !text-[13px] !font-medium !text-foreground hover:!bg-accent",
        },
      }}
      style={
        {
          "--normal-bg": "var(--popover)",
          "--normal-text": "var(--popover-foreground)",
          "--normal-border": "var(--border)",
          "--border-radius": "var(--radius)",
        } as React.CSSProperties
      }
      {...props}
    />
  )
}

export { Toaster }
