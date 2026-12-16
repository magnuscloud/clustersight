import { type FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { ApiError, prefetchViews, setup } from "../lib/api";
import { AzureSignIn } from "../components/AzureSignIn";
import { clusterSwitched } from "../lib/cluster";
import {
  closedTunnels,
  folderChecking,
  folderCounts,
  folderInUse,
  hasLocalClusters,
  lockedReason,
  needsTunnel,
  REASON_MAX,
  type SigninTone,
  signinStatus,
  tunnelStatus,
  validUntil,
} from "../lib/kubeFolder";
import type { KubeconfigFolderStatus, TunnelJob } from "../lib/types";
import { useApi } from "../lib/useApi";

/**
 * A folder of kubeconfig files, such as the one Wayfinder writes. While one
 * is set, its clusters are the only ones K-Vista lists. No sign-in here:
 * each file brings its own. K-Vista only reads the files.
 */
export function KubeconfigFolder() {
  const status = useApi((s) => setup.kubeconfigFolder(s), [], 15_000);
  const [saved, setSaved] = useState<KubeconfigFolderStatus>();
  const st = saved ?? status.data;
  useEffect(() => {
    if (status.data) setSaved(undefined); // a fresh read wins
  }, [status.data]);
  // While clusters are being checked, look again every two seconds so each
  // one's sign-in shows as soon as its check ends.
  const checking = folderChecking(st);
  const { reload } = status;
  useEffect(() => {
    if (!checking) return;
    const id = window.setInterval(reload, 2000);
    return () => window.clearInterval(id);
  }, [checking, reload]);

  return (
    <section className="page setup">
      <header className="page-header">
        <div>
          <h1>Kubeconfig folder</h1>
          <p className="muted">
            Point K-Vista at a folder of kubeconfig files, such as the one
            Wayfinder writes, and K-Vista lists only the clusters in it. Your
            own kubeconfig and the clusters set up through AWS sign-in are left
            out until you stop using the folder. There is nothing to sign in to
            here: each file brings its own sign-in. K-Vista only reads the
            files and never changes them.
          </p>
        </div>
      </header>
      {status.error && (
        <div className="alert" role="alert">
          <strong>Could not load the setting.</strong> {status.error}
        </div>
      )}
      {st && (
        <>
          <FolderForm st={st} onSaved={setSaved} />
          {st.folder && <FolderFiles st={st} onChanged={reload} />}
          {st.folder && hasLocalClusters(st) && <WayfinderCard />}
          <AzureSignIn />
          <div className="card step">
            <h2>AWS sign-in and EKS discovery</h2>
            <p className="muted small">
              To sign in with AWS SSO, find EKS clusters in your accounts and set up access, including an SSM bastion
              tunnel for a private cluster, use the AWS setup page. A bastion is optional and set per cluster: clusters
              with a public endpoint need none.
            </p>
            {folderInUse(st) && (
              <p className="muted small">
                While this folder is in use, the clusters you set up there are kept but not listed. Choose Stop using
                it above to see them again.
              </p>
            )}
            <p>
              <Link to="/setup" className="btn">
                Open AWS setup
              </Link>
            </p>
          </div>
          <div className="card step">
            <h2>How it works</h2>
            <ul className="muted small">
              <li>
                Every file directly in the folder is read; subfolders, hidden
                files and files that are not kubeconfigs are skipped.
              </li>
              <li>
                Each cluster is named after its file, so two files that both
                call their cluster <code>default</code> stay apart. A file with
                several contexts gives <code>file/context</code>.
              </li>
              <li>
                Clusters that sign in by running <code>aws</code>,{" "}
                <code>az</code> or <code>gcloud</code> still need that sign-in
                to be valid on this machine.
              </li>
              <li>
                Private clusters that Wayfinder reaches through an SSM tunnel
                answer only while their tunnel is open. When you choose Open on
                one whose tunnel is closed, K-Vista asks Wayfinder to open that
                one cluster's tunnel (
                <code>node wayfinder.cjs kube &lt;account&gt; &lt;cluster&gt;</code>
                ) in a window of its own, waits for it, then connects. Keep
                that window open: closing it closes the tunnel. Production
                accounts ask for a reason first, which Wayfinder records.
              </li>
              <li>
                While a folder is set, only its clusters are listed and
                connected to. Your own kubeconfig (<code>~/.kube/config</code>{" "}
                or <code>KUBECONFIG</code>) and the clusters set up through AWS
                sign-in come back when you choose Stop using it.
              </li>
              <li>
                Without the UI: <code>node kvista.cjs ui --kubeconfig-dir &lt;folder&gt;</code>{" "}
                or the <code>KVISTA_KUBECONFIG_DIR</code> variable. Starting
                with <code>--kubeconfig &lt;file&gt;</code> uses that one file
                instead of the folder for that run.
              </li>
            </ul>
          </div>
        </>
      )}
    </section>
  );
}

