// Pure helpers for the Kubeconfig folder page, kept out of the component so
// they can be unit tested.
import type { FolderCluster, KubeconfigFolderStatus } from "./types";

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

export type SigninTone = "healthy" | "warning" | "critical" | "unknown";

/** The sign-in column for one folder cluster. */
export interface SigninStatus {
  label: string;
  tone: SigninTone;
  /** More detail, shown on hover. */
  detail?: string;
}

const FAILED: Record<string, { label: string; tone: SigninTone }> = {
  signin_expired: { label: "Sign-in expired", tone: "critical" },
  tunnel_closed: { label: "Tunnel closed", tone: "warning" },
  // Its local port answers with another cluster's certificate: another
  // cluster's tunnel holds the port, and this one's is closed.
  port_shared: { label: "Port shared, tunnel closed", tone: "warning" },
  unreachable: { label: "Unreachable", tone: "critical" },
  denied: { label: "No access", tone: "critical" },
  no_tool: { label: "Sign-in tool missing", tone: "critical" },
  error: { label: "Could not connect", tone: "critical" },
};

/** Whether an SSO token's end has passed and will not renew by itself. */
function ssoEnded(c: FolderCluster, now: Date): boolean {
  const until = c.signin.validUntil ? Date.parse(c.signin.validUntil) : NaN;
  return !c.signin.renews && !Number.isNaN(until) && until <= now.getTime();
}

/**
 * Whether one folder cluster is signed in, from its last background check.
 * An AWS SSO sign-in whose token has ended, and will not renew by itself,
 * reads as expired even when the last check (made earlier) passed.
 */
export function signinStatus(c: FolderCluster | undefined, now: Date = new Date()): SigninStatus {
  if (!c) return { label: "Not checked yet", tone: "unknown" };
  if (ssoEnded(c, now))
    return {
      label: "Sign-in expired",
      tone: "critical",
      detail: "The AWS SSO sign-in has ended. Sign in again (aws sso login, or through Wayfinder).",
    };
  if (c.signin.notSignedIn && c.check?.state !== "ok" && !c.active)
    return {
      label: "Not signed in",
      tone: "critical",
      detail: "There is no AWS SSO sign-in for this profile on this machine. Sign in (aws sso login, or through Wayfinder).",
    };
  if (c.active) return { label: "Signed in", tone: "healthy", detail: "Connected now." };
  const ck = c.check;
  if (!ck) return { label: "Not checked yet", tone: "unknown" };
  if (ck.state === "checking") return { label: "Checking…", tone: "unknown" };
  if (ck.state === "ok") return { label: "Signed in", tone: "healthy", detail: ck.checkedAt ? `Checked ${new Date(ck.checkedAt).toLocaleTimeString()}` : undefined };
  const f = FAILED[ck.reason ?? "error"] ?? FAILED.error;
  return { ...f, detail: ck.message };
}

/** A time as "9:30 PM" today, or "17 Dec, 9:30 AM" on another day. */
export function shortTime(at: Date, now: Date = new Date()): string {
  const time = at.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  if (at.toDateString() === now.toDateString()) return time;
  const day = at.toLocaleDateString(undefined, { day: "numeric", month: "short" });
  return `${day}, ${time}`;
}

/** The valid-until column for one folder cluster. */
export interface ValidUntil {
  text: string;
  /** A second, quieter line. */
  sub?: string;
  tone?: SigninTone;
  /** More detail, shown on hover. */
  detail?: string;
}

const NO_END: Record<string, string> = {
  "aws-keys": "AWS access keys do not end by themselves.",
  "aws-process": "This AWS profile gets its sign-in from a command (credential_process), which does not say when it ends.",
  aws: "This AWS profile is not set up with SSO, so there is no sign-in end to show.",
  azure: "Azure sign-ins are shown with their status only.",
  gcloud: "Google Cloud sign-ins are shown with their status only.",
  exec: "This cluster signs in with its own command, which does not say when the sign-in ends.",
  token: "A fixed token in the kubeconfig. Its end, if any, is not known to K-Vista.",
  cert: "A client certificate in the kubeconfig.",
  other: "This sign-in does not say when it ends.",
  none: "This kubeconfig has no sign-in.",
};

/**
 * Until when one folder cluster's sign-in lasts. Only AWS SSO keeps its end
 * where K-Vista can read it; others show a dash, with why on hover.
 */
