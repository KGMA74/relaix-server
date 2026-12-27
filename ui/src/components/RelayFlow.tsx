import { useEffect, useRef, useState, type CSSProperties } from "react";
import { useLiveEvent } from "@/lib/live";
import { cn } from "@/lib/utils";
import type { JobStatus } from "../api/types";

/*
 * The messages themselves, drawn on the relay board: they wait in the queue,
 * cross to a phone, and come out sent or failed. Every one that moves is a
 * real one, announced by GET /events; nothing moves when nothing happens.
 */

/** One message crossing one line of the board. */
export interface Flight {
  id: number;
  delayMs: number;
  failed?: boolean;
}

export interface Traffic {
  /** From the queue to the phones. */
  out: Flight[];
  /** From the phones to the outcome. */
  back: Flight[];
  /** The phones holding a message right now. */
  carrying: ReadonlySet<string>;
  land: (line: "out" | "back", id: number) => void;
}

// A campaign of a thousand messages shows a steady stream, not a thousand dots.
const MAX_FLIGHTS = 10;
const GAP_MS = 110;
const CARRY_MS = 1600;

const still = () => document.hidden || window.matchMedia("(prefers-reduced-motion: reduce)").matches;

export function useTraffic(): Traffic {
  const [lines, setLines] = useState<{ out: Flight[]; back: Flight[] }>({ out: [], back: [] });
  const [carrying, setCarrying] = useState<ReadonlySet<string>>(new Set());
  const nextId = useRef(0);
  const free = useRef({ out: 0, back: 0 });
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>());

  useEffect(() => {
    const held = timers.current;
    return () => held.forEach(clearTimeout);
  }, []);

  const launch = (line: "out" | "back", failed?: boolean) => {
    // Those of a burst leave one behind the other.
    const now = performance.now();
    const start = Math.max(now, free.current[line]);
    const flight: Flight = { id: nextId.current++, delayMs: start - now, failed };
    setLines((l) => {
      if (l[line].length >= MAX_FLIGHTS) return l;
      free.current[line] = start + GAP_MS;
      return { ...l, [line]: [...l[line], flight] };
    });
  };

  useLiveEvent((e) => {
    if (e.type !== "job.updated" || still()) return;
    if (e.status === "assigned") {
      launch("out");
      const id = e.deviceId;
      if (id) {
        clearTimeout(timers.current.get(id));
        setCarrying((s) => new Set(s).add(id));
        timers.current.set(
          id,
          setTimeout(() => setCarrying((s) => new Set([...s].filter((x) => x !== id))), CARRY_MS),
        );
      }
    }
    // Without a phone, a failure never left the queue: nothing crosses.
    if (e.status === "sent") launch("back");
    if (e.status === "failed" && e.deviceId) launch("back", true);
  });

  return {
    ...lines,
    carrying,
    land: (line, id) => setLines((l) => ({ ...l, [line]: l[line].filter((f) => f.id !== id) })),
  };
}

/** A message, as small as it can be and still read as one. */
function Slip({ className, style, onAnimationEnd }: { className?: string; style?: CSSProperties; onAnimationEnd?: () => void }) {
  return (
    <svg viewBox="0 0 16 13" className={cn("h-[13px] w-4", className)} style={style} onAnimationEnd={onAnimationEnd} aria-hidden>
      <path d="M2.5.5h11a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2H7l-3.2 2.8V9.5H2.5a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2Z" fill="var(--slip-fill, currentColor)" stroke="currentColor" />
      <path d="M4 3.8h8M4 6.2h5" stroke="var(--slip-ink)" strokeWidth="1" strokeLinecap="round" />
    </svg>
  );
}

/** The messages crossing one line, over it. */
export function Flights({ flights, onLand }: { flights: Flight[]; onLand: (id: number) => void }) {
  return (
    <span className="pointer-events-none absolute inset-0">
      {flights.map((f) => (
        <Slip
          key={f.id}
          className={cn("relay-flight absolute", f.failed ? "relay-flight-failed text-destructive" : "text-primary")}
          style={{ animationDelay: `${f.delayMs}ms` }}
          onAnimationEnd={() => onLand(f.id)}
        />
      ))}
    </span>
  );
}

const QUEUE_SLIPS = 4;
const SLIP_STEP = 19;