function FolderForm({
  st,
  onSaved,
}: {
  st: KubeconfigFolderStatus;
  onSaved: (s: KubeconfigFolderStatus) => void;
}) {
  const [path, setPath] = useState(st.folder);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState<string>();
  useEffect(() => setPath(st.folder), [st.folder]);
  const locked = lockedReason(st);

  const save = async (folder: string) => {
    setError(undefined);
    setWorking(true);
    try {
      const out = await setup.setKubeconfigFolder(folder);
      onSaved(out);
      setPath(out.folder);
      clusterSwitched(); // the cluster list changed
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setWorking(false);
    }
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    void save(path);
  };

  return (
    <div className="card step">
      <h2>Folder</h2>
      <form onSubmit={submit}>
        <div className="form-row">
          <label className="field grow">
            <span>Folder path on this machine</span>
            <input
              value={path}
              disabled={!st.editable || working}
              spellCheck={false}
              autoComplete="off"
              placeholder={
                st.wayfinder ?? "C:\\Users\\you\\.wayfinder\\kubeconfigs"
              }
              onChange={(e) => setPath(e.target.value)}
            />
          </label>
          <button
            type="submit"
            className="btn btn-primary"
            disabled={!st.editable || working || !path.trim() || path === st.folder}
          >
            {working ? "Reading…" : "Use this folder"}
          </button>
          {st.folder && st.editable && (
            <button
              type="button"
              className="btn"
              disabled={working}
              onClick={() => void save("")}
            >
              Stop using it
            </button>
          )}
        </div>
      </form>
      {st.wayfinder && st.editable && st.folder !== st.wayfinder && (
        <p>
          Wayfinder's folder is on this machine:{" "}
          <code>{st.wayfinder}</code>{" "}
          <button
            type="button"
            className="btn btn-small"
            disabled={working}
            onClick={() => void save(st.wayfinder!)}
          >
            Use Wayfinder's folder
          </button>
        </p>
      )}
      <p className="muted small">
        Type or paste the full path (in Windows Explorer, Shift + right-click
        the folder and choose “Copy as path”). <code>~</code> means your home
        folder. The setting is kept for the next start.
      </p>
      {locked && <p className="muted small">{locked}</p>}
      {st.overridden && (
        <p className="muted small">
          K-Vista was started with <code>--kubeconfig {st.overridden}</code>, so
          it uses that file instead of this folder for this run.
        </p>
      )}
      {error && (
        <div className="alert" role="alert">
          {error}
        </div>
      )}
    </div>
  );
}

/** A tunnel K-Vista asked Wayfinder to open, being watched. */
interface Waiting {
  context: string;
  job: TunnelJob;
}

/** Open all tunnels, as it goes. */
interface Batch {
  total: number;
  done: number;
  current?: string;
  failed: { context: string; message: string }[];
  /** Production clusters still waiting for a reason. */
  prod: string[];
  running: boolean;
}

const sleep = (ms: number) => new Promise((r) => window.setTimeout(r, ms));

