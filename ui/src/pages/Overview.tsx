import { useQuery } from "@tanstack/react-query";
import { BatteryCharging, BatteryLow, BatteryMedium, Inbox, Plus, Smartphone } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { api } from "../api/client";
import type { Activity, Device, Stats } from "../api/types";
import { ActivityChart } from "../components/ActivityChart";
import { Flights, QueueSlips, RollingFigure, useArrivals, useTraffic, type Flight } from "../components/RelayFlow";
import { CardHeader, Empty, ErrorNote, PageHeader, SignalBars, StatusBadge } from "../components/common";
import { formatRelative } from "../lib/format";
import { batteryLow, blockerOf } from "../lib/readiness";
import { usePollInterval } from "@/lib/live";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";

const WINDOWS = [
  { value: "1h", label: "1\u00a0h", during: "la dernière heure", previous: "l'heure d'avant" },
  { value: "24h", label: "24 h", during: "les dernières 24\u00a0h", previous: "la veille" },
  { value: "168h", label: "7 j", during: "les 7 derniers jours", previous: "la semaine d'avant" },
  { value: "720h", label: "30 j", during: "les 30 derniers jours", previous: "les 30 jours d'avant" },
] as const;

const REFRESH_MS = 10_000;

/**
 * The page answers one question first: can messages leave right now? Its title
 * is that answer, and the relay board under it shows why — the queue, the
 * phones, what came out — in the order a message goes through them.
 */
export function OverviewPage() {
  const [window, setWindow] = useState<string>("24h");
  const poll = usePollInterval(REFRESH_MS);
  const stats = useQuery({ queryKey: ["stats", window], queryFn: () => api.stats(window), refetchInterval: poll });
  const activity = useQuery({ queryKey: ["stats", "activity", window], queryFn: () => api.activity(window), refetchInterval: poll });
  const recent = useQuery({ queryKey: ["jobs", "recent"], queryFn: () => api.listJobs({ limit: 6 }), refetchInterval: poll });
  const devices = useQuery({ queryKey: ["devices"], queryFn: api.listDevices, refetchInterval: poll });

  const arrived = useArrivals(recent.data?.jobs.map((j) => j.jobId));

  const s = stats.data;
  const a = activity.data;
  const period = WINDOWS.find((w) => w.value === window) ?? WINDOWS[1];
  const queued = s ? s.jobs.pending + s.jobs.assigned : 0;
  const state = s && devices.data ? fleetState(devices.data.devices, queued) : undefined;

  const error = stats.error ?? activity.error ?? devices.error;
  // Nothing came back at all: say so, rather than leave blocks loading for ever.
  const down = !!error && !s && !a && !devices.data;

  return (
    <>
      <PageHeader
        title={state ? state.title : error ? "Vue d'ensemble" : <Skeleton className="h-9 w-72 max-w-full" />}
        subtitle={state?.detail}
        actions={
          devices.data &&
          (devices.data.devices.length === 0 ? (
            <Link to="/devices" className="btn-primary">
              Ajouter un téléphone
            </Link>
          ) : (
            <Link to="/send" className="btn-primary">
              Envoyer un message
            </Link>
          ))
        }
      />

      <ErrorNote error={error} className="mb-4" />

      {!down && <RelayBoard stats={s} activity={a} devices={devices.data?.devices} queued={queued} period={period.during} />}

      <div className={cn("mt-5 grid gap-5 lg:grid-cols-5", down && "hidden")}>
        <section className="card overflow-hidden lg:col-span-3">
          <CardHeader
            title="Activité"
            description={a ? describeVolume(a, period.previous) : undefined}
            actions={
              <div role="tablist" aria-label="Période" className="inline-flex rounded-md bg-muted p-0.5">
                {WINDOWS.map((w) => (
                  <button
                    key={w.value}
                    role="tab"
                    aria-selected={window === w.value}
                    onClick={() => setWindow(w.value)}
                    className={cn(
                      "rounded-[5px] px-2.5 py-1 text-xs font-medium whitespace-nowrap transition-colors",
                      window === w.value ? "bg-card text-foreground" : "text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {w.label}
                  </button>
                ))}
              </div>
            }
          />
          <div className="p-4">
            {a ? <ActivityChart buckets={a.buckets} bucketSeconds={a.bucketSeconds} /> : activity.error ? (
              <p className="py-12 text-center text-sm text-muted-foreground">L'activité n'a pas pu être chargée.</p>
            ) : (
              <Skeleton className="h-[260px]" />
            )}
          </div>
        </section>

        <section className="card overflow-hidden lg:col-span-2">
          <CardHeader title="Derniers messages" actions={<TextLink to="/history">Tout voir</TextLink>} />
          {recent.error && (
            <div className="p-4">
              <ErrorNote error={recent.error} />
            </div>
          )}
          {recent.data && recent.data.jobs.length === 0 && (
            <Empty icon={<Inbox />}>
              Vos messages apparaîtront ici. <TextLink to="/send">Envoyer le premier</TextLink>
            </Empty>
          )}
          {!recent.data && !recent.error && <SkeletonRows rows={5} />}
          <ul className="divide-y">
            {recent.data?.jobs.map((j) => (
              <li key={j.jobId} className={cn(arrived(j.jobId) && "row-arrive")}>
                <Link to={`/history?job=${j.jobId}`} className="block px-4 py-2.5 transition-colors hover:bg-row-hover">
                  <div className="flex items-center gap-3">
                    <span className="min-w-0 flex-1 truncate font-mono text-[13px]">{j.recipient || j.body}</span>
                    <StatusBadge status={j.status} />
                  </div>
                  <div className="mt-0.5 flex items-baseline gap-3 text-[13px] text-muted-foreground">
                    <span className="min-w-0 flex-1 truncate">{j.recipient ? j.body : "Code USSD"}</span>
                    <span className="shrink-0 text-xs">{formatRelative(j.createdAt)}</span>
                  </div>
                </Link>
              </li>
            ))}
          </ul>
        </section>
      </div>
    </>
  );
}

function TextLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link to={to} className="link text-[13px] decoration-transparent">
      {children}
    </Link>
  );
}

