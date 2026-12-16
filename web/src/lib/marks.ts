import { useCallback, useEffect, useState } from "react";

/**
 * Acknowledged and suppressed issues, kept in this browser only (local
 * storage), per cluster. Nothing is written to the cluster or sent anywhere.
 *
 * - Acknowledged: still listed, dimmed, but left out of "Fix first".
 * - Suppressed: hidden everywhere until it expires or is undone.
 */
export type MarkMode = "ack" | "suppress";

export interface Mark {
  mode: MarkMode;
  /** ISO time it ends, or absent for "until undone". */
  until?: string;
  at: string;
  /** What it was, to list it later. */
  label: string;
}

type Store = Record<string, Record<string, Mark>>; // context → key → mark

const STORAGE_KEY = "kvista.marks.v1";
const EVENT = "kvista-marks";

function read(): Store {
  try {
    const raw = globalThis.localStorage?.getItem(STORAGE_KEY);
    return raw ? (JSON.parse(raw) as Store) : {};
  } catch {
    return {};
  }
}

function write(s: Store) {
  try {
    globalThis.localStorage?.setItem(STORAGE_KEY, JSON.stringify(s));
  } catch {
    // Storage full or blocked: marks last until the page reloads.
  }
  globalThis.dispatchEvent?.(new Event(EVENT));
}

/** Marks that have not expired at `now`. */
export function live(marks: Record<string, Mark> | undefined, now: number): Record<string, Mark> {
  const out: Record<string, Mark> = {};
  for (const [k, m] of Object.entries(marks ?? {})) {
    if (!m.until || Date.parse(m.until) > now) out[k] = m;
  }
  return out;
}

export function untilFor(days: number | undefined, now: number): string | undefined {
  return days ? new Date(now + days * 86_400_000).toISOString() : undefined;
}

/** The choices offered: how long a mark lasts. */
export const DURATIONS: { days?: number; label: string }[] = [
  { days: 7, label: "7 days" },
  { days: 30, label: "30 days" },
  { days: 90, label: "90 days" },
  { label: "until undone" },
];

export interface Marks {
  marks: Record<string, Mark>;
  mode: (key: string) => MarkMode | undefined;
  set: (key: string, mode: MarkMode, days: number | undefined, label: string) => void;
  clear: (key: string) => void;
}

/** The marks for one cluster context, live across tabs and pages. */
export function useMarks(context: string | undefined): Marks {
  const ctx = context ?? "";
  const [store, setStore] = useState<Store>(read);
  useEffect(() => {
    const reload = () => setStore(read());
    globalThis.addEventListener?.(EVENT, reload);
    globalThis.addEventListener?.("storage", reload);
    // Expired marks drop out at the next refresh of the page's data; this
    // also prunes them from storage once a day's worth have built up.
    const all = read();
    const now = Date.now();
    let pruned = false;
    for (const c of Object.keys(all)) {
      const kept = live(all[c], now);
      if (Object.keys(kept).length !== Object.keys(all[c]).length) {
        all[c] = kept;
        pruned = true;
      }
    }
    if (pruned) write(all);
    return () => {
      globalThis.removeEventListener?.(EVENT, reload);
      globalThis.removeEventListener?.("storage", reload);
    };
  }, []);
  const marks = live(store[ctx], Date.now());
  const set = useCallback(
    (key: string, mode: MarkMode, days: number | undefined, label: string) => {
      const s = read();
      const now = Date.now();
      s[ctx] = { ...(s[ctx] ?? {}), [key]: { mode, until: untilFor(days, now), at: new Date(now).toISOString(), label } };
      write(s);
    },
    [ctx],
  );
  const clear = useCallback(
    (key: string) => {
      const s = read();
      if (s[ctx]) {
        delete s[ctx][key];
        write(s);
      }
    },
    [ctx],
  );
  return { marks, mode: (k) => marks[k]?.mode, set, clear };
}
