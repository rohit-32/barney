import { useEffect, useMemo, useRef, useState } from "react";
import { Btn } from "./ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./api";
import { AppCtx } from "./ctx";
import { Inbox, Leads, Outbox, Sequences, Setup, Signals, Today, discoveryActive } from "./views";
import { Logs } from "./logs.jsx";
import { Settings } from "./settings";
import { ModalRoot } from "./modals";
import Login from "./Login.jsx";
import Chat from "./Chat.jsx";

const NAV = [
  ["today", "Today", "◷"],
  ["leads", "Leads", "◎"],
  ["sequences", "Sequences", "≡"],
  ["outbox", "Outbox", "✉"],
  ["inbox", "Inbox", "↩"],
  ["signals", "Signals", "◈"]
];

const TITLES = {
  today: ["Today", (s) => s.project.name || ""],
  setup: ["Setup", () => "Add a site, review the ICP, connect mailboxes"],
  leads: ["Leads", (s) => `${s.companies.length} companies · ${s.companies.reduce((n, c) => n + c.prospects.length, 0)} prospects`],
  sequences: ["Sequences", (s) => `${s.templates.length} templates · ${s.templates.reduce((n, t) => n + t.enrolled, 0)} enrolled`],
  outbox: ["Outbox", (s) => `${s.outbox.filter((o) => o.status === "draft").length} awaiting approval`],
  inbox: ["Inbox", (s) => `${s.convos.length} conversations · ${s.needsYou} need you`],
  signals: ["Signals", (s) => `${s.signals.filter((x) => x.status === "confirmed").length} confirmed · ${s.signals.filter((x) => x.status === "proposed").length} proposed`],
  logs: ["Logs", () => "Every request, worker run and audit event"],
  settings: ["Settings", () => "Integrations, mailboxes, sending rules"]
};

const VIEWS = {
  today: Today, setup: Setup, leads: Leads, sequences: Sequences,
  outbox: Outbox, inbox: Inbox, signals: Signals, logs: Logs, settings: Settings
};