export function validUntil(c: FolderCluster | undefined, now: Date = new Date()): ValidUntil {
  if (!c) return { text: "—" };
  const s = c.signin;
  const who = s.profile ? `AWS profile ${s.profile}` : "";
  if (s.method !== "aws-sso")
    return { text: "—", detail: [NO_END[s.method] ?? NO_END.other, who, s.note].filter(Boolean).join(" ") };
  if (s.notSignedIn || !s.validUntil)
    return { text: "Not signed in", tone: "critical", detail: [who, s.note].filter(Boolean).join(": ") };
  const at = new Date(s.validUntil);
  const passed = at.getTime() <= now.getTime();
  if (s.renews) {
    const detail = `${who}. The AWS CLI renews this sign-in's token by itself until the SSO session ends; the session's own end is set in IAM Identity Center and is not saved on this machine.`;
    if (passed) return { text: "Renews on next use", sub: "SSO session", detail };
    return { text: shortTime(at, now), sub: "renews by itself", tone: "healthy", detail };
  }
  const detail = `${who}. The AWS SSO sign-in ends then; sign in again after that (aws sso login, or through Wayfinder).`;
  if (passed) return { text: "Expired", sub: shortTime(at, now), tone: "critical", detail };
  const soon = at.getTime() - now.getTime() < 60 * 60 * 1000;
  return { text: shortTime(at, now), sub: soon ? "less than an hour left" : undefined, tone: soon ? "warning" : "healthy", detail };
}

/** Whether any folder cluster's check is still running. */
export function folderChecking(st?: KubeconfigFolderStatus): boolean {
  return Object.values(st?.clusters ?? {}).some((c) => c.check?.state === "checking");
}

/**
 * Whether choosing Open on a folder cluster should first ask Wayfinder to
 * open its tunnel: the cluster's server is on this machine (behind an SSM
 * tunnel) and its last check could not reach this cluster there.
 */
export function needsTunnel(c?: FolderCluster): boolean {
  if (!c?.local || c.active || c.tunnel?.state === "ready") return false;
  return c.check?.state === "failed" && TUNNEL_REASONS.has(c.check.reason ?? "error");
}

/**
 * Failures of a cluster behind a local tunnel that opening its tunnel
 * mends: nothing answers on its port, another cluster's tunnel holds the
 * port (Wayfinder starts every tunnel on 16443 when it is free, and the
 * port stays in the file after the tunnel closes), or no answer at all.
 */
const TUNNEL_REASONS = new Set(["tunnel_closed", "port_shared", "unreachable", "error"]);

/**
 * The sign-in column while K-Vista's request to Wayfinder for this cluster's
 * tunnel is under way or has failed, or undefined to show the sign-in.
 */
export function tunnelStatus(c?: FolderCluster): SigninStatus | undefined {
  const j = c?.tunnel;
  if (!j || c?.active) return undefined;
  if (j.state === "opening")
    return {
      label: "Opening tunnel…",
      tone: "unknown",
      detail: "A Wayfinder window is opening this cluster's tunnel. Keep that window open: closing it closes the tunnel.",
    };
  if (j.state === "failed" && c?.check?.state !== "ok")
    return { label: "Tunnel did not open", tone: "critical", detail: j.message };
  return undefined;
}

/** Longest reason Wayfinder keeps (it cuts longer ones). */
export const REASON_MAX = 200;

/** A reason as Wayfinder would record it: one line, at most 200 characters. */
export function cleanReason(s: string): string {
  return Array.from(s.replace(/[\u0000-\u001f\u007f]/g, " ").replace(/\s+/g, " ").trim())
    .slice(0, REASON_MAX)
    .join("");
}

/** Whether any folder cluster's server is on this machine, behind a tunnel. */
export function hasLocalClusters(st?: KubeconfigFolderStatus): boolean {
  return Object.values(st?.clusters ?? {}).some((c) => c.local);
}

/**
 * The folder clusters whose tunnels are closed, in the page's order, for
 * Open all tunnels.
 */
export function closedTunnels(st?: KubeconfigFolderStatus): string[] {
  if (!st || st.overridden) return [];
  const out: string[] = [];
  for (const f of st.files) {
    if (f.skipped) continue;
    for (const c of f.contexts ?? []) if (needsTunnel(st.clusters?.[c])) out.push(c);
  }
  return out;
}