const count = (n: number, one: string, many = `${one}s`) => `${n} ${n > 1 ? many : one}`;

/** Whether messages can leave, in one sentence, and what to know next. */
function fleetState(devices: Device[], queued: number): { title: string; detail: string } {
  const enabled = devices.filter((d) => d.enabled);
  const ready = enabled.filter((d) => d.ready);
  const connected = enabled.filter((d) => d.connected);
  const offline = enabled.length - connected.length;
  const aside = connected.filter((d) => d.circuit?.state === "open").length;
  const low = connected.filter((d) => batteryLow(d)).length;
  const waiting = queued > 0 ? `${count(queued, "message attend", "messages attendent")}.` : "";

  if (enabled.length === 0) {
    return { title: "Ajoutez un téléphone pour commencer", detail: `Les messages partent de vos propres téléphones. ${waiting}` };
  }
  if (connected.length === 0) {
    const last = enabled.filter((d) => d.lastSeenAt).sort((x, y) => (y.lastSeenAt ?? "").localeCompare(x.lastSeenAt ?? ""))[0];
    return {
      title: "Rien ne peut partir : aucun téléphone en ligne",
      detail: `${last ? `${last.label || "Un téléphone"} a été vu ${formatRelative(last.lastSeenAt)}. ` : ""}Ouvrez Relaix sur un téléphone pour reprendre. ${waiting}`,
    };
  }
  if (ready.length === 0) {
    // One phone, one reason: say it outright, with what to do.
    const only = connected.length === 1 && aside === 0 ? blockerOf(connected[0]!) : undefined;
    if (only) {
      return {
        title: `Rien ne peut partir : ${only.short.charAt(0).toLowerCase()}${only.short.slice(1)}`,
        detail: `${connected[0]!.label || "Votre téléphone"} est connecté. ${only.fix} ${waiting}`,
      };
    }
    return {
      title: "Rien ne peut partir : aucun téléphone prêt",
      detail:
        aside > 0
          ? `${count(aside, "téléphone est", "téléphones sont")} à l'écart après des SMS en échec. Vérifiez leur crédit et leur réseau. ${waiting}`
          : `${count(connected.length, "téléphone est connecté", "téléphones sont connectés")} sans pouvoir envoyer. Regardez leur SIM et leurs autorisations. ${waiting}`,
    };
  }
  const title = ready.length === 1 ? "Prêt à envoyer avec 1 téléphone" : `Prêt à envoyer avec ${ready.length} téléphones`;
  const notes = [
    aside > 0 && `${count(aside, "téléphone est", "téléphones sont")} à l'écart après des SMS en échec.`,
    offline > 0 && `${count(offline, "téléphone est", "téléphones sont")} hors ligne.`,
    low > 0 && `${count(low, "batterie est faible", "batteries sont faibles")}.`,
  ].filter(Boolean);
  return { title, detail: notes.length > 0 ? notes.join(" ") : "Tous vos téléphones sont en ligne." };
}

