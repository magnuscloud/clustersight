// Pure helpers for the Kubeconfig folder page, kept out of the component so
// they can be unit tested.
import type { KubeconfigFolderStatus } from "./types";

/** How many files and clusters the folder gave, for the summary line. */
export function folderCounts(st: KubeconfigFolderStatus): {
  files: number;
  clusters: number;
  skipped: number;
} {
  let files = 0;
  let clusters = 0;
  let skipped = 0;
  for (const f of st.files) {
    if (f.skipped) skipped++;
    else {
      files++;
      clusters += f.contexts?.length ?? 0;
    }
  }
  return { files, clusters, skipped };
}

/** Why the folder field cannot be changed here, or "" when it can. */
export function lockedReason(st: KubeconfigFolderStatus): string {
  if (st.source === "flag")
    return "Set with --kubeconfig-dir for this run. Start K-Vista without it to choose a folder here.";
  if (st.source === "env")
    return "Set with the KVISTA_KUBECONFIG_DIR variable for this run. Start K-Vista without it to choose a folder here.";
  return "";
}

/**
 * The folder whose clusters are the only ones K-Vista lists, or "" when no
 * folder is set or a --kubeconfig file is used instead for this run.
 */
export function folderInUse(st?: KubeconfigFolderStatus): string {
  if (!st?.folder || st.overridden) return "";
  return st.folder;
}

/**
 * Pages that work with no cluster connected: they set clusters up or pick
 * one, so they must open even when every sign-in has lapsed, rather than
 * the "No cluster connected" card.
 */
export const NO_CLUSTER_PAGES = ["/setup", "/kubeconfigs", "/clusters"];

/** Whether the page at pathname opens with no cluster connected. */
export function worksWithoutCluster(pathname: string): boolean {
  return NO_CLUSTER_PAGES.some((p) => pathname === p || pathname.startsWith(p + "/"));
}

/** Where a cluster came from, for a row's second line. */
export function originLabel(c: { source: string; file?: string }): string {
  if (c.source === "folder" && c.file)
    return `From ${c.file} in your kubeconfig folder`;
  if (c.source === "aws") return "Set up through AWS sign-in";
  return "From your kubeconfig";
}
