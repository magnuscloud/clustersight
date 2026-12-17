import { describe, expect, it } from "vitest";
import { timelineRows } from "./timeline";
import type { TimelineEntry } from "./types";

const e = (at: string, title: string): TimelineEntry => ({ at, source: "event", kind: "info", title });

describe("timelineRows", () => {
  const entries = [e("2026-01-01T12:00:00Z", "c"), e("2026-01-01T10:00:00Z", "b"), e("2026-01-01T08:00:00Z", "a")];
  it("places the problem marker among newest-first entries", () => {
    const rows = timelineRows(entries, "2026-01-01T09:00:00Z");
    expect(rows.map((r) => r.entry?.title ?? "start")).toEqual(["c", "b", "start", "a"]);
  });
  it("puts the marker last when the problem is older than every entry", () => {
    const rows = timelineRows(entries, "2026-01-01T01:00:00Z");
    expect(rows[rows.length - 1].marker).toBe("2026-01-01T01:00:00Z");
  });
  it("adds no marker without a start", () => {
    expect(timelineRows(entries).every((r) => r.entry)).toBe(true);
  });
});