function FolderFiles({ st, onChanged }: { st: KubeconfigFolderStatus; onChanged: () => void }) {
  const nav = useNavigate();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  // A local cluster whose plain connect failed: offer to open its tunnel.
  const [offer, setOffer] = useState<string>();
  // A production cluster waiting for its reason.
  const [ask, setAsk] = useState<{ context: string; message: string }>();
  const [waiting, setWaiting] = useState<Waiting>();
  const n = folderCounts(st);

  const connect = useCallback(
    async (context: string) => {
      setError(undefined);
      setOffer(undefined);
      setBusy(context);
      try {
        await setup.connect(context);
        clusterSwitched();
        prefetchViews();
        nav("/");
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
        if (st.clusters?.[context]?.local) setOffer(context);
      } finally {
        setBusy(undefined);
      }
    },
    [nav, st.clusters],
  );

  const openTunnel = async (context: string, reason = "") => {
    setError(undefined);
    setOffer(undefined);
    setBusy(context);
    try {
      const job = await setup.openTunnel(context, reason);
      setAsk(undefined);
      setWaiting({ context, job });
      onChanged();
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) setAsk({ context, message: e.message });
      else setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(undefined);
    }
  };

  const open = (context: string) => {
    if (needsTunnel(st.clusters?.[context])) void openTunnel(context);
    else void connect(context);
  };

  // Open all tunnels: one cluster at a time, each waiting for its tunnel
  // before the next starts, so Wayfinder gives each its own local port.
  // Production clusters answer 409 without opening anything; they are
  // gathered and asked one reason for together, then opened with it.
  const [batch, setBatch] = useState<Batch>();
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const closed = closedTunnels(st);
  const openAll = async (list: string[], reason = "") => {
    setError(undefined);
    setOffer(undefined);
    setAsk(undefined);
    const b: Batch = { total: list.length, done: 0, failed: [], prod: [], running: true };
    setBatch({ ...b });
    for (const context of list) {
      if (!alive.current) return;
      b.current = context;
      setBatch({ ...b });
      try {
        let job = await setup.openTunnel(context, reason);
        onChanged();
        while (job.state === "opening" && alive.current) {
          await sleep(1500);
          job = await setup.tunnelJob(context);
        }
        if (job.state === "failed") b.failed.push({ context, message: job.message ?? "The tunnel did not open." });
      } catch (e) {
        if (e instanceof ApiError && e.status === 409 && !reason) b.prod.push(context);
        else b.failed.push({ context, message: e instanceof Error ? e.message : String(e) });
      }
      b.done++;
      setBatch({ ...b });
    }
    b.current = undefined;
    b.running = false;
    if (alive.current) {
      setBatch({ ...b });
      onChanged();
    }
  };

  // Watch the tunnel until Wayfinder has it open, then connect.
  const watching = waiting?.context;
  useEffect(() => {
    if (!watching) return;
    let stop = false;
    const id = window.setInterval(() => {
      setup.tunnelJob(watching).then(
        (job) => {
          if (stop) return;
          if (job.state === "opening") {
            setWaiting({ context: watching, job });
            return;
          }
          setWaiting(undefined);
          onChanged();
          if (job.state === "ready") void connect(watching);
          else setError(job.message ?? "The tunnel did not open.");
        },
        (e: unknown) => {
          if (stop) return;
          setWaiting(undefined);
          setError(e instanceof Error ? e.message : String(e));
        },
      );
    }, 1500);
    return () => {
      stop = true;
      window.clearInterval(id);
    };
  }, [watching, connect, onChanged]);

  const label = (c: string) => {
    if (busy === c) return "Connecting…";
    if (batch?.current === c) return "Opening tunnel…";
    if (waiting?.context === c) return "Waiting for tunnel…";
    return needsTunnel(st.clusters?.[c]) ? "Open tunnel" : "Open";
  };

  return (
    <div className="card step">
      <h2>Clusters in this folder</h2>
      {st.error ? (
        <div className="alert" role="alert">
          {st.error}
        </div>
      ) : (
        <p className="muted small">
          {n.clusters} cluster{n.clusters === 1 ? "" : "s"} from {n.files} file
          {n.files === 1 ? "" : "s"}
          {n.skipped ? `, ${n.skipped} other file${n.skipped === 1 ? "" : "s"} skipped` : ""}
          . {st.overridden
            ? "Not used this run, because a kubeconfig file was given with --kubeconfig."
            : "These are the only clusters on the Clusters page and in the cluster switcher."}
        </p>
      )}
      {(closed.length > 0 || batch) && (
        <div className="form-row">
          <button
            type="button"
            className="btn"
            disabled={!!busy || !!waiting || !!batch?.running || closed.length === 0}
            title="Asks Wayfinder to open each closed tunnel, one after another, each in a window of its own"
            onClick={() => void openAll(closed)}
          >
            {batch?.running ? `Opening ${batch.done + 1} of ${batch.total}…` : `Open all tunnels (${closed.length})`}
          </button>
          {batch?.running && batch.current && (
            <span className="muted small">
              Waiting for {batch.current}. Each tunnel gets a Wayfinder window; keep them open.
            </span>
          )}
        </div>
      )}
      {batch && !batch.running && <BatchResult batch={batch} onClose={() => setBatch(undefined)} />}
      {batch && !batch.running && batch.prod.length > 0 && (
        <ReasonForm
          context={batch.prod.length === 1 ? batch.prod[0] : `${batch.prod.length} production clusters`}
          message={`${batch.prod.join(", ")} ${batch.prod.length === 1 ? "is in a production account" : "are in production accounts"} in Wayfinder, which needs a reason or ticket for every connection. The reason you give is used for ${batch.prod.length === 1 ? "it" : "each of them"}`}
          busy={false}
          onSubmit={(r) => void openAll(batch.prod, r)}
          onCancel={() => setBatch({ ...batch, prod: [] })}
        />
      )}
      {st.files.length > 0 && (
        <table>
          <thead>
            <tr>
              <th>File</th>
              <th>Cluster in K-Vista</th>
              <th>Sign-in</th>
              <th>Valid until</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {st.files.map((f) =>
              f.skipped ? (
                <tr key={f.name}>
                  <td className="mono">{f.name}</td>
                  <td className="muted" colSpan={4}>
                    Skipped: {f.skipped}
                  </td>
                </tr>
              ) : (
                (f.contexts ?? []).map((c, i) => (
                  <tr key={f.name + "/" + c}>
                    <td className="mono">{i === 0 ? f.name : ""}</td>
                    <td>
                      <strong>{c}</strong>
                    </td>
                    <SigninCells st={st} name={c} />
                    <td className="row-actions">
                      <button
                        type="button"
                        className="btn btn-small"
                        disabled={!!busy || !!waiting || !!batch?.running || !!st.overridden}
                        title={
                          needsTunnel(st.clusters?.[c])
                            ? "Asks Wayfinder to open this cluster's tunnel, then connects"
                            : undefined
                        }
                        onClick={() => open(c)}
                      >
                        {label(c)}
                      </button>
                    </td>
                  </tr>
                ))
              ),
            )}
          </tbody>
        </table>
      )}
      {st.files.some((f) => !f.skipped) && (
        <p className="muted small">
          K-Vista checks each cluster in the background, reading only. Valid
          until is when the AWS SSO sign-in ends, read from the AWS CLI's
          sign-in cache on this machine (<code>~/.aws/sso/cache</code>); the
          token <code>aws eks get-token</code> makes from it lasts only 15
          minutes and is renewed as needed. Other sign-ins show a dash; hover
          over a cell for more.
        </p>
      )}
      {waiting && (
        <div className="alert alert-info" role="status">
          <strong>Opening the tunnel for {waiting.context} in Wayfinder.</strong> A Wayfinder window opened on this
          machine. If it asks you to sign in to AWS, finish that there. Keep the window open while you use the
          cluster: closing it closes the tunnel. K-Vista connects as soon as the tunnel answers.
        </div>
      )}
      {ask && (
        <ReasonForm
          context={ask.context}
          message={ask.message}
          busy={busy === ask.context}
          onSubmit={(r) => void openTunnel(ask.context, r)}
          onCancel={() => setAsk(undefined)}
        />
      )}
      {error && (
        <div className="alert" role="alert">
          <strong>Could not connect.</strong> {error}
          {offer && (
            <p>
              <button type="button" className="btn btn-small" disabled={!!busy} onClick={() => void openTunnel(offer)}>
                Open its tunnel in Wayfinder
              </button>
            </p>
          )}
        </div>
      )}
    </div>
  );
}

