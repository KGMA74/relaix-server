import { Code2, Hash, History, Inbox, LayoutDashboard, LogOut, Menu, Moon, Search, Send, Smartphone, Sun, Workflow, type LucideIcon } from "lucide-react";
import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { NavLink, Outlet, useLocation, useNavigate } from "react-router-dom";
import { api } from "@/api/client";
import { useAuth } from "@/auth";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SIDEBAR_COOKIE_NAME,
  SidebarProvider,
  SidebarRail,
  SidebarTrigger,
  useSidebar,
} from "@/components/ui/sidebar";
import { Toaster } from "@/components/ui/sonner";
import { useTheme } from "@/hooks/use-theme";
import { useLive, useLiveEvent } from "@/lib/live";
import { cn } from "@/lib/utils";
import { toast } from "sonner";
import { CommandPalette } from "./CommandPalette";

// The shortcut as the keyboard shows it.
const isMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

export interface NavItem {
  to: string;
  label: string;
  icon: LucideIcon;
  end?: boolean;
}

export interface NavGroup {
  label: string;
  items: NavItem[];
}

const groups: NavGroup[] = [
  {
    label: "Messages",
    items: [
      { to: "/", label: "Vue d'ensemble", icon: LayoutDashboard, end: true },
      { to: "/send", label: "Envoyer", icon: Send },
      { to: "/history", label: "Historique", icon: History },
      { to: "/inbox", label: "Reçus", icon: Inbox },
      { to: "/ussd", label: "USSD", icon: Hash },
    ],
  },
  {
    label: "Flotte",
    items: [
      { to: "/devices", label: "Appareils", icon: Smartphone },
      { to: "/automations", label: "Automatisations", icon: Workflow },
      { to: "/integration", label: "Intégration", icon: Code2 },
    ],
  },
];

function isActive(pathname: string, item: NavItem) {
  return item.end ? pathname === item.to : pathname === item.to || pathname.startsWith(item.to + "/");
}

/**
 * The sidebar writes its open state to this cookie on every toggle but never
 * reads it back; without this, a collapsed sidebar reopens on each reload.
 */
function readSidebarOpen(): boolean {
  return !document.cookie.split("; ").includes(`${SIDEBAR_COOKIE_NAME}=false`);
}

/**
 * "2 hors ligne" beside Appareils: enabled phones that are not connected. It
 * shares the devices query with the pages, so it costs no request of its own.
 */
function useOfflineBadge(): string | undefined {
  const devices = useQuery({ queryKey: ["devices"], queryFn: api.listDevices, staleTime: 30_000 });
  const n = devices.data?.devices.filter((d) => d.enabled && !d.connected).length ?? 0;
  return n > 0 ? `${n} hors ligne` : undefined;
}

