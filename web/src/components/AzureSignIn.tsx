import { useState } from "react";
import { setup } from "../lib/api";
import { useApi } from "../lib/useApi";
import type { AzureCluster, AzureStatus } from "../lib/types";

/**
 * K-Vista's own Azure sign-in. Choose Sign in, open the page it names, type
 * the code and approve. K-Vista then lists the AKS clusters the account can
 * read and connects to those with Microsoft Entra sign-in. The token is kept
 * in memory only: it is gone when K-Vista stops. Nothing here changes Azure.
 */
export function AzureSignIn() {
  const status = useApi((s) => setup.azure.status(s), [], 3000);
  const [tenant, setTenant] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const run = async (fn: () => Promise<AzureStatus>) => {
    setBusy(true);
    setError(undefined);
    try {
      await fn();
      status.reload();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      status.reload();
    } finally {
      setBusy(false);
    }
  };

  const st = status.data;
  return (
    <div className="card step">
      <h2>Azure sign-in</h2>
      <p className="muted small">
        Sign in with your Microsoft account to list the AKS clusters you can read. K-Vista keeps the sign-in in memory
        only and asks again after a restart. It is separate from the Azure CLI, and clusters that need an Azure CLI
        sign-in still use their kubeconfig in the folder.
      </p>
      {(error || status.error) && (
        <div className="alert" role="alert">
          {error ?? status.error}
        </div>
      )}
      {st?.state === "pending" && st.device && (
        <div className="azure-device">
          <p>
            Open <a href={st.device.verificationUri} target="_blank" rel="noreferrer">{st.device.verificationUri}</a> and
            enter this code:
          </p>
          <p>
            <code className="azure-code">{st.device.userCode}</code>
          </p>
          <p className="muted small">Waiting for you to approve. The code expires {new Date(st.device.expiresAt).toLocaleTimeString()}.</p>
          <button type="button" className="btn" disabled={busy} onClick={() => run(() => setup.azure.cancelLogin())}>
            Cancel
          </button>
        </div>
      )}
      {st?.state !== "pending" && st?.state !== "signedIn" && (
        <div className="azure-start">
          <label className="small">
            Tenant (optional)
            <input
              value={tenant}
              onChange={(e) => setTenant(e.target.value)}
              placeholder="contoso.onmicrosoft.com or a tenant ID"
              aria-label="Azure tenant, optional"
            />
          </label>
          <button type="button" className="btn primary" disabled={busy} onClick={() => run(() => setup.azure.login(tenant))}>
            Sign in to Azure
          </button>
        </div>
      )}
      {st?.state === "signedIn" && (
        <>
          <p className="small">
            Signed in{st.tenant ? ` to ${st.tenant}` : ""}. {st.subscriptions.length} subscription
            {st.subscriptions.length === 1 ? "" : "s"}, {st.clusters.length} AKS cluster{st.clusters.length === 1 ? "" : "s"}.
          </p>
          <ClusterList clusters={st.clusters} />
          <p>
            <button type="button" className="btn" disabled={busy} onClick={() => run(() => setup.azure.refresh())}>
              Refresh
            </button>{" "}
            <button type="button" className="btn" disabled={busy} onClick={() => run(() => setup.azure.logout())}>
              Sign out of Azure
            </button>
          </p>
        </>
      )}
    </div>
  );
}

function ClusterList({ clusters }: { clusters: AzureCluster[] }) {
  if (clusters.length === 0) return <p className="muted small">No AKS clusters found in your subscriptions.</p>;
  return (
    <table className="table">
      <thead>
        <tr>
          <th>Cluster</th>
          <th>Resource group</th>
          <th>Location</th>
          <th>Status</th>
        </tr>
      </thead>
      <tbody>
        {clusters.map((c) => (
          <tr key={c.id}>
            <td>{c.name}</td>
            <td>{c.resourceGroup}</td>
            <td>{c.location ?? ""}</td>
            <td className="small">
              {!c.running
                ? "Stopped"
                : !c.entraAuth
                  ? "Not Entra sign-in"
                  : c.private
                    ? "Private (needs its network)"
                    : "Ready to connect"}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
