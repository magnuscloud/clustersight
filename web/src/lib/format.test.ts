import { describe, expect, it } from "vitest";
import { age, issueAge, matches, memory, when } from "./format";

describe("age", () => {
  const now = new Date("2026-01-02T00:00:00Z");
  it("formats seconds, minutes, hours and days", () => {
    expect(age("2026-01-01T23:59:30Z", now)).toBe("30s");
    expect(age("2026-01-01T23:50:00Z", now)).toBe("10m");
    expect(age("2026-01-01T19:00:00Z", now)).toBe("5h");
    expect(age("2025-12-20T00:00:00Z", now)).toBe("13d");
  });
  it("handles missing and zero timestamps", () => {
    expect(age(undefined, now)).toBe("-");
    expect(age("0001-01-01T00:00:00Z", now)).toBe("-");
  });
});

describe("memory", () => {
  it("converts Kubernetes quantities to GiB", () => {
    expect(memory("16Gi")).toBe("16.0 GiB");
    expect(memory("8048576Ki")).toBe("7.7 GiB");
  });
  it("passes through unknown formats", () => {
    expect(memory("weird")).toBe("weird");
  });
});

describe("matches", () => {
  it("matches any field case-insensitively", () => {
    expect(matches("PAY", "payments", "api")).toBe(true);
    expect(matches("zzz", "payments")).toBe(false);
    expect(matches("", "anything")).toBe(true);
  });
});

describe("issueAge", () => {
  const now = new Date("2026-01-02T00:00:00Z");
  it("gives the age, marked when it is a lower bound", () => {
    expect(issueAge("2026-01-01T21:00:00Z", false, now)).toBe("3h");
    expect(issueAge("2026-01-01T21:00:00Z", true, now)).toBe("3h+");
  });
  it("is empty when there is no timestamp", () => {
    expect(issueAge(undefined, false, now)).toBe("");
    expect(issueAge("0001-01-01T00:00:00Z", true, now)).toBe("");
  });
});

describe("when", () => {
  it("formats a timestamp and handles missing ones", () => {
    expect(when("2026-01-01T21:00:00Z")).not.toBe("-");
    expect(when(undefined)).toBe("-");
  });
});