function Nav({ groups }: { groups: NavGroup[] }) {
  const { pathname } = useLocation();
  const { isMobile, setOpenMobile } = useSidebar();
  const offline = useOfflineBadge();

  return (
    <>
      {groups.map((group) => (
        <SidebarGroup key={group.label}>
          <SidebarGroupLabel className="text-section text-sidebar-foreground/80">{group.label}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              {group.items.map((item) => (
                <SidebarMenuItem key={item.to}>
                  <SidebarMenuButton
                    asChild
                    isActive={isActive(pathname, item)}
                    tooltip={item.label}
                    className="h-9 rounded-md data-[active=true]:font-medium"
                  >
                    <NavLink to={item.to} end={item.end} onClick={() => isMobile && setOpenMobile(false)}>
                      <item.icon aria-hidden />
                      <span>{item.label}</span>
                      {item.to === "/devices" && offline && (
                        <span className="ml-auto inline-flex shrink-0 items-center gap-1 rounded-full bg-danger-soft px-2 text-xs leading-5 font-medium text-destructive group-data-[collapsible=icon]:hidden">
                          {offline}
                        </span>
                      )}
                    </NavLink>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      ))}
    </>
  );
}

/**
 * On a phone, the four pages used most sit under the thumb; "Menu" opens the
 * sidebar for the rest.
 */
function MobileTabs({ groups }: { groups: NavGroup[] }) {
  const { pathname } = useLocation();
  const { setOpenMobile } = useSidebar();
  const all = groups.flatMap((g) => g.items);
  const tabs = ["/", "/send", "/history", "/devices"].map((to) => all.find((i) => i.to === to)).filter((i): i is NavItem => !!i);
  const short: Record<string, string> = { "/": "Vue", "/send": "Envoyer", "/history": "Historique", "/devices": "Appareils" };
  const inTabs = tabs.some((t) => isActive(pathname, t));
  const tab = (active: boolean) =>
    cn(
      "flex h-14 flex-col items-center justify-center gap-1 text-[11px] font-medium transition-colors",
      active ? "text-primary [&_svg]:stroke-[2.25]" : "text-muted-foreground",
    );
  return (
    <nav aria-label="Navigation" className="grid shrink-0 grid-cols-5 border-t bg-background pb-[env(safe-area-inset-bottom)] md:hidden">
      {tabs.map((t) => (
        <NavLink key={t.to} to={t.to} end={t.end} className={tab(isActive(pathname, t))}>
          <t.icon className="size-[18px]" aria-hidden />
          {short[t.to]}
        </NavLink>
      ))}
      <button type="button" onClick={() => setOpenMobile(true)} className={tab(!inTabs)}>
        <Menu className="size-[18px]" aria-hidden />
        Menu
      </button>
    </nav>
  );
}

/**
 * Said only when the live feed is cut: while it works, pages update by
 * themselves and there is nothing to say. Cut, they fall back to refreshing
 * every few seconds, and the operator should know changes may lag.
 */
function LiveIndicator() {
  const { status } = useLive();
  if (status !== "offline") return null;
  return (
    <span
      title="Flux d'événements coupé : actualisation périodique en attendant de le rétablir."
      className="hidden h-7 items-center gap-2 px-1 text-xs font-medium text-warning sm:inline-flex"
    >
      <span aria-hidden className="size-[7px] rounded-full bg-warning" />
      Temps réel coupé
    </span>
  );
}

/** Announces the fleet changes an operator should notice even on another page. */
function LiveToasts() {
  const navigate = useNavigate();
  useLiveEvent((e) => {
    if (e.type === "device.enrolled") {
      toast.success(e.reenrolled ? "Téléphone réenrôlé" : "Nouveau téléphone dans la flotte", {
        description: e.reenrolled ? "Il a repris sa fiche et son historique." : undefined,
      });
    } else if (e.type === "device.removed") {
      toast("Un téléphone a quitté la flotte");
    } else if (e.type === "job.updated" && e.status === "failed") {
      // One at a time: a failing campaign must not bury the page. Longer than
      // a success, since there is something to do about it.
      toast.error("Un envoi a échoué", {
        id: "job-failed",
        duration: 10_000,
        action: { label: "Voir", onClick: () => navigate("/history?status=failed") },
      });
    }
  });
  return null;
}

function ThemeToggle({ theme, toggle }: { theme: "light" | "dark"; toggle: () => void }) {
  return (
    <Button
      variant="outline"
      size="icon-sm"
      onClick={toggle}
      aria-label={theme === "dark" ? "Passer au thème clair" : "Passer au thème sombre"}
      title={theme === "dark" ? "Thème clair" : "Thème sombre"}
    >
      {theme === "dark" ? <Sun aria-hidden /> : <Moon aria-hidden />}
    </Button>
  );
}

/**
 * What an app embedding these pages may change: its name, extra sections of
 * navigation after the gateway's own, and what sits above "Se déconnecter".
 */
export interface LayoutProps {
  brand?: { name: string; tagline?: string };
  extraGroups?: NavGroup[];
  footer?: ReactNode;
  /** Who is signed in, in the sidebar's foot. Omitted: the operator, by API key. */
  user?: { name: string; role?: string; picture?: string };
}

/**
 * The person's picture, or their initial. The initial also stands in when the
 * picture cannot be loaded, so a broken address never shows a broken image.
 */
function Avatar({ name, picture }: { name: string; picture?: string }) {
  // The address that failed, not a flag: a new picture gets its own try.
  const [failed, setFailed] = useState<string>();
  return (
    <span
      aria-hidden
      className="inline-flex size-8 shrink-0 items-center justify-center overflow-hidden rounded-full bg-sidebar-accent text-[13px] font-medium text-sidebar-accent-foreground group-data-[collapsible=icon]:hidden"
    >
      {picture && picture !== failed ? (
        <img src={picture} alt="" referrerPolicy="no-referrer" className="size-full object-cover" onError={() => setFailed(picture)} />
      ) : (
        name.charAt(0).toUpperCase()
      )}
    </span>
  );
}

export function Layout({ brand, extraGroups = [], footer, user }: LayoutProps = {}) {
  const { signOut } = useAuth();
  const [theme, toggleTheme] = useTheme();
  const { pathname } = useLocation();
  const allGroups = [...groups, ...extraGroups];
  const currentGroup = allGroups.find((g) => g.items.some((i) => isActive(pathname, i)));
  const current = currentGroup?.items.find((i) => isActive(pathname, i));
  const name = brand?.name ?? "Relaix";
  const [searching, setSearching] = useState(false);

  return (
    // Bounded to the viewport so only the content column scrolls, never the sidebar with it.
    <SidebarProvider defaultOpen={readSidebarOpen()} className="h-svh overflow-hidden">
      <Sidebar collapsible="icon">
        <SidebarHeader>
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton size="lg" asChild tooltip={name}>
                <NavLink to="/">
                  {/* A relay: two stations and the hop between them. */}
                  <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-md bg-sidebar-primary text-sidebar-primary-foreground" aria-hidden>
                    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="square">
                      <path d="M4 18V9M20 18V6M4 9l8 5 8-8" />
                    </svg>
                  </span>
                  <div className="grid flex-1 text-left leading-tight">
                    <span className="truncate font-display text-[17px] font-semibold text-sidebar-accent-foreground">{name}</span>
                    <span className="truncate text-xs text-sidebar-foreground">{brand?.tagline ?? "Passerelle SMS"}</span>
                  </div>
                </NavLink>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarHeader>

        <SidebarContent>
          <div className="px-2 pt-1 group-data-[collapsible=icon]:hidden">
            <button
              type="button"
              onClick={() => setSearching(true)}
              className="flex h-8 w-full items-center gap-2 rounded-md border border-sidebar-border bg-sidebar-accent/50 px-2.5 text-[13px] text-sidebar-foreground transition-colors hover:text-sidebar-accent-foreground"
            >
              <Search className="size-[15px]" aria-hidden />
              Rechercher…
              <kbd className="ml-auto font-mono text-[11px]">{isMac ? "⌘K" : "Ctrl K"}</kbd>
            </button>
          </div>
          <Nav groups={allGroups} />
        </SidebarContent>

        <SidebarFooter>
          {footer}
          {/* Who is signed in, and the way out. Folded, only the way out. */}
          <div className="-mx-2 -mb-2 flex items-center gap-2.5 border-t border-sidebar-border px-4 py-3 group-data-[collapsible=icon]:mx-0 group-data-[collapsible=icon]:mb-0 group-data-[collapsible=icon]:border-0 group-data-[collapsible=icon]:p-0">
            <Avatar name={user?.name || "O"} picture={user?.picture} />
            <span className="flex min-w-0 flex-1 flex-col group-data-[collapsible=icon]:hidden">
              <span className="truncate text-[13px] font-medium text-sidebar-accent-foreground" title={user?.name}>
                {user?.name ?? "Opérateur"}
              </span>
              <span className="truncate text-xs text-sidebar-foreground">{user?.role ?? "Clé API"}</span>
            </span>
            <Button variant="ghost" size="icon-sm" className="hover:bg-sidebar-accent hover:text-sidebar-accent-foreground dark:hover:bg-sidebar-accent" onClick={signOut} aria-label="Se déconnecter" title="Se déconnecter">
              <LogOut aria-hidden />
            </Button>
          </div>
        </SidebarFooter>
        <SidebarRail />
      </Sidebar>

      <SidebarInset className="min-h-0 overflow-hidden">
        <header className="flex h-12 shrink-0 items-center gap-2 border-b bg-background px-4">
          {/* On a phone the tab bar's "Menu" opens the same drawer: one way in is enough. */}
          <SidebarTrigger className="-ml-1 hidden md:inline-flex" title="Réduire / déplier (Ctrl+B)" />
          <Separator orientation="vertical" className="mr-1 hidden data-[orientation=vertical]:h-4 md:block" />
          <nav aria-label="Fil d'Ariane" className="flex min-w-0 items-center gap-2 text-[13px]">
            {currentGroup && (
              <>
                <span className="hidden text-muted-foreground sm:inline">{currentGroup.label}</span>
                <span className="hidden text-muted-foreground/70 sm:inline" aria-hidden>
                  /
                </span>
              </>
            )}
            <span className="truncate font-medium">{current?.label ?? name}</span>
          </nav>
          <div className="ml-auto flex items-center gap-2">
            <LiveIndicator />
            <Button variant="ghost" size="icon-sm" className="md:hidden" onClick={() => setSearching(true)} aria-label="Rechercher">
              <Search aria-hidden />
            </Button>
            <ThemeToggle theme={theme} toggle={toggleTheme} />
          </div>
        </header>
        {/* min-w-0: without it a flex child never shrinks below its content, and
            the whole page scrolls sideways instead of just the wide table. */}
        <div key={pathname} className="animate-page-enter min-h-0 w-full min-w-0 flex-1 overflow-y-auto">
          <div className="mx-auto max-w-[1200px] px-4 pt-7 pb-14 md:px-8">
            <Outlet />
          </div>
        </div>
        <MobileTabs groups={allGroups} />
      </SidebarInset>
      <LiveToasts />
      <CommandPalette groups={allGroups} open={searching} onOpenChange={setSearching} />
      {/* Over the top bar, clear of the page's own buttons and of the pagers. */}
      <Toaster theme={theme} position="top-right" offset={{ top: 8, right: 16 }} mobileOffset={{ top: 8, left: 12, right: 12 }} />
    </SidebarProvider>
  );
}

