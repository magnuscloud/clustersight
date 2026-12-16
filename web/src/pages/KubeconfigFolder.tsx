import { type FormEvent, useEffect, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { prefetchViews, setup } from "../lib/api";
import { clusterSwitched } from "../lib/cluster";
import {
  folderChecking,
  folderCounts,
  folderInUse,
  lockedReason,
  type SigninTone,
  signinStatus,
  validUntil,
} from "../lib/kubeFolder";
import type { KubeconfigFolderStatus } from "../lib/types";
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
          {st.folder && <FolderFiles st={st} />}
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
                answer only while their tunnel is open in Wayfinder (
                <code>node wayfinder.cjs kube &lt;account&gt; &lt;cluster&gt;</code>
                ).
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

function FolderFiles({ st }: { st: KubeconfigFolderStatus }) {
  const nav = useNavigate();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const n = folderCounts(st);
  const open = async (context: string) => {
    setError(undefined);
    setBusy(context);
    try {
      await setup.connect(context);
      clusterSwitched();
      prefetchViews();
      nav("/");
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(undefined);
    }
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
                        disabled={!!busy}
                        onClick={() => void open(c)}
                      >
                        {busy === c ? "Connecting…" : "Open"}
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
      {error && (
        <div className="alert" role="alert">
          <strong>Could not connect.</strong> {error}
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
    : signinStatus(c, now);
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
