import { describe, expect, it } from "vitest";
import {
  folderChecking,
  folderCounts,
  folderInUse,
  lockedReason,
  originLabel,
  shortTime,
  signinStatus,
  validUntil,
  worksWithoutCluster,
} from "./kubeFolder";
import type { FolderCluster, KubeconfigFolderStatus } from "./types";

const st = (over: Partial<KubeconfigFolderStatus> = {}): KubeconfigFolderStatus => ({
  folder: "/home/me/.wayfinder/kubeconfigs",
  source: "saved",
  editable: true,
  files: [],
  ...over,
});

describe("kubeconfig folder helpers", () => {
  it("counts files, clusters and skipped files", () => {
    expect(
      folderCounts(
        st({
          files: [
            { name: "acme--prod-eks.yaml", contexts: ["acme--prod-eks"] },
            { name: "lab.yaml", contexts: ["lab/a", "lab/b"] },
            { name: "README.md", skipped: "not a kubeconfig" },
          ],
        }),
      ),
    ).toEqual({ files: 2, clusters: 3, skipped: 1 });
  });

  it("says why the folder is locked", () => {
    expect(lockedReason(st())).toBe("");
    expect(lockedReason(st({ source: "flag", editable: false }))).toMatch(/--kubeconfig-dir/);
    expect(lockedReason(st({ source: "env", editable: false }))).toMatch(/KVISTA_KUBECONFIG_DIR/);
  });

  it("knows when the folder is the only source of clusters", () => {
    expect(folderInUse(st())).toBe("/home/me/.wayfinder/kubeconfigs");
    expect(folderInUse(st({ folder: "", source: "" }))).toBe("");
    expect(folderInUse(st({ overridden: "/home/me/other-config" }))).toBe("");
    expect(folderInUse(undefined)).toBe("");
  });

  it("opens the setup pages with no cluster connected", () => {
    expect(worksWithoutCluster("/kubeconfigs")).toBe(true);
    expect(worksWithoutCluster("/setup")).toBe(true);
    expect(worksWithoutCluster("/clusters")).toBe(true);
    expect(worksWithoutCluster("/")).toBe(false);
    expect(worksWithoutCluster("/pods")).toBe(false);
    expect(worksWithoutCluster("/setupx")).toBe(false);
  });

  it("names where a cluster came from", () => {
    expect(originLabel({ source: "folder", file: "acme--prod-eks.yaml" })).toBe(
      "From acme--prod-eks.yaml in your kubeconfig folder",
    );
    expect(originLabel({ source: "kubeconfig" })).toBe("From your kubeconfig");
  });
});

describe("folder cluster sign-in", () => {
  const now = new Date("2026-12-16T15:00:00Z");
  const sso = (over: Partial<FolderCluster["signin"]> = {}, rest: Partial<FolderCluster> = {}): FolderCluster => ({
    signin: { method: "aws-sso", profile: "acme", ...over },
    ...rest,
  });
  const at = (s: string) => new Date(s).toISOString();

  it("reads the status from the background check", () => {
    expect(signinStatus(undefined, now).label).toBe("Not checked yet");
    expect(signinStatus({ signin: { method: "token" } }, now).label).toBe("Not checked yet");
    expect(signinStatus({ signin: { method: "token" }, check: { context: "c", state: "checking" } }, now).label).toBe("Checking…");
    const ok = signinStatus({ signin: { method: "token" }, check: { context: "c", state: "ok" } }, now);
    expect(ok).toMatchObject({ label: "Signed in", tone: "healthy" });
    expect(signinStatus({ signin: { method: "token" }, active: true }, now).label).toBe("Signed in");
    const failed = (reason?: NonNullable<FolderCluster["check"]>["reason"]) =>
      signinStatus({ signin: { method: "aws" }, check: { context: "c", state: "failed", reason, message: "why" } }, now);
    expect(failed("signin_expired").label).toBe("Sign-in expired");
    expect(failed("tunnel_closed")).toMatchObject({ label: "Tunnel closed", tone: "warning", detail: "why" });
    expect(failed("unreachable").label).toBe("Unreachable");
    expect(failed("denied").label).toBe("No access");
    expect(failed("no_tool").label).toBe("Sign-in tool missing");
    expect(failed(undefined).label).toBe("Could not connect");
  });

  it("calls an ended SSO sign-in expired, unless it renews by itself", () => {
    const ended = sso({ validUntil: at("2026-12-16T14:00:00Z") }, { check: { context: "c", state: "ok" } });
    expect(signinStatus(ended, now).label).toBe("Sign-in expired");
    const renews = sso({ validUntil: at("2026-12-16T14:00:00Z"), renews: true }, { check: { context: "c", state: "ok" } });
    expect(signinStatus(renews, now).label).toBe("Signed in");
    expect(signinStatus(sso({ notSignedIn: true }), now).label).toBe("Not signed in");
  });

  it("shows until when an AWS SSO sign-in lasts", () => {
    const later = validUntil(sso({ validUntil: at("2026-12-16T20:30:00Z") }), now);
    expect(later.tone).toBe("healthy");
    expect(later.text).toBe(shortTime(new Date("2026-12-16T20:30:00Z"), now));
    expect(validUntil(sso({ validUntil: at("2026-12-16T15:30:00Z") }), now)).toMatchObject({
      tone: "warning",
      sub: "less than an hour left",
    });
    expect(validUntil(sso({ validUntil: at("2026-12-16T10:00:00Z") }), now)).toMatchObject({ text: "Expired", tone: "critical" });
    expect(validUntil(sso({ validUntil: at("2026-12-16T20:30:00Z"), renews: true }), now).sub).toBe("renews by itself");
    expect(validUntil(sso({ validUntil: at("2026-12-16T10:00:00Z"), renews: true }), now).text).toBe("Renews on next use");
    expect(validUntil(sso({ notSignedIn: true }), now)).toMatchObject({ text: "Not signed in", tone: "critical" });
  });

  it("shows a dash, with why, for other sign-ins", () => {
    expect(validUntil(undefined, now).text).toBe("—");
    for (const method of ["aws-keys", "azure", "token", "exec"] as const) {
      const v = validUntil({ signin: { method } }, now);
      expect(v.text).toBe("—");
      expect(v.detail).toBeTruthy();
    }
  });

  it("puts the day on a time that is not today", () => {
    const today = shortTime(new Date(now.getTime() + 60_000), now);
    const other = shortTime(new Date(now.getTime() + 3 * 24 * 3600_000), now);
    expect(other.length).toBeGreaterThan(today.length);
    expect(other).toContain(",");
  });

  it("knows when checks are still running", () => {
    expect(folderChecking(undefined)).toBe(false);
    expect(folderChecking(st({ clusters: { a: { signin: { method: "token" }, check: { context: "a", state: "ok" } } } }))).toBe(false);
    expect(folderChecking(st({ clusters: { a: { signin: { method: "token" }, check: { context: "a", state: "checking" } } } }))).toBe(true);
  });
});
