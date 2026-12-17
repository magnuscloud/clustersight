import { Fragment, useState } from "react";
import { api } from "../lib/api";
import { age, when } from "../lib/format";
import { timelineRows, SOURCE_STATE_LABEL, TIMELINE_SOURCE_LABEL } from "../lib/timeline";
import type { RCATarget, Timeline as TL, TimelineEntry } from "../lib/types";
import { useApi } from "../lib/useApi";
import { Empty } from "./Page";

const WINDOWS = [1, 7, 30];
const FIRST_ROWS = 60;

/**
 * The "what changed" timeline of a workload: rollouts, restarts, condition
 * changes, events, node and config changes, Prometheus history and cloud
 * account changes, read from the servers when the card opens. Nothing is
 * kept on this machine.
 */
export function TimelineCard({ target }: { target: RCATarget }) {
  const [days, setDays] = useState(7);
  const { data, error, loading, reload } = useApi(
    (s) => api.timeline(target, days, s),
    [target.namespace, target.kind, target.name, days],
    0, // reads cloud history too: refresh on request
  );
  return (
    <div className="card rca-card timeline">
      <div className="row card-head">
        <h2>What changed</h2>
        <div className="row">
          <span className="seg" role="group" aria-label="How far back">
            {WINDOWS.map((d) => (
              <button
                key={d}
                type="button"
                className={d === days ? "active" : ""}
                aria-pressed={d === days}
                onClick={() => setDays(d)}
              >
                {d === 1 ? "1 day" : `${d} days`}
              </button>
            ))}
          </span>
          <button type="button" className="btn btn-small" onClick={reload} disabled={loading}>
            Refresh
          </button>
        </div>
      </div>
      {loading && !data && (
        <p className="muted" role="status">
          <span className="spinner inline" aria-hidden /> Reading rollout history, pods, events and cloud changes from the servers…
        </p>
      )}
      {error && <p className="ctx-error">{error}</p>}
      {data && <TimelineBody tl={data} />}
    </div>
  );
}

function TimelineBody({ tl }: { tl: TL }) {
  const [changesOnly, setChangesOnly] = useState(false);
  const [all, setAll] = useState(false);
  const entries = changesOnly ? tl.entries.filter((e) => e.kind === "change") : tl.entries;
  const rows = timelineRows(entries, tl.since);
  const shown = all ? rows : rows.slice(0, FIRST_ROWS);
  return (
    <>
      <p>
        <strong>{tl.summary}</strong>
      </p>
      {tl.since && (
        <p className="muted small">
          Problem began {tl.sinceAtLeast ? "on or before" : "at"} {when(tl.since)}
          {tl.sinceFrom ? ` (${tl.sinceFrom})` : ""}. Changes in the 6 hours before it are marked.
        </p>
      )}
      <label className="muted small">
        <input type="checkbox" checked={changesOnly} onChange={(e) => setChangesOnly(e.target.checked)} /> Changes only
      </label>
      {rows.length === 0 ? (
        <Empty>Nothing recorded since {when(tl.from)}.</Empty>
      ) : (
        <table className="timeline-table">
          <thead>
            <tr>
              <th>When</th>
              <th>What happened</th>
              <th>Source</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((r, i) =>
              r.marker ? (
                <tr key={`m${i}`} className="timeline-marker">
                  <td>{when(r.marker)}</td>
                  <td colSpan={2}>
                    <strong>Problem began</strong>
                  </td>
                </tr>
              ) : (
                <Fragment key={i}>
                  <EntryRow e={r.entry!} />
                </Fragment>
              ),
            )}
          </tbody>
        </table>
      )}
      {!all && rows.length > FIRST_ROWS && (
        <button type="button" className="btn btn-small" onClick={() => setAll(true)}>
          Show all {rows.length}
        </button>
      )}
      <h3>Where this came from</h3>
      <ul className="timeline-sources">
        {tl.sources.map((s) => (
          <li key={s.name}>
            <span className={`dot dot-${s.state}`} aria-hidden /> <strong>{s.label}</strong>:{" "}
            {SOURCE_STATE_LABEL[s.state] ?? s.state}
            {s.state === "ok" ? ` (${s.entries})` : ""}
            {s.note && <span className="muted small"> {s.note}</span>}
          </li>
        ))}
      </ul>
      {tl.notes && tl.notes.length > 0 && (
        <ul className="muted small">
          {tl.notes.map((n) => (
            <li key={n}>{n}</li>
          ))}
        </ul>
      )}
      <p className="muted small">
        Read from the cluster and cloud just now, covering {when(tl.from)} to {when(tl.generatedAt)}. Nothing is stored
        on this computer. Secret and ConfigMap values are never read out, only when they changed.
      </p>
    </>
  );
}

function EntryRow({ e }: { e: TimelineEntry }) {
  return (
    <tr className={`timeline-${e.kind}${e.suspect ? " suspect" : ""}`}>
      <td className="nowrap" title={e.at}>
        {when(e.at)}
        <div className="muted small">{age(e.at)} ago</div>
      </td>
      <td>
        <span className={`tl-kind tl-${e.kind}`}>{e.kind}</span> {e.title}
        {e.count ? <span className="muted small"> ×{e.count}</span> : null}
        {e.suspect && (
          <span className="chip suspect" title="Changed in the 6 hours before the problem began">
            before the problem
          </span>
        )}
        {(e.object || e.actor) && (
          <div className="muted small">
            {e.object}
            {e.object && e.actor ? " · " : ""}
            {e.actor && `by ${e.actor}`}
            {e.end ? ` · until ${when(e.end)}` : ""}
          </div>
        )}
        {e.detail && <div className="small mono-wrap">{e.detail}</div>}
      </td>
      <td className="muted small">{TIMELINE_SOURCE_LABEL[e.source] ?? e.source}</td>
    </tr>
  );
}
