import { useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Empty, Page } from "../components/Page";
import { StatusBadge } from "../components/StatusBadge";
import { api, findingTarget, rcaPath, reportURL } from "../lib/api";
import { useNamespace } from "../components/Filters";
import { useApi } from "../lib/useApi";
import { ResourceLink } from "../components/ResourceLink";
import { AgeChip, EnvBadge, MarkControl, useShowSystem } from "../components/Triage";
import { useMarks } from "../lib/marks";

/** Problems K-Vista can diagnose, and a form to diagnose any workload. */
export function Diagnose() {
  const {
    data: h,
    error,
    loading,
    refreshedAt,
    reload,
  } = useApi((s) => api.health(s), [], 30_000, ["pods", "deployments", "jobs"]);
  const [ns, setNs] = useNamespace();
  const [showSystem, setShowSystem] = useShowSystem();
  const marks = useMarks(h?.context);
  const [showStale, setShowStale] = useState(false);
  const found = (h?.findings ?? [])
    .flatMap((f) => {
      const t = findingTarget(f);
      return t ? [{ f, t }] : [];
    })
    .sort((a, b) => (b.f.impact ?? 0) - (a.f.impact ?? 0));
  const hiddenBy = (f: (typeof found)[number]["f"]) =>
    (f.system && !showSystem ? "system" : f.stale && !showStale ? "stale" : marks.mode(f.group ?? "") === "suppress" ? "suppressed" : "");
  const all = found.filter(({ f }) => !hiddenBy(f));
  const hiddenSystem = found.filter(({ f }) => hiddenBy(f) === "system").length;
  const hiddenStale = found.filter(({ f }) => hiddenBy(f) === "stale").length;
  const hiddenSuppressed = found.filter(({ f }) => hiddenBy(f) === "suppressed").length;
  const problems = ns ? all.filter(({ t }) => t.namespace === ns) : all;
  // Every namespace, with how many failing workloads it has.
  const counts = new Map<string, number>();
  for (const { t } of all) counts.set(t.namespace, (counts.get(t.namespace) ?? 0) + 1);
  const names = Array.from(new Set([...(h?.namespaces.map((n) => n.name) ?? []), ...(ns ? [ns] : [])])).sort();
  return (
    <Page
      title="Root-cause analysis"
      subtitle="Evidence-based diagnosis: logs, events, status, rollout diff and related objects"
      loading={loading}
      error={error}
      refreshedAt={refreshedAt}
      onRefresh={reload}
      actions={
        <>
          <label className="field">
            <span>Namespace</span>
            <select value={ns} onChange={(e) => setNs(e.target.value)}>
              <option value="">All namespaces ({all.length})</option>
              {names.map((n) => (
                <option key={n} value={n}>
                  {n} ({counts.get(n) ?? 0})
                </option>
              ))}
            </select>
          </label>
          <label className="check" title="Show kube-* and *-system namespaces, hidden by default">
            <input type="checkbox" checked={showSystem} onChange={(e) => setShowSystem(e.target.checked)} /> System namespaces
          </label>
          <a className="btn" href={reportURL("md")} download>
            Report (Markdown)
          </a>
          <a className="btn btn-primary" href={reportURL("pdf")} download>
            Report (PDF)
          </a>
        </>
      }
    >
      <div className="card">
        <h2>Failing workloads{ns ? ` in ${ns}` : ""}</h2>
        {h && problems.length === 0 ? (
          <Empty>{ns ? `No failing workloads in ${ns}.` : "No failing workloads."} Diagnose any workload below.</Empty>
        ) : (
          <table>
            <thead>
              <tr>
                <th>Severity</th>
                <th>Workload</th>
                <th>Symptom</th>
                <th />
                <th />
              </tr>
            </thead>
            <tbody>
              {problems.map(({ f, t }) => (
                <tr
                  key={`${t.kind}/${t.namespace}/${t.name}`}
                  className={f.group && marks.mode(f.group) === "ack" ? "marked" : undefined}
                >
                  <td>
                    <StatusBadge status={f.severity} /> <EnvBadge env={f.env} title={h?.envRule} />
                  </td>
                  <td>
                    <span className="muted">{t.kind}</span>{" "}
                    <ResourceLink kind={t.kind} namespace={t.namespace} name={t.name}>
                      {t.namespace}/{t.name}
                    </ResourceLink>
                  </td>
                  <td>
                    {f.message} <AgeChip since={f.since} atLeast={f.sinceAtLeast} from={f.sinceFrom} />
                  </td>
                  <td>
                    <Link className="btn btn-small btn-primary" to={rcaPath(t)}>
                      Diagnose
                    </Link>
                  </td>
                  <td>{f.group && <MarkControl marks={marks} k={f.group} label={`${t.kind} ${t.namespace}/${t.name}`} />}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {(hiddenSystem > 0 || hiddenStale > 0 || hiddenSuppressed > 0) && (
          <p className="muted small">
            Hidden:{" "}
            {[
              hiddenSystem > 0 && `${hiddenSystem} in system namespaces`,
              hiddenStale > 0 && `${hiddenStale} stale (failed more than a week ago, or suspended)`,
              hiddenSuppressed > 0 && `${hiddenSuppressed} suppressed`,
            ]
              .filter(Boolean)
              .join(", ")}
            .{" "}
            {hiddenStale > 0 && (
              <button type="button" className="linkish" onClick={() => setShowStale(true)}>
                Show stale
              </button>
            )}
          </p>
        )}
      </div>
      <DiagnoseForm />
      <p className="muted small">
        K-Vista runs deterministic rules against the evidence and cites it for
        every cause; when nothing matches it says "unknown". No AI model is
        used, nothing in the cluster is changed, and Secret values are never
        read.
      </p>
    </Page>
  );
}

function DiagnoseForm() {
  const nav = useNavigate();
  const [ns, setNs] = useState("default");
  const [kind, setKind] = useState("Deployment");
  const [name, setName] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (name.trim())
      nav(
        rcaPath({ namespace: ns.trim() || "default", kind, name: name.trim() }),
      );
  };
  return (
    <form className="card rca-card" onSubmit={submit}>
      <h2>Diagnose a workload</h2>
      <div className="form-row">
        <label className="field">
          Namespace
          <input value={ns} onChange={(e) => setNs(e.target.value)} />
        </label>
        <label className="field">
          Kind
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            {[
              "Deployment",
              "StatefulSet",
              "DaemonSet",
              "Job",
              "CronJob",
              "Pod",
            ].map((k) => (
              <option key={k}>{k}</option>
            ))}
          </select>
        </label>
        <label className="field">
          Name
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="payment-service"
          />
        </label>
        <button
          type="submit"
          className="btn btn-primary"
          disabled={!name.trim()}
        >
          Diagnose
        </button>
      </div>
    </form>
  );
}
