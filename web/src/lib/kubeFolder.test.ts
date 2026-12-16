import { describe, expect, it } from "vitest";
import {
  folderCounts,
  folderInUse,
  lockedReason,
  originLabel,
  worksWithoutCluster,
} from "./kubeFolder";
import type { KubeconfigFolderStatus } from "./types";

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
