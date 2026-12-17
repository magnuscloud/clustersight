import type { TimelineEntry } from "./types";

/** Where a timeline entry came from, in words. */
export const TIMELINE_SOURCE_LABEL: Record<string, string> = {
  rollout: "Rollout history",
  pod: "Pod status",
  condition: "Conditions",
  event: "Event",
  node: "Node",
  config: "Object changes",
  autoscaler: "Autoscaler",
  job: "Job",
  prometheus: "Prometheus",
  cloudtrail: "AWS CloudTrail",
  activitylog: "Azure Activity Log",
};

/** What a source's state means. */
export const SOURCE_STATE_LABEL: Record<string, string> = {
  ok: "read",
  empty: "nothing in this window",
  denied: "no permission",
  unavailable: "could not be read",
  skipped: "not used",
};

/** One table row: an entry, or the marker for when the problem began. */
export interface TimelineRow {
  entry?: TimelineEntry;
  marker?: string;
}

/**
 * The entries (newest first) with a "problem began" marker placed where the
 * problem's start falls among them.
 */
export function timelineRows(entries: TimelineEntry[], since?: string): TimelineRow[] {
  const rows: TimelineRow[] = [];
  const start = since ? Date.parse(since) : NaN;
  let placed = Number.isNaN(start);
  for (const e of entries) {
    if (!placed && Date.parse(e.at) < start) {
      rows.push({ marker: since });
      placed = true;
    }
    rows.push({ entry: e });
  }
  if (!placed) rows.push({ marker: since });
  return rows;
}