/**
 * The queue as it stands, next to leave on the right. A message that leaves
 * lets the others move up; one that arrives takes the last place. Blocked,
 * they are hollow and do not move.
 */
export function QueueSlips({ count, blocked, className }: { count: number; blocked: boolean; className?: string }) {
  const [slips, setSlips] = useState<number[]>([]);
  const nextId = useRef(0);
  const shown = Math.min(count, QUEUE_SLIPS);

  useEffect(() => {
    setSlips((s) => {
      if (s.length === shown) return s;
      if (s.length > shown) return s.slice(s.length - shown);
      return [...s, ...Array.from({ length: shown - s.length }, () => nextId.current++)];
    });
  }, [shown]);

  if (count === 0) return null;
  return (
    <span aria-hidden className={cn("relative block h-[13px] shrink-0", blocked ? "text-destructive" : "text-primary", className)} style={{ width: QUEUE_SLIPS * SLIP_STEP }}>
      {slips.map((id, i) => (
        <span
          key={id}
          className="absolute top-0 left-0 transition-[transform,opacity] duration-500 ease-out motion-reduce:transition-none"
          style={{
            transform: `translateX(${(QUEUE_SLIPS - 1 - i) * SLIP_STEP}px)`,
            // The end of the row fades when more are waiting than it can hold.
            opacity: count > QUEUE_SLIPS ? 1 - i * 0.22 : 1,
          }}
        >
          <Slip className={cn("slip-enter block", blocked ? "slip-hollow" : i === 0 && "slip-next")} style={{ animationDelay: i === 0 && !blocked ? undefined : `${i * 50}ms` }} />
        </span>
      ))}
    </span>
  );
}

const TRACK: Record<JobStatus, number> = { pending: 0, assigned: 1, sent: 2, delivered: 2, failed: 2, cancelled: 2 };

/** The board in one line, for a single message: queue, phone, sent. */
export function JobTrack({ status }: { status: JobStatus }) {
  const at = TRACK[status];
  const bad = status === "failed" || status === "cancelled";
  const tone = bad ? "text-destructive" : at === 2 ? "text-success" : "text-primary";
  return (
    <span aria-hidden className={cn("flex w-24 shrink-0 items-center transition-colors duration-500", tone)}>
      {[0, 1, 2].map((step) => (
        <span key={step} className={cn("flex items-center", step > 0 && "flex-1")}>
          {step > 0 && (
            <span className="h-0.5 flex-1 overflow-hidden bg-border">
              <span
                className="block h-full origin-left bg-current transition-transform duration-500 ease-out motion-reduce:transition-none"
                style={{ transform: `scaleX(${step <= at ? 1 : 0})` }}
              />
            </span>
          )}
          <span
            className={cn(
              "size-2 rounded-full transition-colors duration-500",
              step <= at ? "bg-current" : "bg-border",
              step === at && at === 0 && "dot-wait",
              step === at && at === 1 && "dot-carry",
            )}
          />
        </span>
      ))}
    </span>
  );
}

/** A figure that rolls when it changes: up when it grows, down when it shrinks. */
export function RollingFigure({ value, text = String(value), className }: { value: number; text?: string; className?: string }) {
  const last = useRef(value);
  const [direction, setDirection] = useState<"" | "up" | "down">("");
  useEffect(() => {
    if (value === last.current) return;
    setDirection(value > last.current ? "up" : "down");
    last.current = value;
  }, [value]);
  return (
    <span className={cn("block overflow-hidden", className)}>
      <span key={text} className={cn("block", direction === "up" && "figure-up", direction === "down" && "figure-down")}>
        {text}
      </span>
    </span>
  );
}

/**
 * The rows that appeared since the list was first drawn, so they can be shown
 * arriving. `list` names the list: a new filter or page starts afresh.
 */
export function useArrivals(ids: string[] | undefined, list = ""): (id: string) => boolean {
  const seen = useRef<{ list: string; ids: Set<string>; fresh: Set<string> } | null>(null);
  if (ids) {
    if (seen.current?.list !== list) seen.current = { list, ids: new Set(ids), fresh: new Set() };
    for (const id of ids) {
      if (!seen.current.ids.has(id)) {
        seen.current.ids.add(id);
        seen.current.fresh.add(id);
      }
    }
  }
  return (id) => seen.current?.fresh.has(id) ?? false;
}