/** What Open all tunnels did, once it has gone through every cluster. */
function BatchResult({ batch, onClose }: { batch: Batch; onClose: () => void }) {
  const opened = batch.done - batch.failed.length - batch.prod.length;
  return (
    <div className={batch.failed.length ? "alert" : "alert alert-info"} role="status">
      <strong>
        {opened} of {batch.total} tunnel{batch.total === 1 ? "" : "s"} opened.
      </strong>{" "}
      {opened > 0 && "Keep their Wayfinder windows open while you use the clusters, then choose Open on one."}
      {batch.failed.length > 0 && (
        <ul className="small">
          {batch.failed.map((f) => (
            <li key={f.context}>
              <strong>{f.context}:</strong> {f.message}
            </li>
          ))}
        </ul>
      )}
      {batch.prod.length > 0 && <p className="small">The production clusters wait for a reason below.</p>}
      <p>
        <button type="button" className="btn btn-small" onClick={onClose}>
          Close
        </button>
      </p>
    </div>
  );
}

/**
 * Asks for the reason Wayfinder needs before it connects to a production
 * account. K-Vista passes it to Wayfinder as typed; it never makes one up.
 */
function ReasonForm({
  context,
  message,
  busy,
  onSubmit,
  onCancel,
}: {
  context: string;
  message: string;
  busy: boolean;
  onSubmit: (reason: string) => void;
  onCancel: () => void;
}) {
  const [reason, setReason] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (reason.trim()) onSubmit(reason.trim());
  };
  return (
    <div className="card step">
      <h2>Reason for connecting to {context}</h2>
      <p className="muted small">
        {message}. Wayfinder records the reason with the connection and passes it to AWS. K-Vista sends it only to
        Wayfinder.
      </p>
      <form onSubmit={submit}>
        <div className="form-row">
          <label className="field grow">
            <span>Reason or ticket</span>
            <input
              value={reason}
              maxLength={REASON_MAX}
              disabled={busy}
              autoFocus
              autoComplete="off"
              placeholder="CHG-1234 checking failing pods"
              onChange={(e) => setReason(e.target.value)}
            />
          </label>
          <button type="submit" className="btn btn-primary" disabled={busy || !reason.trim()}>
            {busy ? "Asking Wayfinder…" : "Open tunnel"}
          </button>
          <button type="button" className="btn" disabled={busy} onClick={onCancel}>
            Cancel
          </button>
        </div>
      </form>
    </div>
  );
}

