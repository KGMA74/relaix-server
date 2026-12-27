import { ChevronLeft, ChevronRight } from "lucide-react";
import { useEffect, useRef, useState } from "react";

/** Rows on one page of any list. */
export const PAGE_SIZE = 25;

export interface PageState {
  /** From 0. */
  page: number;
  /** Rows shown on this page. */
  count: number;
  hasNext: boolean;
  /** All the rows there are, when the list knows. */
  total?: number;
  prev: () => void;
  next: () => void;
}

/**
 * Pages over an API that hands out cursors: the cursors already met are kept,
 * so going back asks for the same page again. `filter` names the list being
 * paged; when it changes, the first page comes back.
 */
export function useCursorPages(filter: string) {
  const [state, setState] = useState<{ filter: string; cursors: string[] }>({ filter, cursors: [] });
  const cursors = state.filter === filter ? state.cursors : [];
  return {
    page: cursors.length,
    cursor: cursors.at(-1),
    next: (cursor?: string) => cursor && setState({ filter, cursors: [...cursors, cursor] }),
    prev: () => setState({ filter, cursors: cursors.slice(0, -1) }),
  };
}

/** Pages over a list already loaded whole. */
export function useLocalPages<T>(rows: T[], filter = ""): PageState & { rows: T[] } {
  const [state, setState] = useState({ filter, page: 0 });
  const last = Math.max(0, Math.ceil(rows.length / PAGE_SIZE) - 1);
  // A shorter list (a filter, a deletion) never leaves an empty page behind.
  const page = state.filter === filter ? Math.min(state.page, last) : 0;
  const shown = rows.slice(page * PAGE_SIZE, (page + 1) * PAGE_SIZE);
  return {
    rows: shown,
    page,
    count: shown.length,
    total: rows.length,
    hasNext: page < last,
    prev: () => setState({ filter, page: Math.max(0, page - 1) }),
    next: () => setState({ filter, page: page + 1 }),
  };
}

/** The foot of a paged list. Says nothing while everything fits on one page. */
export function Pager({ page, count, hasNext, total, prev, next, busy }: PageState & { busy?: boolean }) {
  const nav = useRef<HTMLElement>(null);
  const shown = useRef(page);
  // A new page is read from its first row, not from where the button was.
  useEffect(() => {
    if (shown.current === page) return;
    shown.current = page;
    nav.current?.closest(".card")?.scrollIntoView({ block: "start" });
  }, [page]);

  if (page === 0 && !hasNext) return null;
  const first = page * PAGE_SIZE + 1;
  const button = "btn-secondary h-8 px-2.5";
  return (
    <nav ref={nav} aria-label="Pagination" className="flex items-center justify-between gap-3 border-t px-4 py-2.5">
      <p className="text-[13px] text-muted-foreground tabular-nums" aria-live="polite">
        {count > 0 ? `${first} à ${first + count - 1}` : "Aucune ligne"}
        {total !== undefined && ` sur ${total}`}
      </p>
      <div className="flex items-center gap-2">
        <button type="button" className={button} onClick={prev} disabled={page === 0 || busy}>
          <ChevronLeft className="size-4" aria-hidden />
          <span className="max-sm:sr-only">Précédent</span>
        </button>
        <span className="min-w-14 text-center text-[13px] font-medium tabular-nums">Page {page + 1}</span>
        <button type="button" className={button} onClick={next} disabled={!hasNext || busy}>
          <span className="max-sm:sr-only">Suivant</span>
          <ChevronRight className="size-4" aria-hidden />
        </button>
      </div>
    </nav>
  );
}