function describeVolume(a: Activity, previous: string): string {
  const now = a.current.total;
  const before = a.previous.total;
  const head = count(now, "message");
  if (before === 0) return now === 0 ? "Aucun message sur cette période." : `${head}, contre aucun ${previous}.`;
  const change = Math.round(((now - before) / before) * 100);
  if (change === 0) return `${head}, autant que ${previous}.`;
  return `${head}, ${Math.abs(change)} % de ${change > 0 ? "plus" : "moins"} que ${previous}.`;
}

/** How many phones the board names before pointing to the fleet page. */
const BOARD_PHONES = 5;

/**
 * The way of a message: the queue, the phones that carry it, what came out.
 * The lines between are the state: solid when messages can pass, moving while
 * some are on their way, broken when nothing can. The messages that cross are
 * the real ones, as they happen (see RelayFlow).
 */
function RelayBoard({
  stats,
  activity,
  devices,
  queued,
  period,
}: {
  stats?: Stats;
  activity?: Activity;
  devices?: Device[];
  queued: number;
  period: string;
}) {
  const traffic = useTraffic();
  const ready = devices?.filter((d) => d.enabled && d.ready).length ?? 0;
  // Nothing is wrong before the first phone: the line is only not laid yet.
  const line = !devices || devices.length === 0 ? "idle" : ready === 0 ? "broken" : queued > 0 ? "moving" : "open";
  // Those that can send first: they are the ones the title counts.
  const rank = (d: Device) => (d.ready ? 0 : d.connected ? 1 : d.enabled ? 2 : 3);
  const phones = devices ? [...devices].sort((x, y) => rank(x) - rank(y)) : undefined;
  const more = phones ? phones.length - BOARD_PHONES : 0;
  const finished = activity ? activity.current.delivered + activity.current.failed : 0;

  return (
    <section
      aria-label="Trajet des messages"
      className="card lcd grid items-stretch p-4 sm:p-5 lg:grid-cols-[9.5rem_minmax(4.5rem,7rem)_minmax(0,1fr)_minmax(4.5rem,7rem)_10.5rem]"
    >
      <Stage title="En file">
        {stats ? (
          <Link to="/history?status=pending" className="group flex items-center gap-4 lg:grid lg:grid-cols-[auto_1fr] lg:gap-x-3 lg:gap-y-2">
            <RollingFigure
              value={queued}
              className={cn("figure text-4xl leading-none lg:text-5xl", queued > 0 && ready === 0 && "text-destructive")}
            />
            <QueueSlips count={queued} blocked={ready === 0} className="order-last ml-auto lg:order-none" />
            <span className="block text-[13px] text-muted-foreground group-hover:text-foreground lg:col-span-2">
              {queued === 0
                ? "Aucun message en attente"
                : ready === 0
                  ? "Bloqués jusqu'au retour d'un téléphone"
                  : queued === 1
                    ? "Message en cours d'envoi"
                    : "Messages en cours d'envoi"}
            </span>
          </Link>
        ) : (
          <Skeleton className="h-12 w-16" />
        )}
      </Stage>

      <Wire state={line} flights={traffic.out} onLand={(id) => traffic.land("out", id)} />

      <Stage title="Vos téléphones" action={devices && devices.length > 0 ? <TextLink to="/devices">Gérer</TextLink> : undefined}>
        {!phones && <Skeleton className="h-24" />}
        {phones && phones.length === 0 && (
          <Link
            to="/devices"
            className="flex items-center gap-3 rounded-md border border-dashed border-input px-4 py-5 text-sm transition-colors hover:border-primary hover:bg-row-hover"
          >
            <Smartphone className="size-5 text-muted-foreground" aria-hidden />
            <span className="flex-1">
              <span className="block font-medium">Ajouter un téléphone</span>
              <span className="text-muted-foreground">Installez l'application Relaix, puis scannez le QR code.</span>
            </span>
            <Plus className="size-4" aria-hidden />
          </Link>
        )}
        <ul className="-my-2 divide-y">
          {phones?.slice(0, BOARD_PHONES).map((d) => (
            <PhoneRow key={d.deviceId} device={d} carrying={traffic.carrying.has(d.deviceId)} />
          ))}
        </ul>
        {more > 0 && (
          <p className="mt-3 text-[13px]">
            <TextLink to="/devices">{more === 1 ? "Voir 1 autre téléphone" : `Voir ${more} autres téléphones`}</TextLink>
          </p>
        )}
      </Stage>

      <Wire state={line} flights={traffic.back} onLand={(id) => traffic.land("back", id)} />

      <Stage title="Résultat">
        {activity && stats ? (
          <>
            <div className="flex items-center gap-4 lg:block">
              <span className="figure block shrink-0 text-4xl leading-none lg:text-5xl">
                {finished > 0 ? `${Math.round((activity.current.delivered / finished) * 100)} %` : "—"}
              </span>
              <span className="block text-[13px] text-muted-foreground lg:mt-2">
                {finished > 0 ? `de réussite sur ${period}` : `Rien d'envoyé sur ${period}`}
              </span>
            </div>
            <ul className="mt-3 space-y-1 text-[13px]">
              <Outcome to="/history?status=sent" dot="bg-success" label="Partis" n={activity.current.delivered} />
              <Outcome to="/history?status=failed" dot="bg-destructive" label="Échoués" n={activity.current.failed} />
              {stats.jobs.cancelled > 0 && (
                <Outcome to="/history?status=cancelled" dot="bg-muted-foreground/50" label="Annulés" n={stats.jobs.cancelled} />
              )}
            </ul>
          </>
        ) : (
          <Skeleton className="h-24" />
        )}
      </Stage>
    </section>
  );
}

