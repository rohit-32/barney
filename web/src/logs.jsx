import { useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { api } from "./api";
import { useApp } from "./ctx";
import { Btn } from "./ui";

const SOURCES = ["", "audit", "http", "auth", "worker", "assistant", "system", "service", "mail", "llm"];
const LEVELS = ["", "info", "warn", "error"];
const RANGES = [
  ["1h", "Last hour"],
  ["24h", "Last 24h"],
  ["7d", "Last 7 days"],
  ["all", "All time"]
];

function sinceFor(range) {
  if (range === "all") return "";
  const minutes = { "1h": 60, "24h": 1440, "7d": 10080 }[range] || 1440;
  return new Date(Date.now() - minutes * 60_000).toISOString();
}

function levelClass(level) {
  if (level === "error") return "tag bad";
  if (level === "warn") return "tag warn";
  if (level === "info") return "tag ok";
  return "tag";
}

function prettyMeta(raw) {
  try {
    const parsed = JSON.parse(raw || "{}");
    if (!parsed || Object.keys(parsed).length === 0) return "";
    return JSON.stringify(parsed, null, 2);
  } catch {
    return raw || "";
  }
}

function when(at) {
  const d = new Date(at);
  if (Number.isNaN(d.getTime())) return at;
  return d.toLocaleString();
}

export function Logs() {
  const { S, toast } = useApp();
  const [level, setLevel] = useState("");
  const [source, setSource] = useState("");
  const [project, setProject] = useState("");
  const [range, setRange] = useState("24h");
  const [q, setQ] = useState("");
  const [needs, setNeeds] = useState(false);
  const [live, setLive] = useState(true);
  const [expanded, setExpanded] = useState(0);

  const filters = {
    level,
    source,
    project,
    q: q.trim(),
    needs_you: needs ? "true" : ""
  };

  const query = useInfiniteQuery({
    queryKey: ["logs", level, source, project, range, q.trim(), needs],
    queryFn: ({ pageParam }) => api.logs({
      ...filters,
      since: sinceFor(range),
      before_id: pageParam || ""
    }),
    initialPageParam: 0,
    getNextPageParam: (last) => last.next_before_id || undefined,
    refetchInterval: live ? 5000 : false,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
    staleTime: 2000
  });

  const rows = query.data?.pages.flatMap((page) => page.logs || []) || [];
  const names = {};
  for (const p of S.projects || []) names[p.id] = p.name || p.domain || p.id;

  const exportLogs = async () => {
    try {
      await api.exportLogs({ ...filters, since: sinceFor(range) });
      toast("Log export downloaded");
    } catch (err) {
      toast(err.message);
    }
  };

  return (
    <>
      <div className="card pad">
        <div className="chips" style={{ alignItems: "flex-end", flexWrap: "wrap", gap: ".6rem" }}>
          <div className="field" style={{ marginBottom: 0, minWidth: 105 }}>
            <label htmlFor="log-level">Level</label>
            <select id="log-level" value={level} onChange={(e) => setLevel(e.target.value)}>
              {LEVELS.map((v) => <option key={v} value={v}>{v || "All"}</option>)}
            </select>
          </div>
          <div className="field" style={{ marginBottom: 0, minWidth: 120 }}>
            <label htmlFor="log-source">Source</label>
            <select id="log-source" value={source} onChange={(e) => setSource(e.target.value)}>
              {SOURCES.map((v) => <option key={v} value={v}>{v || "All"}</option>)}
            </select>
          </div>
          <div className="field" style={{ marginBottom: 0, minWidth: 150 }}>
            <label htmlFor="log-project">Project</label>
            <select id="log-project" value={project} onChange={(e) => setProject(e.target.value)}>
              <option value="">All</option>
              {(S.projects || []).map((p) => (
                <option key={p.id} value={p.id}>{p.name || p.domain || p.id}</option>
              ))}
            </select>
          </div>
          <div className="field" style={{ marginBottom: 0, minWidth: 130 }}>
            <label htmlFor="log-range">Time</label>
            <select id="log-range" value={range} onChange={(e) => setRange(e.target.value)}>
              {RANGES.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
            </select>
          </div>
          <div className="field" style={{ marginBottom: 0, flex: 1, minWidth: 180 }}>
            <label htmlFor="log-search">Search</label>
            <input id="log-search" value={q} onChange={(e) => setQ(e.target.value)} placeholder="message, event or meta" />
          </div>
          <label className="switch" style={{ marginBottom: ".25rem" }}>
            <input type="checkbox" checked={needs} onChange={(e) => setNeeds(e.target.checked)} /> Needs attention
          </label>
          <label className="switch" style={{ marginBottom: ".25rem" }}>
            <input type="checkbox" checked={live} onChange={(e) => setLive(e.target.checked)} /> Live
          </label>
        </div>
        <div className="rowline" style={{ marginTop: ".75rem" }}>
          <span className="small muted">
            {rows.length} row{rows.length === 1 ? "" : "s"} shown{query.hasNextPage ? " · older available" : ""}
          </span>
          <div className="grow" style={{ flex: 1 }} />
          <Btn className="btn sm" onClick={() => query.refetch()}>Refresh</Btn>
          <Btn className="btn sm" onClick={exportLogs}>Export CSV</Btn>
        </div>
      </div>

      <div className="card" style={{ marginTop: ".9rem", overflowX: "auto" }}>
        {query.isLoading ? (
          <div className="empty">Loading logs…</div>
        ) : query.isError ? (
          <div className="empty">Unable to load logs. {query.error?.message}</div>
        ) : rows.length === 0 ? (
          <div className="empty">No log rows match these filters.</div>
        ) : (
          <table>
            <thead>
              <tr>
                <th /> <th>Time</th> <th>Level</th> <th>Source</th> <th>Event</th>
                <th>Message</th> <th>Project</th> <th>ms</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => {
                const meta = prettyMeta(row.meta);
                const isOpen = expanded === row.id;
                return [
                  <tr
                    key={row.id}
                    onClick={() => meta && setExpanded(isOpen ? 0 : row.id)}
                    style={{ cursor: meta ? "pointer" : "default" }}
                  >
                    <td className="tiny muted" style={{ width: 18 }}>{meta ? (isOpen ? "▾" : "▸") : ""}</td>
                    <td className="tiny mono muted" title={row.at} style={{ whiteSpace: "nowrap" }}>{when(row.at)}</td>
                    <td><span className={levelClass(row.level)}>{row.level}</span></td>
                    <td><span className="tag">{row.source}</span></td>
                    <td className="tiny mono">{row.event || "—"}</td>
                    <td className="small">
                      {row.message}
                      {row.needs_you ? <span className="tag acc" style={{ marginLeft: ".4rem" }}>needs you</span> : null}
                    </td>
                    <td className="tiny">{row.project_id ? (names[row.project_id] || row.project_id) : "—"}</td>
                    <td className="tiny mono muted">{row.duration_ms ? `${row.duration_ms}ms` : "—"}</td>
                  </tr>,
                  isOpen ? (
                    <tr key={`${row.id}-detail`}>
                      <td colSpan="8" style={{ paddingTop: 0 }}>
                        <pre className="tiny mono" style={{ whiteSpace: "pre-wrap", wordBreak: "break-word", margin: 0 }}>
                          {meta}
                          {row.request_id ? `\nrequest_id: ${row.request_id}` : ""}
                          {row.actor ? `\nactor: ${row.actor}` : ""}
                        </pre>
                      </td>
                    </tr>
                  ) : null
                ];
              })}
            </tbody>
          </table>
        )}
      </div>

      {query.hasNextPage ? (
        <div className="rowline" style={{ justifyContent: "center", marginTop: ".9rem" }}>
          <Btn className="btn sm" loading={query.isFetchingNextPage} onClick={() => query.fetchNextPage()}>
            {query.isFetchingNextPage ? "Loading older…" : "Load older"}
          </Btn>
        </div>
      ) : null}
    </>
  );
}
