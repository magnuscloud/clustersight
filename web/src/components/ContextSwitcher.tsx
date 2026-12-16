import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { prefetchViews, setup } from "../lib/api";
import { clusterSwitched } from "../lib/cluster";
import { useApi } from "../lib/useApi";

/**
 * Topbar picker for the kubeconfig context K-Vista is connected to. It lists
 * only clusters that are signed in (the one connected now, or one whose
 * background check reached its API server). Others stay reachable from the
 * kubeconfig folder page.
 */
export function ContextSwitcher({ active }: { active?: string }) {
  const { data, reload } = useApi((s) => setup.contexts(s), [active], 60_000);
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const all = data?.contexts ?? [];
  const contexts = all.filter((c) => c.authenticated || c.name === active);
  const checking = all.some((c) => c.check?.state === "checking");
  // While checks run, look again every two seconds so clusters appear as
  // soon as they sign in.
  useEffect(() => {
    if (!checking) return;
    const id = window.setInterval(reload, 2000);
    return () => window.clearInterval(id);
  }, [checking, reload]);
  if (all.length === 0) return null;
  if (contexts.length === 0)
    return (
      <span className="ctx-switch muted small">
        {checking ? "Checking clusters…" : "No signed-in clusters. "}
        {!checking && <Link to="/kubeconfigs">Add or sign in to a cluster</Link>}
      </span>
    );

  const pick = async (name: string) => {
    setError(undefined);
    setBusy(name);
    try {
      await setup.connect(name);
      // Re-fetch every view for the new cluster in place, no page reload.
      clusterSwitched();
      prefetchViews();
      setBusy(undefined);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(undefined);
    }
  };

  return (
    <span className="ctx-switch">
      <select
        aria-label="Cluster context"
        value={busy ?? active ?? ""}
        disabled={!!busy}
        onChange={(e) => void pick(e.target.value)}
        title={error}
      >
        {!active && <option value="">Pick a cluster…</option>}
        {contexts.map((c) => (
          <option key={c.name} value={c.name}>
            {c.name}
            {c.access === "ssm" ? " (SSM tunnel)" : ""}
          </option>
        ))}
      </select>
      {busy && (
        <span className="muted small">
          Connecting
          {contexts.find((c) => c.name === busy)?.access === "ssm"
            ? " through the SSM tunnel"
            : ""}
          …
        </span>
      )}
      {error && (
        <span className="ctx-error" role="alert">
          {error}
        </span>
      )}
    </span>
  );
}