/**
 * How K-Vista runs Wayfinder to open tunnels. It finds a running Wayfinder
 * UI by itself; the path field is for when it cannot.
 */
function WayfinderCard() {
  const status = useApi((s) => setup.wayfinder(s), []);
  const [path, setPath] = useState("");
  const [working, setWorking] = useState(false);
  const [error, setError] = useState<string>();
  const w = status.data;
  const save = async (e: FormEvent) => {
    e.preventDefault();
    setError(undefined);
    setWorking(true);
    try {
      await setup.setWayfinderProgram(path);
      status.reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setWorking(false);
    }
  };
  const SOURCE = { saved: "saved here", env: "from KVISTA_WAYFINDER", running: "found from the running Wayfinder UI" };
  return (
    <div className="card step">
      <h2>Wayfinder</h2>
      <p className="muted small">
        To open a closed tunnel, K-Vista runs Wayfinder's own <code>kube</code> command for the cluster you open, in a
        window of its own. It opens that one cluster only.
      </p>
      {w?.program ? (
        <p className="small">
          Using <code>{w.program.script}</code> ({SOURCE[w.program.source]}), with Wayfinder's files in{" "}
          <code>{w.program.home}</code>.
        </p>
      ) : (
        w?.error && <p className="small tone-text-warn">{w.error}</p>
      )}
      <form onSubmit={save}>
        <div className="form-row">
          <label className="field grow">
            <span>Path of wayfinder.cjs (only if K-Vista cannot find it)</span>
            <input
              value={path}
              disabled={working}
              spellCheck={false}
              autoComplete="off"
              placeholder={w?.saved ?? "C:\\Users\\you\\wayfinder\\wayfinder.cjs"}
              onChange={(e) => setPath(e.target.value)}
            />
          </label>
          <button type="submit" className="btn" disabled={working || !path.trim()}>
            {working ? "Checking…" : "Save"}
          </button>
        </div>
      </form>
      {error && (
        <div className="alert" role="alert">
          {error}
        </div>
      )}
    </div>
  );
}

const TONE_TEXT: Record<SigninTone, string> = {
  healthy: "tone-text-ok",
  warning: "tone-text-warn",
  critical: "tone-text-bad",
  unknown: "muted",
};

/** The sign-in and valid-until cells of one folder cluster. */
function SigninCells({ st, name }: { st: KubeconfigFolderStatus; name: string }) {
  const c = st.clusters?.[name];
  const now = new Date();
  const until = validUntil(c, now);
  const status = st.overridden
    ? { label: "Not used this run", tone: "unknown" as const, detail: undefined }
    : (tunnelStatus(c) ?? signinStatus(c, now));
  return (
    <>
      <td>
        <span className={`badge badge-${status.tone}`} title={status.detail}>
          {status.label}
        </span>
      </td>
      <td title={until.detail}>
        <span className={until.tone ? TONE_TEXT[until.tone] : "muted"}>{until.text}</span>
        {until.sub && <div className="muted small">{until.sub}</div>}
      </td>
    </>
  );
}
