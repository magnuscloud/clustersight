import { describe, expect, it } from "vitest";
import { live, untilFor, type Mark } from "./marks";

describe("marks", () => {
  const now = Date.parse("2026-12-16T12:00:00Z");
  it("drops marks whose time has run out", () => {
    const marks: Record<string, Mark> = {
      a: { mode: "suppress", until: "2026-12-15T12:00:00Z", at: "2026-12-01T00:00:00Z", label: "old" },
      b: { mode: "ack", until: "2026-12-20T12:00:00Z", at: "2026-12-13T00:00:00Z", label: "current" },
      c: { mode: "suppress", at: "2026-12-01T00:00:00Z", label: "until undone" },
    };
    expect(Object.keys(live(marks, now)).sort()).toEqual(["b", "c"]);
    expect(live(undefined, now)).toEqual({});
  });
  it("sets an expiry a number of days ahead, or none", () => {
    expect(untilFor(7, now)).toBe("2026-12-23T12:00:00.000Z");
    expect(untilFor(undefined, now)).toBeUndefined();
  });
});
