import { Fragment, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { findingTarget, rcaPath } from "../lib/api";
import { DURATIONS, type Marks } from "../lib/marks";
import { issueAge, when } from "../lib/format";
import { ENV_LABEL, healthDetail, type FixItem } from "../lib/triage";
import type { ClusterHealth, Env, Finding, FindingGroup } from "../lib/types";
import { Empty } from "./Page";
import { ResourceLink } from "./ResourceLink";
import { StatusBadge } from "./StatusBadge";

/** prod / non-prod / unclear, as a small tag. */
export function EnvBadge({ env, title }: { env?: Env; title?: string }) {
  const e = env ?? "";
  const label = e === "prod" ? "prod" : e === "nonprod" ? "non-prod" : "env?";
  return (
    <span className={`env env-${e || "unknown"}`} title={title ? `${ENV_LABEL[e]}. ${title}` : ENV_LABEL[e]}>
      {label}
    </span>
  );
}

/** The 0 to 100 impact score. */
export function Impact({ value }: { value: number }) {
  const tone = value >= 70 ? "critical" : value >= 45 ? "warning" : "unknown";
  return (
    <span className={`impact impact-${tone}`} title="Impact from 0 to 100: severity, production or not, kind of problem, how many objects share it, and age">
      {value}
    </span>
  );
}

/** How long a problem has existed, from the server's own timestamps. */
export function AgeChip({ since, atLeast, from }: { since?: string; atLeast?: boolean; from?: string }) {
  const a = issueAge(since, atLeast);
  if (!a) return null;
  const why = from ? ` (${from})` : "";
  const title = atLeast
    ? `Started on or before ${when(since)}${why}. The cluster's record goes back no further.`
    : `Started ${when(since)}${why}`;
  return (
    <span className="chip age" title={title}>
      for {a}
    </span>
  );
}

/** The top issues to fix, across health and the assessment. */
export function FixFirst({
  items,
  envRule,
  loading,
  actions,
  footer,
}: {
  items: FixItem[];
  envRule?: string;
  loading?: boolean;
  actions?: (i: FixItem) => ReactNode;
  footer?: ReactNode;
}) {
  return (
    <div className="card fix-first">
      <div className="row card-head">
        <h2>Fix first</h2>
        <span className="muted small">Top {items.length || 10} by impact, across health and the assessment</span>
      </div>
      {items.length === 0 ? (
        <Empty>{loading ? "Ranking findings…" : "Nothing to fix right now."}</Empty>
      ) : (
        <ol className="fix-list">
          {items.map((i) => (
            <li key={i.key} className="fix-item">
              <Impact value={i.impact} />
              <div className="fix-body">
                <div className="fix-title">
                  <StatusBadge status={i.tone} label={i.severity} /> <EnvBadge env={i.env} title={envRule} />{" "}
                  <Link to={i.link}>{i.title}</Link>{" "}
                  <AgeChip since={i.since} atLeast={i.sinceAtLeast} from={i.sinceFrom} />
                </div>
                <div className="muted small">{i.detail}</div>
              </div>
              {actions && <div className="fix-actions">{actions(i)}</div>}
            </li>
          ))}
        </ol>
      )}
      {footer}
    </div>
  );
}

function FindingRow({ f }: { f: Finding }) {
  const i = f.name.indexOf("/");
  const t = findingTarget(f);
  return (
    <>
      <span className="muted">{f.kind}</span>{" "}
      {i < 0 ? (
        <ResourceLink kind={f.kind} name={f.name} />
      ) : (
        <ResourceLink kind={f.kind} namespace={f.name.slice(0, i)} name={f.name.slice(i + 1)}>
          {f.name}
        </ResourceLink>
      )}
      {" "}
      <AgeChip since={f.since} atLeast={f.sinceAtLeast} from={f.sinceFrom} />
      {f.stale && <span className="chip" title="An old failure nothing waits on">stale</span>}
      <div>{f.message}</div>
      {f.evidence && f.evidence.length > 0 && (
        <ul className="evidence">
          {f.evidence.map((e) => (
            <li key={e}>{e}</li>
          ))}
        </ul>
      )}
      {t && (
        <Link className="diag-link" to={rcaPath(t)}>
          Find root cause →
        </Link>
      )}
    </>
  );
}

/** Health findings as groups, each expandable to its objects. */
export function HealthGroups({
  h,
  groups,
  open,
  onToggle,
  changed,
  actions,
  limit,
  dim,
}: {
  dim?: (g: FindingGroup) => boolean;
  h: ClusterHealth;
  groups: FindingGroup[];
  open?: string;
  onToggle: (key: string) => void;
  changed?: Set<string>;
  actions?: (g: FindingGroup) => ReactNode;
  limit?: number;
}) {
  if (groups.length === 0) return <Empty>No problems detected.</Empty>;
  const shown = limit ? groups.slice(0, limit) : groups;
  return (
    <table className="groups">
      <thead>
        <tr>
          <th>Impact</th>
          <th>Severity</th>
          <th>Issue</th>
          {actions && <th />}
        </tr>
      </thead>
      <tbody>
        {shown.map((g) => {
          const isOpen = open === g.key || g.count === 1;
          const first = h.findings[g.members[0]];
          const hot = g.members.some((m) => changed?.has(`${h.findings[m]?.kind}/${h.findings[m]?.name}`));
          return (
            <Fragment key={g.key}>
              <tr className={`${hot ? "changed" : ""}${g.stale ? " stale" : ""}${dim?.(g) ? " marked" : ""}${g.count > 1 ? " clickable" : ""}`} onClick={g.count > 1 ? () => onToggle(g.key) : undefined}>
                <td>
                  <Impact value={g.impact} />
                </td>
                <td>
                  <StatusBadge status={g.severity} /> <EnvBadge env={g.env} />
                </td>
                <td>
                  {g.count === 1 && first ? (
                    <FindingRow f={first} />
                  ) : (
                    <>
                      <strong>{g.title}</strong> <AgeChip since={g.since} atLeast={g.sinceAtLeast} from="the oldest problem in the group" />{" "}
                      <span className="muted small">{isOpen ? "▾" : "▸"}</span>
                      <div className="muted small">{healthDetail(g, h)}</div>
                    </>
                  )}
                </td>
                {actions && <td onClick={(e) => e.stopPropagation()}>{actions(g)}</td>}
              </tr>
              {isOpen && g.count > 1 && (
                <tr className="detail">
                  <td colSpan={actions ? 4 : 3}>
                    <ul className="members">
                      {g.members.map((m) => (
                        <li key={m}>
                          <StatusBadge status={h.findings[m].severity} /> <FindingRow f={h.findings[m]} />
                        </li>
                      ))}
                    </ul>
                  </td>
                </tr>
              )}
            </Fragment>
          );
        })}
      </tbody>
    </table>
  );
}

/** Acknowledge or suppress an issue for a while, or undo it. */
export function MarkControl({ marks, k, label }: { marks: Marks; k: string; label: string }) {
  const m = marks.marks[k];
  if (m) {
    const until = m.until ? `until ${new Date(m.until).toLocaleDateString()}` : "until undone";
    return (
      <span className="mark">
        <span className="chip" title={`Since ${new Date(m.at).toLocaleString()}`}>
          {m.mode === "ack" ? "Acknowledged" : "Suppressed"} {until}
        </span>
        <button type="button" className="btn btn-small" onClick={() => marks.clear(k)}>
          Undo
        </button>
      </span>
    );
  }
  return (
    <select
      className="mark-select"
      aria-label="Acknowledge or suppress"
      title="Acknowledge keeps it listed but out of Fix first; suppress hides it. Kept in this browser only."
      value=""
      onChange={(e) => {
        const [mode, days] = e.target.value.split(":");
        if (mode === "ack" || mode === "suppress") marks.set(k, mode, days ? Number(days) : undefined, label);
      }}
    >
      <option value="">Acknowledge…</option>
      <optgroup label="Acknowledge (keep listed, leave out of Fix first)">
        {DURATIONS.map((d) => (
          <option key={`a${d.label}`} value={`ack:${d.days ?? ""}`}>
            Acknowledge for {d.label}
          </option>
        ))}
      </optgroup>
      <optgroup label="Suppress (hide)">
        {DURATIONS.map((d) => (
          <option key={`s${d.label}`} value={`suppress:${d.days ?? ""}`}>
            Suppress for {d.label}
          </option>
        ))}
      </optgroup>
    </select>
  );
}

/** The acknowledged and suppressed issues of this cluster, to undo. */
export function MarkedList({ marks }: { marks: Marks }) {
  const entries = Object.entries(marks.marks).sort((a, b) => a[1].label.localeCompare(b[1].label));
  if (entries.length === 0) return null;
  return (
    <details className="card marked-list">
      <summary>
        <h2>
          Acknowledged and suppressed ({entries.length}) <span className="muted small">kept in this browser only</span>
        </h2>
      </summary>
      <ul className="members">
        {entries.map(([k, m]) => (
          <li key={k}>
            {m.label} <MarkControl marks={marks} k={k} label={m.label} />
          </li>
        ))}
      </ul>
    </details>
  );
}

/** Whether to show system namespaces, remembered in this browser. */
export function useShowSystem(): [boolean, (v: boolean) => void] {
  const [v, setV] = useState(() => {
    try {
      return globalThis.localStorage?.getItem("kvista.showSystem") === "1";
    } catch {
      return false;
    }
  });
  return [
    v,
    (x: boolean) => {
      setV(x);
      try {
        globalThis.localStorage?.setItem("kvista.showSystem", x ? "1" : "0");
      } catch {
        // not remembered
      }
    },
  ];
}