export default function App() {
  const queryClient = useQueryClient();
  const [view, setView] = useState("setup");
  const [modal, setModal] = useState(null);
  const [toasts, setToasts] = useState([]);
  const [auth, setAuth] = useState("checking");
  const toastID = useRef(0);

  useEffect(() => {
    let alive = true;
    api.refresh()
      .then(() => { if (alive) setAuth("in"); })
      .catch(() => { if (alive) setAuth("out"); });
    const unauthorised = () => setAuth("out");
    window.addEventListener("barney:unauthorized", unauthorised);
    return () => {
      alive = false;
      window.removeEventListener("barney:unauthorized", unauthorised);
    };
  }, []);

  useEffect(() => {
    if (auth === "out" && window.location.pathname !== "/login") {
      window.history.replaceState({}, "", "/login");
    }
    if (auth === "in" && window.location.pathname === "/login") {
      window.history.replaceState({}, "", "/");
    }
  }, [auth]);

  const pushToast = (message) => {
    if (!message) return;
    const id = ++toastID.current;
    setToasts((list) => [...list, { id, message }]);
    setTimeout(() => setToasts((list) => list.filter((t) => t.id !== id)), 3000);
  };

  // The agent runs on a heartbeat and writes in the background, so the view must
  // refresh on its own: poll while the tab is visible and refetch on focus.
  const stateQuery = useQuery({
    queryKey: ["state"],
    queryFn: api.getState,
    enabled: auth === "in",
    refetchInterval: (query) => (query.state.data && discoveryActive(query.state.data) ? 3000 : 15000),
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
    staleTime: 5000
  });
  const S = stateQuery.data;
  const initialised = useRef(false);

  useEffect(() => {
    if (!S || initialised.current) return;
    initialised.current = true;
    if (S.onboarded) setView("today");
  }, [S]);

  const action = useMutation({
    mutationFn: (vars) => api.request(vars.method || "POST", vars.path, vars.body),
    onSuccess: (data, vars) => {
      queryClient.invalidateQueries({ queryKey: ["state"] });
      // Switching or creating a project changes the workspace, so the chat
      // thread belongs to a different database.
      if (vars.path && vars.path.includes("/projects")) {
        queryClient.invalidateQueries({ queryKey: ["chat"] });
      }
      if (vars.message) pushToast(vars.message);
      if (vars.onSuccess) vars.onSuccess(data);
    },
    onError: (error) => {
      queryClient.invalidateQueries({ queryKey: ["state"] });
      pushToast(error.message);
    }
  });

  const act = (vars) => action.mutateAsync(vars).catch(() => null);
  const openModal = (payload) => setModal(payload);
  const closeModal = () => setModal(null);

  const ctx = useMemo(
    () => ({ S, act, busy: action.isPending, toast: pushToast, openModal, closeModal, view, setView }),
    [S, action.isPending, view]
  );

  const signOut = async () => {
    await api.logout();
    queryClient.clear();
    setAuth("out");
  };

  if (auth === "checking") {
    return <div className="empty" style={{ paddingTop: "30vh" }}>Loading Barney…</div>;
  }
  if (auth === "out") {
    return <Login onSuccess={() => setAuth("in")} />;
  }
  if (!S && stateQuery.isLoading) {
    return <div className="empty" style={{ paddingTop: "30vh" }}>Loading Barney…</div>;
  }
  if (!S) {
    return (
      <div className="empty" style={{ paddingTop: "30vh" }}>
        <div><b>API unavailable.</b> {stateQuery.error?.message}</div>
        <Btn className="btn primary" style={{ marginTop: ".8rem" }} onClick={() => stateQuery.refetch()}>Retry</Btn>
      </div>
    );
  }

  const View = VIEWS[view] || Today;
  const [title, crumb] = TITLES[view] || TITLES.today;
  const drafts = S.outbox.filter((o) => o.status === "draft").length;
  const need = S.needsYou;
  const discover = S.discovery || {};
  const discoverBusy = discoveryActive(S);
  const enrich = S.integrations.find((i) => i.name === "ENRICH_API_KEY") || {};
  const credits = (String(enrich.test || "").match(/([\d,.]+)\s*credits/) || [])[1] || "—";

  return (
    <AppCtx.Provider value={ctx}>
      <div className="app">
        <aside className="side">
          <div className="brand">
            <img className="logo" src="/logo.svg" alt="Barney" />
            <div><b>Barney</b><span>self-hosted lead engine</span></div>
          </div>
          <div className="project">
            <div className="plabel">Project</div>
            <select
              className="pselect"
              value={(S.projects || []).find((p) => p.active)?.id || ""}
              onChange={(e) => {
                act({ path: `/projects/${e.target.value}/activate`, message: "Project switched" });
                setView("today");
              }}
            >
              {(S.projects || []).map((p) => (
                <option key={p.id} value={p.id}>{p.name || "Untitled"} — {p.domain || "no site"}</option>
              ))}
            </select>
            <div className="pdom">{S.project.domain || "no site yet"}</div>
            {S.project.description ? <div className="pdesc">{S.project.description}</div> : null}
            <div className="pactions">
              <Btn className="btn ghost sm" onClick={() => openModal({ type: "project-edit" })}>Edit</Btn>
              <Btn className="btn ghost sm" onClick={() => openModal({ type: "project" })}>+ Add</Btn>
            </div>
          </div>
          <nav>
            <div className="grp">Workspace</div>
            {NAV.map(([id, label, icon]) => {
              return (
                <Btn key={id} className={view === id ? "active" : ""} onClick={() => setView(id)}>
                  <span className="ico">{icon}</span>{label}
                  {id === "outbox" && drafts ? <span className="count hot">{drafts}</span> : null}
                  {id === "inbox" && need ? <span className="count hot">{need}</span> : null}
                  {id === "leads" ? <span className="count">{S.companies.length}</span> : null}
                </Btn>
              );
            })}
            <div className="grp">Config</div>
            <Btn className={view === "settings" ? "active" : ""} onClick={() => setView("settings")}><span className="ico">⚙</span>Settings</Btn>
            <Btn className={view === "logs" ? "active" : ""} onClick={() => setView("logs")}><span className="ico">▤</span>Logs</Btn>
            <Btn className={view === "setup" ? "active" : ""} onClick={() => setView("setup")}><span className="ico">✦</span>Setup guide</Btn>
          </nav>
          <div className="sidefoot">
            <div className="row"><span>Mailboxes</span><b>{S.mailboxes.length}</b></div>
            {S.mailboxes.map((m) => (
              <div className="row" key={m.id}>
                <span><span className={`dot ${m.status === "ok" ? "ok" : "warn"}`} />{m.email.split("@")[0]}@…</span>
                <span>{m.allowance}/{m.cap}</span>
              </div>
            ))}
            <div className="row" style={{ marginTop: ".35rem" }}><span>Enrich credits</span><b>{credits}</b></div>
            <div className="row"><span>Today's sends</span><b>{S.sentToday} / {S.sentCap}</b></div>
            <div className="row" style={{ marginTop: ".4rem" }}>
              <Btn className="btn ghost sm" style={{ padding: 0 }} onClick={signOut}>Log out</Btn>
            </div>
          </div>
        </aside>

        <div className="main">
          <div className="topbar">
            <h1>{title}</h1>
            <span className="crumb">{crumb(S)}</span>
            <div className="grow" />
            {discoverBusy ? (
              <span className="tag acc" role="status" title={discover.message || ""}>
                {discover.status === "running"
                  ? `Discovery ${discover.step}/${discover.total || "?"}${discover.kept ? ` · ${discover.kept} kept` : ""}`
                  : discover.status === "retrying" ? "Discovery retrying" : "Discovery queued"}
              </span>
            ) : null}
            <Btn className="btn sm" onClick={() => act({ method: "PUT", path: "/pause", body: { paused: !S.paused, reason: "operator" }, message: S.paused ? "Resumed" : "All work paused — nothing sends, nothing polls" })}>
              {S.paused ? "Resume" : "Pause all"}
            </Btn>
            <Btn className="btn sm" onClick={() => setView("settings")}>Settings</Btn>
          </div>
          <div className="view">
            <View key={view === "setup" ? `setup-${S.setupStep}` : view} />
          </div>
        </div>
      </div>

      <Chat />

      <ModalRoot modal={modal} close={closeModal} />

      <div id="toast">
        {toasts.map((t) => <div className="toast" key={t.id}>{t.message}</div>)}
      </div>
    </AppCtx.Provider>
  );
}
