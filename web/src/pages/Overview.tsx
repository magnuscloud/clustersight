import { useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Page } from "../components/Page";
import { StatusBadge } from "../components/StatusBadge";
import { FixFirst, HealthGroups, MarkControl, MarkedList, useShowSystem } from "../components/Triage";
import { useMarks } from "../lib/marks";
import { api, reportURL } from "../lib/api";
import { fixFirst, healthGroups } from "../lib/triage";
import type { AssessReport } from "../lib/types";
import { useApi } from "../lib/useApi";
import { useChanged } from "../lib/useChanged";

function Stat({
  label,
  value,
  detail,
  tone,
}: {
  label: string;
  value: number | string;
  detail?: string;
  tone?: string;
}) {
  return (
    <div className={`stat ${tone ?? ""}`}>
      <span className="stat-label">{label}</span>
      <span className="stat-value">{value}</span>
      {detail && <span className="stat-detail">{detail}</span>}
    </div>
  );
}

export function Overview() {
  const {
    data: h,
    error,
    loading,
    refreshedAt,
    reload,
  } = useApi((s) => api.health(s), [], 30_000, [
    "nodes",
    "pods",
    "deployments",
    "jobs",
    "volumes",
  ]);
  const changedFindings = useChanged(
    h?.findings,
    (f) => `${f.kind}/${f.name}`,
    (f) => `${f.severity}|${f.message}`,
  );
  const info = useApi((s) => api.info(s), [], 60_000);
  const assessOn = !!info.data?.assess;
  const [showSystem, setShowSystem] = useShowSystem();
  const assess = useApi((s) => (assessOn ? api.assess(showSystem, s) : Promise.resolve(undefined)), [assessOn, showSystem], 120_000);
  const marks = useMarks(h?.context);
  const [params, setParams] = useSearchParams();
  const openGroup = params.get("group") ?? undefined;
  const toggle = (key: string) => {
    const next = new URLSearchParams(params);
    if (openGroup === key) next.delete("group");
    else next.set("group", key);
    setParams(next, { replace: true });
  };
  const [all, setAll] = useState(false);
  const allGroups = h ? healthGroups(h) : [];
  const systemGroups = allGroups.filter((g) => g.system);
  const groups = allGroups.filter((g) => (showSystem || !g.system) && marks.mode(g.key) !== "suppress");
  const top = fixFirst(h, assess.data, { system: showSystem, hidden: (k) => !!marks.mode(k) });
  const changedNs = useChanged(
    h?.namespaces,
    (n) => n.name,
    (n) => `${n.status}|${n.unhealthyPods}|${n.pods}`,
  );

  return (
    <Page
      title="Cluster health"
      subtitle={h ? `${h.context} · ${h.server}` : undefined}
      loading={loading}
      error={error}
      refreshedAt={refreshedAt}
      onRefresh={reload}
      actions={
        <>
          <label className="check" title="Show kube-* and *-system namespaces, hidden by default">
            <input type="checkbox" checked={showSystem} onChange={(e) => setShowSystem(e.target.checked)} /> System namespaces
            {!showSystem && systemGroups.length > 0 ? ` (${systemGroups.length} hidden)` : ""}
          </label>
          <a className="btn" href={reportURL("md")} download>
            Export Markdown
          </a>
          <a className="btn" href={reportURL("pdf")} download>
            Export PDF
          </a>
        </>
      }
    >
      {h && (
        <>
          <div className="stats">
            <Stat
              label="Overall"
              value={h.status}
              tone={`tone-${h.status.toLowerCase()}`}
              detail={`${groups.length} issues · ${h.findings.length} findings`}
            />
            {h.unreadable?.includes("nodes") ? (
              <Stat
                label="Nodes ready"
                value="—"
                detail="not readable with these credentials"
              />
            ) : (
              <Stat
                label="Nodes ready"
                value={`${h.nodes.ready}/${h.nodes.total}`}
                detail={`${h.nodes.pressure} under pressure · ${h.nodes.cordoned} cordoned`}
                tone={h.nodes.notReady ? "tone-critical" : undefined}
              />
            )}
            <Stat
              label="Pods unhealthy"
              value={h.pods.unhealthy}
              detail={`${h.pods.running} running · ${h.pods.pending} pending · ${h.pods.restarts} restarts`}
              tone={h.pods.unhealthy ? "tone-warning" : undefined}
            />
            <Stat
              label="Deployments available"
              value={`${h.deployments.available}/${h.deployments.total}`}
              detail={`${h.deployments.degraded} degraded · ${h.deployments.unavailable} down`}
              tone={
                h.deployments.unavailable
                  ? "tone-critical"
                  : h.deployments.degraded
                    ? "tone-warning"
                    : undefined
              }
            />
            {h.jobs && h.jobs.total + h.jobs.cronJobs > 0 && (
              <Stat
                label="Jobs failed"
                value={h.jobs.failed}
                detail={`${h.jobs.active} active · ${h.jobs.succeeded} done · ${h.jobs.cronJobs} CronJobs`}
                tone={h.jobs.failed ? "tone-warning" : undefined}
              />
            )}
            {h.volumes && h.volumes.total > 0 && (
              <Stat
                label="Volume claims bound"
                value={`${h.volumes.bound}/${h.volumes.total}`}
                detail={`${h.volumes.pending} pending · ${h.volumes.lost} lost`}
                tone={
                  h.volumes.lost
                    ? "tone-critical"
                    : h.volumes.pending
                      ? "tone-warning"
                      : undefined
                }
              />
            )}
            <Stat
              label="Warning events"
              value={h.warningEvents}
              tone={h.warningEvents ? "tone-warning" : undefined}
            />
          </div>
          {h.unreadable && h.unreadable.length > 0 && (
            <div className="alert" role="note">
              K-Vista may not read <strong>{h.unreadable.join(", ")}</strong> with
              these credentials, so they are not assessed.
            </div>
          )}

          <FixFirst
            items={top}
            envRule={h.envRule}
            loading={assessOn && !assess.data && !assess.error}
            actions={(i) => <MarkControl marks={marks} k={i.key} label={i.title} />}
          />

          <MarkedList marks={marks} />

          <AssessSummary data={assess.data} />

          <div className="grid-2">
            <div className="card">
              <div className="row card-head">
                <h2>Findings by root cause</h2>
                <span className="muted small">
                  {groups.length} issues · {h.findings.length} findings
                </span>
              </div>
              <HealthGroups
                h={h}
                groups={groups}
                open={openGroup}
                onToggle={toggle}
                changed={changedFindings}
                dim={(g) => marks.mode(g.key) === "ack"}
                actions={(g) => <MarkControl marks={marks} k={g.key} label={g.count === 1 ? `${h.findings[g.members[0]]?.kind} ${h.findings[g.members[0]]?.name}` : g.title} />} limit={all || groups.findIndex((g) => g.key === openGroup) >= 25 ? undefined : 25} />
              {groups.length > 25 && (
                <button type="button" className="btn btn-small" onClick={() => setAll(!all)}>
                  {all ? "Show the top 25" : `Show all ${groups.length}`}
                </button>
              )}
              {!showSystem && systemGroups.length > 0 && (
                <p className="muted small">
                  {systemGroups.length} issues in system namespaces (kube-*, *-system) are hidden
                  {systemGroups.some((g) => g.severity === "Critical") ? ", some of them critical" : ""}.{" "}
                  <button type="button" className="linkish" onClick={() => setShowSystem(true)}>
                    Show them
                  </button>
                </p>
              )}
              {allGroups.some((g) => g.stale) && (
                <p className="muted small">
                  Stale: failures more than a week old that nothing has retried, and suspended CronJobs. They rank low and do not set the
                  cluster's status.
                </p>
              )}
            </div>
            <div className="card">
              <h2>Namespaces</h2>
              <table>
                <thead>
                  <tr>
                    <th>Namespace</th>
                    <th>Status</th>
                    <th className="num">Pods</th>
                    <th className="num">Unhealthy</th>
                    <th className="num">Deployments</th>
                  </tr>
                </thead>
                <tbody>
                  {h.namespaces.map((n) => (
                    <tr
                      key={n.name}
                      className={changedNs.has(n.name) ? "changed" : ""}
                    >
                      <td>
                        <Link to={`/pods?ns=${encodeURIComponent(n.name)}`}>
                          {n.name}
                        </Link>
                      </td>
                      <td>
                        <StatusBadge status={n.status} />
                      </td>
                      <td className="num">{n.pods}</td>
                      <td className="num">{n.unhealthyPods}</td>
                      <td className="num">{n.deployments}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </>
      )}
    </Page>
  );
}

/** The assessment at a glance, linking to the Networking and Security pages. */
function AssessSummary({ data }: { data?: AssessReport }) {
  if (!data) return null;
  const pages: Record<string, string> = { network: "/network", security: "/security", config: "/security" };
  return (
    <div className="card assess-summary">
      <h2>Assessment</h2>
      <div className="assess-areas">
        {data.areas.map((a) => (
          <Link key={a.area} to={pages[a.area]} className="assess-area">
            <strong>{a.title}</strong>
            <span>
              {a.counts.high > 0 && <StatusBadge status="critical" label={`${a.counts.high} high`} />}
              {a.counts.medium > 0 && <StatusBadge status="warning" label={`${a.counts.medium} medium`} />}
              {a.counts.low > 0 && <StatusBadge status="unknown" label={`${a.counts.low} low`} />}
              {a.counts.high + a.counts.medium + a.counts.low === 0 && <StatusBadge status="healthy" label="all passed" />}
            </span>
            <span className="muted small">
              {a.issues ? `${a.issues.high + a.issues.medium + a.issues.low} issues · ` : ""}
              {a.counts.high + a.counts.medium + a.counts.low} findings · {a.passed} of {a.checks} checks passed
            </span>
          </Link>
        ))}
      </div>
    </div>
  );
}