function Stage({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <div className="@container min-w-0">
      <div className="mb-3 flex h-5 items-center justify-between gap-3">
        <h2 className="text-sm font-semibold">{title}</h2>
        {action}
      </div>
      {children}
    </div>
  );
}

/** Between two stages, from station to station: across on a wide screen, down on a phone. */
function Wire({
  state,
  flights,
  onLand,
}: {
  state: "idle" | "open" | "moving" | "broken";
  flights: Flight[];
  onLand: (id: number) => void;
}) {
  const broken = state === "broken" || state === "idle";
  const station = cn("size-2 shrink-0 rounded-full border-2 border-current", !broken && "bg-current");
  return (
    <div
      aria-hidden
      className={cn(
        "flex items-center max-lg:my-2 max-lg:h-8 max-lg:w-2 max-lg:flex-col lg:mt-13 lg:h-2 lg:px-4",
        state === "broken" ? "text-destructive" : state === "idle" ? "text-input" : "text-primary",
      )}
    >
      <span className={station} />
      {broken ? (
        <>
          <span className="flex-1 bg-current max-lg:w-0.5 lg:h-0.5" />
          <span className="max-lg:h-3 lg:w-6" />
          <span className="flex-1 bg-current max-lg:w-0.5 lg:h-0.5" />
        </>
      ) : (
        <span className={cn("relative flex-1 max-lg:w-0.5 max-lg:bg-current lg:h-0.5", state === "moving" ? "relay-flow" : "bg-current")}>
          <Flights flights={flights} onLand={onLand} />
        </span>
      )}
      <span className={station} />
    </div>
  );
}

function Outcome({ to, dot, label, n }: { to: string; dot: string; label: string; n: number }) {
  return (
    <li>
      <Link to={to} className="-mx-1.5 flex items-center gap-2 rounded px-1.5 py-0.5 transition-colors hover:bg-row-hover">
        <span className={cn("size-2 rounded-full", dot)} aria-hidden />
        <span className="flex-1 text-muted-foreground">{label}</span>
        <RollingFigure value={n} className="font-medium tabular-nums" />
      </Link>
    </li>
  );
}

function phoneState(d: Device): { text: string; dot: string } {
  if (!d.enabled) return { text: "Désactivé", dot: "bg-muted-foreground/40" };
  if (d.circuit?.state === "open") return { text: "À l'écart après des échecs", dot: "bg-destructive" };
  if (d.circuit?.state === "trial" && d.connected) return { text: "À l'essai, un SMS à la fois", dot: "bg-warning" };
  if (d.ready) return { text: "Prêt", dot: "bg-success" };
  if (d.connected) return { text: blockerOf(d)?.short ?? "Connecté, pas prêt", dot: "bg-warning" };
  return { text: d.lastSeenAt ? `Hors ligne, vu ${formatRelative(d.lastSeenAt)}` : "Jamais connecté", dot: "bg-muted-foreground/40" };
}

function PhoneRow({ device: d, carrying }: { device: Device; carrying: boolean }) {
  const state = phoneState(d);
  const text = carrying ? "Envoie un message" : state.text;
  const cap = d.policy?.limits?.perHour;
  const used = d.usage?.lastHour ?? 0;
  const carriers = [...new Set((d.sims ?? []).map((sim) => sim.carrier || sim.displayName).filter(Boolean))].join(", ") || d.carrier;
  const Battery = d.health?.isCharging ? BatteryCharging : batteryLow(d) ? BatteryLow : BatteryMedium;
  return (
    <li className={cn("flex items-center gap-3 py-2.5", !d.connected && "text-muted-foreground")}>
      <span className={cn("size-2.5 shrink-0 rounded-full", state.dot, carrying && "dot-carry text-success")} aria-hidden />
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium">{d.label || "Sans nom"}</p>
        {/* The state is what matters here: it wraps rather than being cut. */}
        <p className="text-[13px] leading-snug text-muted-foreground">
          {text}
          {carriers && d.ready && !carrying ? `, ${carriers}` : ""}
        </p>
      </div>
      {d.connected && d.health && (
        <div className="flex shrink-0 items-center gap-3 text-[13px] text-muted-foreground tabular-nums">
          <span className={cn("inline-flex items-center gap-1", batteryLow(d) && "font-medium text-destructive")} title="Batterie">
            <Battery className="size-4" aria-hidden />
            {d.health.batteryLevel} %
          </span>
          <SignalBars level={d.health.signalStrength} />
        </div>
      )}
      {d.connected && (
        <div
          className="hidden w-24 shrink-0 text-right text-[13px] text-muted-foreground tabular-nums @md:block"
          title={cap ? `${used} SMS envoyés la dernière heure, sur ${cap} permis` : `${used} SMS envoyés la dernière heure`}
        >
          {used}
          {cap ? ` / ${cap}` : ""} en 1 h
          {cap ? (
            <span className="mt-1 block h-1 overflow-hidden rounded-full bg-muted" aria-hidden>
              <span className={cn("block h-full", used >= cap ? "bg-warning" : "bg-primary")} style={{ width: `${Math.min(100, (used / cap) * 100)}%` }} />
            </span>
          ) : null}
        </div>
      )}
    </li>
  );
}

/** Placeholder rows while a list loads, shaped like the rows that will come. */
function SkeletonRows({ rows }: { rows: number }) {
  return (
    <ul className="divide-y" aria-hidden>
      {Array.from({ length: rows }, (_, i) => (
        <li key={i} className="space-y-2 px-4 py-3">
          <Skeleton className="h-3.5 w-1/2" />
          <Skeleton className="h-3 w-3/4" />
        </li>
      ))}
    </ul>
  );
}
