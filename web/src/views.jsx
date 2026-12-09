import { Fragment, useState } from "react";
import { useApp } from "./ctx";

const splitList = (value) => (Array.isArray(value) ? value : String(value || "").split(","))
  .map((v) => String(v).trim()).filter(Boolean);
const listText = (value) => (Array.isArray(value) ? value.join(", ") : (value || ""));

function Foot({ sending }) {
  return (
    <div className="foot">{`--\n${sending.optout || ""}\n${sending.postal_address || ""}`}</div>
  );
}

// Each step is ticked from the data it owns, never from the wizard position: a
// project saved at step 3 with no mailbox must not show Mailboxes as done.
function Stepper({ step, done = [], onPick }) {
  const names = ["Site", "ICP & offers", "Mailboxes", "Ready"];
  return (
    <div className="steps">
      {names.map((name, i) => (
        <Fragment key={name}>
          <button type="button" className={`st ${i === step ? "on" : ""} ${done[i] ? "done" : ""}`}
            onClick={() => onPick && onPick(i)} disabled={!onPick}
            aria-current={i === step ? "step" : undefined}>
            <span className="num">{done[i] ? "✓" : i + 1}</span>{name}
          </button>
          {i < names.length - 1 ? <span className="bar" /> : null}
        </Fragment>
      ))}
    </div>
  );
}

/* ============================ today ============================ */

export function Today() {
  const { S, setView } = useApp();
  const prospects = S.companies.reduce((n, c) => n + c.prospects.length, 0);
  const verified = S.companies.reduce((n, c) => n + c.prospects.filter((p) => p.status === "verified").length, 0);
  const snoozed = S.convos.filter((c) => c.status === "snoozed").length;
  const running = S.templates.filter((t) => t.on).length;
  const drafts = S.outbox.filter((o) => o.status === "draft").length;
  const checks = [
    { t: "Add your site", d: "We read the site and draft the ICP and offers.", done: S.onboarded || S.siteSet, go: "setup" },
    { t: "Review the ICP", d: "Industries, size, titles, geography and tech triggers.", done: S.onboarded || S.icpSet, go: "setup" },
    { t: "Connect a mailbox", d: "Gmail or Microsoft. Warmup starts on first send.", done: S.mailboxes.length > 0, go: "settings" },
    { t: "Approve the first sequence", d: `${drafts} drafts waiting in the outbox.`, done: S.sentToday > 0, go: "outbox" }
  ];
  const doneN = checks.filter((c) => c.done).length;

  return (
    <>
      <div className="grid g4">
        <div className="stat"><div className="l">Leads</div><div className="v">{S.companies.length}</div><div className="s">{prospects} prospects · {verified} verified</div></div>
        <div className="stat"><div className="l">Sent today</div><div className="v">{S.sentToday}</div><div className="s">of {S.sentCap} allowed across {S.mailboxes.length} mailbox{S.mailboxes.length === 1 ? "" : "es"}</div></div>
        <div className="stat"><div className="l">Replies</div><div className="v">{S.replies}</div><div className="s">{S.needsYou} need you · {snoozed} snoozed</div></div>
        <div className="stat"><div className="l">Awaiting approval</div><div className="v">{drafts}</div><div className="s">{running} sequence{running === 1 ? "" : "s"} running</div></div>
      </div>

      {S.mailboxes.some((m) => !m.dmarc) ? (
        <div className="banner warn" style={{ marginTop: "1rem" }}>
          <b>Deliverability blocker.</b> No DMARC record on the sending domains. Gmail and Microsoft will treat first sends with suspicion, and Yahoo requires it.
          <span className="small">This holds nothing back, but fix it before day 3.</span>
        </div>
      ) : null}

      <div className="split" style={{ marginTop: "1rem" }}>
        <div>
          <h2 className="sec">Getting started <span className="n">{doneN} of 4</span></h2>
          <div className="card">
            {checks.map((item) => (
              <div className={`check ${item.done ? "done" : ""}`} key={item.t}>
                <div className="mk">{item.done ? "✓" : ""}</div>
                <div><div className="t">{item.t}</div><div className="d">{item.d}</div></div>
                {item.done ? null : (
                  <button className="btn sm act" onClick={() => setView(item.go)}>
                    {item.go === "settings" ? "Connect" : "Continue"}
                  </button>
                )}
              </div>
            ))}
          </div>

          <h2 className="sec">Needs you</h2>
          <div className="card">
            {S.convos.filter((c) => c.status === "needs_you").map((c) => (
              <div className="check" key={c.id}>
                <div className="mk">↩</div>
                <div><div className="t">{c.from} · {c.company}</div><div className="d">{c.intent} · reply drafted {c.when}</div></div>
                <button className="btn sm act" onClick={() => setView("inbox")}>Review</button>
              </div>
            ))}
            <div className="check">
              <div className="mk">✉</div>
              <div><div className="t">{drafts} drafts ready</div><div className="d">{S.outbox.filter((o) => o.status === "draft").length} across {running} sequences</div></div>
              <button className="btn sm act" onClick={() => setView("outbox")}>Open outbox</button>
            </div>
          </div>
        </div>

        <div>
          <h2 className="sec">Sequences</h2>
          <div className="card">
            {S.templates.map((t) => (
              <div style={{ padding: ".7rem .85rem", borderBottom: "1px solid var(--border)" }} key={t.id}>
                <div className="rowline spread"><b style={{ fontSize: ".85rem" }}>{t.name}</b><span className={`tag ${t.on ? "ok" : ""}`}>{t.on ? "running" : "paused"}</span></div>
                <div className="small muted">{t.enrolled} enrolled · {t.replyRate} reply rate · {t.steps.length} steps</div>
              </div>
            ))}
            <div style={{ padding: ".6rem .85rem" }}><button className="btn sm" onClick={() => setView("sequences")}>Manage sequences</button></div>
          </div>

          <h2 className="sec">Recent activity</h2>
          <div className="card pad">
            {S.events.length === 0 ? <div className="empty">Nothing has happened yet.</div> : S.events.map(([w, k, t, flag], i) => (
              <div className="evt" key={i}>
                <time>{w === "now" ? "now" : `${w} ago`}</time>
                <span>{t}</span>
                <span className={`tag ${flag ? "acc" : ""}`}>{k}</span>
              </div>
            ))}
          </div>
        </div>
      </div>
    </>
  );
}

/* ============================ setup ============================ */

export function Setup() {
  const { S, act, openModal, setView, toast } = useApp();
  // Facts behind each step, so the stepper shows real progress.
  const stepDone = [
    S.onboarded || S.siteSet,
    S.onboarded || S.icpSet,
    S.mailboxes.length > 0,
    S.onboarded
  ];
  const jump = (i) => setStep(i);
  const [step, setStep] = useState(S.setupStep);
  const [domain, setDomain] = useState(S.project.domain || "");
  const [icp, setIcp] = useState(S.icp);
  const [offers, setOffers] = useState(S.offers);
  const [analysing, setAnalysing] = useState(false);

  const setField = (key, value) => setIcp((prev) => ({ ...prev, [key]: value }));
  const toggleOffer = (id) => setOffers((prev) => prev.map((o) => (o.id === id ? { ...o, on: !o.on } : o)));

  const analyse = async () => {
    if (!domain.trim()) { toast("Enter a site first"); return; }
    setAnalysing(true);
    const result = await act({ path: "/setup/analyse", body: { domain } });
    setAnalysing(false);
    if (!result) return;
    setStep(1);
    toast("Reading the site — ICP and offers drafted");
  };

  const apply = async () => {
    const payload = {
      domain: S.project.domain || domain,
      icp: {
        industries: splitList(icp.industries),
        size: icp.size,
        titles: splitList(icp.titles),
        geo: splitList(icp.geo),
        triggers: splitList(icp.triggers),
        exclude: splitList(icp.exclude)
      },
      offers,
      product_text: ""
    };
    const result = await act({ path: "/setup/apply", body: payload, message: "ICP and offers saved" });
    if (result) setStep(2);
  };

  if (step === 0) {
    return (
      <div className="wizard">
        <Stepper step={0} done={stepDone} onPick={jump} />
        <div className="card hero">
          <h2>Add the site you sell</h2>
          <p>Barney reads it, works out who buys this and what to say. You review everything before a single email exists.</p>
          <div className="inputrow">
            <input id="site-input" placeholder="yourdomain.com" value={domain} onChange={(e) => setDomain(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter") analyse(); }} />
            <button className="btn primary" onClick={analyse} disabled={analysing}>{analysing ? "Reading…" : "Analyse site"}</button>
          </div>
          <div className="chips" style={{ marginTop: ".7rem" }}>
            <span className="tag">no account</span><span className="tag">stays on this machine</span><span className="tag">~20 seconds</span>
          </div>
          {S.onboarded ? <p className="small" style={{ marginTop: "1rem" }}><a href="#" onClick={(e) => { e.preventDefault(); setView("today"); }}>Skip to Today →</a></p> : null}
        </div>
      </div>
    );
  }

  if (step === 1) {
    return (
      <div className="wizard">
        <Stepper step={1} done={stepDone} onPick={jump} />
        <div className="banner" style={{ marginBottom: "1rem" }}>
          <b>Drafted by Barney from {S.project.domain}.</b> Everything below is editable — the ICP drives discovery, the offers drive the copy.
        </div>
        <h2 className="sec">Your ICP</h2>
        <div className="card pad">
          <div className="grid g2">
            <div className="field"><label>Industries</label><input value={listText(icp.industries)} onChange={(e) => setField("industries", e.target.value)} /></div>
            <div className="field"><label>Company size</label><input value={icp.size} onChange={(e) => setField("size", e.target.value)} /></div>
            <div className="field"><label>Titles</label><input value={listText(icp.titles)} onChange={(e) => setField("titles", e.target.value)} /></div>
            <div className="field"><label>Geography</label><input value={listText(icp.geo)} onChange={(e) => setField("geo", e.target.value)} /></div>
            <div className="field"><label>Tech triggers</label><input value={listText(icp.triggers)} onChange={(e) => setField("triggers", e.target.value)} /><span className="hint">Sites running these get the AI-app review offer first.</span></div>
            <div className="field"><label>Exclude</label><input value={listText(icp.exclude)} onChange={(e) => setField("exclude", e.target.value)} /><span className="hint">Agencies, directories and staffing firms never enter the pipeline.</span></div>
          </div>
        </div>
        <h2 className="sec">Offers to run <span className="n">{offers.length} suggested · toggle any</span></h2>
        <div className="grid g2">
          {offers.map((o) => (
            <div className={`offer ${o.on ? "" : "off"}`} key={o.id}>
              <div className="rowline spread">
                <h4>{o.name}</h4>
                <label className="switch"><input type="checkbox" checked={o.on} onChange={() => toggleOffer(o.id)} /><span className="tiny muted">run</span></label>
              </div>
              <p className="angle">{o.angle}</p>
              <dl>
                <dt>Trigger</dt><dd>{o.signal}</dd>
                <dt>Proof</dt><dd>{o.proof}</dd>
                <dt>Ask</dt><dd>{o.cta}</dd>
              </dl>
            </div>
          ))}
        </div>
        <div className="rowline" style={{ marginTop: "1.2rem", gap: ".5rem" }}>
          <button className="btn primary" onClick={apply}>Looks right — connect a mailbox</button>
          <button className="btn ghost" onClick={() => setStep(Math.max(0, step - 1))}>Back</button>
        </div>
      </div>
    );
  }

  if (step === 2) {
    return (
      <div className="wizard">
        <Stepper step={2} done={stepDone} onPick={jump} />
        <h2 className="sec">Mailboxes <span className="n">one or many · each gets its own warmup</span></h2>
        <div className="card">
          {S.mailboxes.map((m) => (
            <div className="check done" key={m.id}>
              <div className="mk">✓</div>
              <div>
                <div className="t">{m.email}</div>
                <div className="d">{m.provider} · warmup day {m.warmupDay} · {m.allowance} of {m.cap} today · {m.dmarc ? "DMARC ok" : "no DMARC"}</div>
              </div>
              <button className="btn sm act" onClick={() => act({ path: `/mailboxes/${m.id}/test`, message: "SMTP login ok · IMAP login ok (no message sent)" })}>Test</button>
            </div>
          ))}
          <div className="check">
            <div className="mk">+</div>
            <div><div className="t">Add another mailbox</div><div className="d">Gmail app password, Microsoft 365 (OAuth), or any SMTP + IMAP.</div></div>
            <button className="btn sm act" onClick={() => openModal({ type: "mailbox" })}>Add mailbox</button>
          </div>
        </div>
        <div className="banner" style={{ marginTop: ".9rem" }}>
          <b>Warmup is automatic.</b> Day 1 sends 5, then +3 a day up to the mailbox cap. Nothing else sends from a new address until it has a week of history.
        </div>
        <div className="rowline" style={{ marginTop: "1.2rem", gap: ".5rem" }}>
          <button className="btn primary" onClick={() => act({ path: "/setup/complete", message: "Setup complete" })}>Finish setup</button>
          <button className="btn ghost" onClick={() => setStep(Math.max(0, step - 1))}>Back</button>
        </div>
      </div>
    );
  }

  return (
    <div className="wizard">
      <Stepper step={3} done={stepDone} onPick={jump} />
      <div className="card hero">
        <h2>Ready.</h2>
        <p>Barney will discover companies that match the ICP, profile them, find the people, verify the addresses and draft three sequences. Nothing sends until you approve it.</p>
        <div className="grid g4" style={{ margin: "1rem 0" }}>
          <div className="stat"><div className="l">Offers</div><div className="v">{offers.filter((o) => o.on).length}</div><div className="s">selected</div></div>
          <div className="stat"><div className="l">Mailboxes</div><div className="v">{S.mailboxes.length}</div><div className="s">warming up</div></div>
          <div className="stat"><div className="l">First send</div><div className="v">Day 1</div><div className="s">5 emails</div></div>
          <div className="stat"><div className="l">Approval</div><div className="v">On</div><div className="s">nothing sends itself</div></div>
        </div>
        <button className="btn primary" onClick={() => setView("today")}>Open Today</button>
        <button className="btn ghost" onClick={() => act({ path: "/discover", message: "Discovery queued" })}>Run discovery now</button>
      </div>
    </div>
  );
}

/* ============================ leads ============================ */

export function Leads() {
  const { S, act, openModal, toast } = useApp();
  const [expanded, setExpanded] = useState(null);
  const high = S.companies.filter((c) => c.score >= 75).length;
  const aiBuilt = S.companies.filter((c) => c.signals.some(([code, note]) => code === "AI_BUILT_APP" || /lovable|bolt|replit|v0/i.test(note))).length;
  const hiring = S.companies.filter((c) => c.signals.some(([code]) => code === "HIRING_ROLE")).length;
  const firstTemplate = S.templates[0];

  const enrollOne = (id) => {
    if (!firstTemplate) { toast("Create a sequence first"); return; }
    act({ path: "/campaigns/enroll", body: { template_id: firstTemplate.id, company_ids: [id] }, message: "Enrollment drafts created" });
  };

  return (
    <>
      <div className="rowline spread" style={{ marginBottom: ".8rem" }}>
        <div className="chips">
          <span className="chip on">All {S.companies.length}</span>
          <span className="chip">Score 75+ {high}</span>
          <span className="chip">AI-built {aiBuilt}</span>
          <span className="chip">Hiring {hiring}</span>
          <span className="chip">Excluded {S.excluded.length}</span>
        </div>
        <div className="rowline" style={{ gap: ".4rem" }}>
          <button className="btn sm" onClick={() => openModal({ type: "import" })}>Import domains</button>
          <button className="btn sm primary" onClick={() => act({ path: "/discover", message: "Discovery queued — the worker will report what it kept" })}>Run discovery</button>
        </div>
      </div>

      <div className="card">
        <table>
          <thead><tr><th style={{ width: 22 }} /><th>Company</th><th>Signals</th><th>Prospects</th><th style={{ width: 120 }}>Score</th><th /></tr></thead>
          <tbody>
            {S.companies.length === 0 ? <tr><td colSpan="6"><div className="empty">No companies yet. Run discovery or import domains.</div></td></tr> : null}
            {S.companies.map((c) => {
              const open = expanded === c.id;
              const picked = (S.offers.find((o) => o.on && c.signals.some(([code]) => o.signal.toUpperCase().includes(code))) || S.offers.find((o) => o.on) || {}).name || "no enabled offer";
              return (
                <Fragment key={c.id}>
                  <tr style={{ cursor: "pointer" }} onClick={() => setExpanded(open ? null : c.id)}>
                    <td className="muted">{open ? "▾" : "▸"}</td>
                    <td><div className="stack"><b>{c.name}</b><span className="tiny muted">{c.domain} · {c.size} employees · {c.geo || "geo unknown"}</span></div></td>
                    <td><div className="chips">{c.signals.slice(0, 2).map(([code]) => <span className="tag" key={code}>{code.toLowerCase().replace(/_/g, " ")}</span>)}</div></td>
                    <td className="small">{c.prospects.length} · {c.prospects.filter((p) => p.status === "verified").length} verified</td>
                    <td><span className="score"><span>{c.score}</span><span className="bar"><span style={{ width: `${c.score}%` }} /></span></span></td>
                    <td><button className="btn sm" onClick={(e) => { e.stopPropagation(); enrollOne(c.id); }}>Enroll</button></td>
                  </tr>
                  {open ? (
                    <tr className="lead-detail">
                      <td colSpan="6">
                        <div className="lead-inner">
                          <div>
                            <div className="tiny muted" style={{ marginBottom: ".3rem" }}>WHY THIS RANKS {c.score}</div>
                            <ul className="siglist">
                              {c.signals.map(([code, note]) => <li key={code}><span className="c mono">{code}</span><span>{note}</span></li>)}
                            </ul>
                            <div className="tiny muted" style={{ marginTop: ".5rem" }}>Offer picked: <b>{picked}</b></div>
                          </div>
                          <div>
                            <div className="tiny muted" style={{ marginBottom: ".3rem" }}>PEOPLE</div>
                            {c.prospects.length === 0 ? <div className="empty">No people yet.</div> : c.prospects.map((p) => (
                              <div className="prospect" key={p.email}>
                                <div style={{ flex: 1 }}><b>{p.name}</b> <span className="muted">· {p.title}</span><div className="tiny muted">{p.email}</div></div>
                                <span className={`tag ${p.status === "verified" ? "ok" : "warn"}`}>{p.status}</span>
                              </div>
                            ))}
                            <div className="rowline" style={{ marginTop: ".6rem", gap: ".4rem" }}>
                              <button className="btn sm" onClick={() => toast("Enrich runs on the next heartbeat — no extra credits spent now")}>Find another</button>
                              <button className="btn sm" onClick={() => act({ path: "/suppressions", body: { value: c.domain, kind: "domain", reason: "manual" }, message: `Suppressed ${c.domain} · pending steps cancelled` })}>Suppress domain</button>
                            </div>
                          </div>
                        </div>
                      </td>
                    </tr>
                  ) : null}
                </Fragment>
              );
            })}
          </tbody>
        </table>
      </div>

      <div className="rowline spread" style={{ marginTop: "1.2rem" }}>
        <h2 className="sec" style={{ margin: 0 }}>Excluded by the filter <span className="n">{S.excluded.length}</span></h2>
        <span className="tiny muted">kept out automatically, never emailed</span>
      </div>
      <div className="card pad">
        {S.excluded.length === 0 ? <div className="empty">Nothing excluded.</div> : S.excluded.map((e) => (
          <div className="rowline spread small" style={{ padding: ".3rem 0" }} key={e.domain}>
            <span>{e.name} <span className="muted">· {e.domain}</span></span><span className="tag">{e.reason}</span>
          </div>
        ))}
      </div>
    </>
  );
}

/* ============================ sequences ============================ */

export function Sequences() {
  const { S, act, openModal, toast } = useApp();
  const [active, setActive] = useState(null);
  const tpl = S.templates.find((t) => t.id === active) || S.templates[0];
  const enrollable = S.companies.filter((c) => c.prospects.some((p) => p.status === "verified" || p.status === "risky")).length;

  const enroll = () => {
    if (!tpl) { toast("Create a sequence first"); return; }
    const ids = S.companies.filter((c) => c.prospects.some((p) => p.status === "verified" || p.status === "risky")).map((c) => c.id);
    if (!ids.length) { toast("No verified prospects to enroll"); return; }
    act({
      path: "/campaigns/enroll",
      body: { template_id: tpl.id, company_ids: ids },
      onSuccess: (data) => toast(`${ids.length} companies enrolled · ${data.drafts} drafts for approval`)
    });
  };

  return (
    <div className="split">
      <div>
        <h2 className="sec">Templates <span className="n">one per offer</span></h2>
        {S.templates.map((t) => (
          <div className={`tpl ${t.id === (tpl && tpl.id) ? "on" : ""}`} key={t.id} onClick={() => setActive(t.id)}>
            <div className="rowline spread"><span className="nm">{t.name}</span><span className={`tag ${t.on ? "ok" : ""}`}>{t.on ? "running" : "paused"}</span></div>
            <div className="mt">{t.enrolled} enrolled · {t.replyRate} reply · {t.steps.length} steps</div>
          </div>
        ))}
        {S.templates.length === 0 ? <div className="empty">Finish setup to create sequences from your offers.</div> : null}
        <button className="btn sm" onClick={() => toast("Template creation is not in v1")}>+ New template</button>

        <h2 className="sec">Enrolled</h2>
        <div className="card pad small">
          {S.outbox.length === 0 ? <div className="empty">No one enrolled yet.</div> : S.outbox.slice(0, 6).map((o) => (
            <div className="rowline spread" style={{ padding: ".25rem 0" }} key={o.id}>
              <span>{o.company} · {o.to}</span>
              <span className={`tag ${o.status === "hold" ? "warn" : "ok"}`}>{o.status === "hold" ? "held" : `step ${o.step} · ${o.status}`}</span>
            </div>
          ))}
        </div>
      </div>

      <div>
        <div className="rowline spread" style={{ marginBottom: ".6rem" }}>
          <h2 className="sec" style={{ margin: 0 }}>{tpl ? tpl.name : "No template yet"}</h2>
          {tpl ? (
            <label className="switch">
              <input type="checkbox" checked={tpl.on} onChange={() => act({ method: "PATCH", path: `/campaigns/${tpl.id}`, body: { status: tpl.on ? "paused" : "active" } })} />
              <span className="tiny muted">running</span>
            </label>
          ) : null}
        </div>
        {tpl ? tpl.steps.map((st, i) => (
          <div className="stepbox" key={i}>
            <div className="hd"><span className="tag acc">step {i + 1}</span><span className="st">{st.delay}</span>
              <span style={{ flex: 1 }} />
              <span className="tiny muted">{i === 0 ? "first contact" : "follow-up · no reply only"}</span>
            </div>
            <input value={st.subject} readOnly aria-label="Subject" />
            <textarea value={st.body} readOnly aria-label="Body" />
            <div className="rowline" style={{ marginTop: ".35rem", gap: ".5rem" }}>
              <span className="tiny muted">merge tags: {"{{first_name}}"} {"{{company}}"} · no links</span>
              <span style={{ flex: 1 }} />
              <button className="btn sm ghost" onClick={() => openModal({ type: "preview", tplId: tpl.id, step: i })}>Preview rendered</button>
            </div>
          </div>
        )) : null}
        <div className="rowline" style={{ gap: ".5rem" }}>
          <button className="btn primary" onClick={enroll} disabled={!tpl || !enrollable}>Enroll {enrollable} companies (draft)</button>
          <button className="btn sm" onClick={() => toast("Step editing is not in v1")}>Add step</button>
          <span className="tiny muted">drafts land in the outbox for approval</span>
        </div>
      </div>
    </div>
  );
}

/* ============================ outbox ============================ */

export function Outbox() {
  const { S, act, openModal, toast } = useApp();
  const [selected, setSelected] = useState(() => new Set());
  const [previewId, setPreviewId] = useState(null);
  const drafts = S.outbox;
  const cur = S.outbox.find((o) => o.id === previewId) || drafts[0];
  const allSelected = drafts.length > 0 && drafts.every((o) => selected.has(o.id));

  const toggle = (id) => setSelected((prev) => {
    const next = new Set(prev);
    next.has(id) ? next.delete(id) : next.add(id);
    return next;
  });
  const toggleAll = () => setSelected(allSelected ? new Set() : new Set(drafts.map((o) => o.id)));

  const bulkApprove = async () => {
    const ids = [...selected];
    if (!ids.length) return;
    for (const id of ids) await act({ path: `/outbox/${id}/approve` });
    setSelected(new Set());
    toast(`${ids.length} approved — scheduled inside today's send window`);
  };
  const bulkReject = async () => {
    const ids = [...selected];
    if (!ids.length) return;
    const result = await act({ path: "/outbox/reject", body: { ids }, message: `${ids.length} rejected · reason recorded` });
    if (result) setSelected(new Set());
  };

  return (
    <>
      <div className="banner" style={{ marginBottom: ".8rem" }}>
        <b>Nothing sends without you.</b> Approval is per email. Approving here schedules it inside the send window and the mailbox cap.
      </div>
      <div className="split">
        <div className="card" style={{ overflow: "hidden" }}>
          <div className="bulkbar">
            <input type="checkbox" checked={allSelected} onChange={toggleAll} />
            <span>{selected.size ? `${selected.size} selected` : "Select all"}</span>
            <span style={{ flex: 1 }} />
            <button className="btn sm" onClick={bulkReject} disabled={!selected.size}>Reject</button>
            <button className="btn sm primary" onClick={bulkApprove} disabled={!selected.size}>Approve {selected.size || ""}</button>
          </div>
          {drafts.length === 0 ? <div className="empty">Nothing awaiting approval.</div> : drafts.map((o) => (
            <div className={`ob ${selected.has(o.id) ? "sel" : ""}`} key={o.id} onClick={() => setPreviewId(o.id)} style={{ cursor: "pointer" }}>
              <input type="checkbox" checked={selected.has(o.id)} onChange={() => toggle(o.id)} onClick={(e) => e.stopPropagation()} />
              <div style={{ minWidth: 0 }}>
                <div className="to">{o.to} <span className="muted small">· {o.company}</span></div>
                <div className="sub">{o.subject}</div>
                <div className="hook">{o.hook}</div>
              </div>
              <div className="stack" style={{ alignItems: "flex-end", gap: ".3rem" }}>
                <span className={`tag ${o.status === "hold" ? "warn" : "acc"}`}>{o.status === "hold" ? "held" : `step ${o.step}`}</span>
                <span className="tiny muted">{o.sendAt}</span>
              </div>
            </div>
          ))}
        </div>

        <div>
          {cur ? (
            <>
              <div className="rowline spread" style={{ marginBottom: ".5rem" }}>
                <b className="small">{cur.tpl} · step {cur.step}</b>
                <span className="tag">{cur.sendAt}</span>
              </div>
              <div className="mail">
                <div className="h">To <b>{cur.email}</b><br />Subject <b>{cur.subject}</b></div>
                <div className="body">{cur.body}</div>
                <Foot sending={S.sending} />
              </div>
              <div className="rowline" style={{ marginTop: ".6rem", gap: ".4rem" }}>
                <span className="tiny muted">hook used:</span><span className="tag acc">{cur.hook}</span>
                <span style={{ flex: 1 }} />
                <button className="btn sm" onClick={() => openModal({ type: "editDraft", draft: cur })}>Edit</button>
                <button className="btn sm primary" onClick={() => act({ path: `/outbox/${cur.id}/approve`, message: "Approved — will send inside the window" })}>Approve</button>
              </div>
              <div className="tiny muted" style={{ marginTop: ".5rem" }}>
                Rendered with {"{{first_name}}"} → {cur.to.split(" ")[0]}, {"{{company}}"} → {cur.company}. No links, no images.
              </div>
            </>
          ) : null}

          <h2 className="sec">Suppressed <span className="n">{S.suppressed.length}</span></h2>
          <div className="card pad small">
            {S.suppressed.length === 0 ? <div className="empty">Nothing suppressed.</div> : S.suppressed.map((s) => (
              <div className="rowline spread" style={{ padding: ".25rem 0" }} key={`${s.value}-${s.at}`}>
                <span className="mono">{s.value}</span><span className="tag">{s.reason}</span>
              </div>
            ))}
          </div>
        </div>
      </div>
    </>
  );
}

/* ============================ inbox ============================ */

export function Inbox() {
  const { S, act, openModal } = useApp();
  const [active, setActive] = useState(null);
  const c = S.convos.find((x) => x.id === active) || S.convos[0];
  if (!S.convos.length) return <div className="empty">No conversations yet. Replies land here after a poll.</div>;
  if (!c) return <div className="empty">No conversations yet.</div>;

  return (
    <div className="split">
      <div className="card" style={{ overflow: "hidden" }}>
        <div className="bulkbar"><span>Needs you</span><span style={{ flex: 1 }} /><span className="tag">{S.needsYou}</span></div>
        {S.convos.map((x) => (
          <div className={`ob ${x.id === c.id ? "sel" : ""}`} key={x.id} onClick={() => setActive(x.id)} style={{ gridTemplateColumns: "minmax(0,1fr) auto", cursor: "pointer" }}>
            <div style={{ minWidth: 0 }}>
              <div className="to">{x.from} {x.unread ? <span className="tag acc">new</span> : null}</div>
              <div className="sub">{x.company}</div>
              <div className="hook">{x.intent} · {x.when}</div>
            </div>
            <span className={`tag ${x.status === "needs_you" ? "acc" : ""}`}>{x.status.replace("_", " ")}</span>
          </div>
        ))}
      </div>

      <div>
        <div className="rowline spread" style={{ marginBottom: ".5rem" }}>
          <div><b className="small">{c.from}</b> <span className="muted small">· {c.company}</span></div>
          <div className="chips"><span className="tag">{c.intent}</span><span className="tag">{c.email}</span></div>
        </div>
        <div className="card">
          <div className="thread">
            {c.thread.map((m, i) => (
              <div className={`msg ${m.me ? "me" : ""}`} key={i}>
                <div className="who">{m.who}{m.me ? " · sent" : ""}</div>
                <div className="body">{m.body}</div>
              </div>
            ))}
            {c.thread.length === 0 ? <div className="empty">No messages in this thread.</div> : null}
          </div>
          <div style={{ padding: "0 .9rem .9rem" }}>
            <div className="draft">
              <div className="tiny muted" style={{ marginBottom: ".3rem" }}>DRAFTED REPLY · not sent</div>
              <div className="body" style={{ whiteSpace: "pre-wrap", fontSize: ".84rem", lineHeight: 1.5 }}>
                {c.draft_id ? c.draft : "No reply drafted yet — the poller creates one when a reply arrives."}
              </div>
            </div>
            <div className="rowline" style={{ marginTop: ".6rem", gap: ".4rem" }}>
              <button className="btn sm primary" onClick={() => c.draft_id ? act({ path: `/outbox/${c.draft_id}/approve`, message: "Reply approved · sequence cancelled for the company" }) : null} disabled={!c.draft_id}>Approve &amp; send</button>
              <button className="btn sm" onClick={() => openModal({ type: "editReply", convo: c })} disabled={!c.draft_id}>Edit</button>
              {c.snooze
                ? <button className="btn sm" disabled>Snoozed to {c.snooze}</button>
                : <button className="btn sm" onClick={() => act({ path: `/conversations/${c.id}/snooze`, body: { days: 90 }, message: "Snoozed 90 days — will resurface in Today" })}>Snooze 90 days</button>}
              <span style={{ flex: 1 }} />
              <button className="btn sm danger" onClick={() => act({ path: "/suppressions", body: { value: c.email, kind: "email", reason: "opt-out", conversation_id: c.id }, message: "Opt-out recorded · domain suppressed" })}>Opt-out</button>
            </div>
            <div className="tiny muted" style={{ marginTop: ".5rem" }}>
              Opt-out cancels every pending step for {c.company.split(" ")[0]} and suppresses the domain.
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

/* ============================ signals ============================ */

function SignalTable({ rows, act }) {
  return (
    <div className="card">
      <table>
        <thead><tr><th>Signal</th><th>Category</th><th>Cost</th><th>Hits</th><th>Status</th><th /></tr></thead>
        <tbody>
          {rows.map((s) => (
            <tr key={s.code}>
              <td><span className="mono small">{s.code}</span><div className="tiny muted">{s.label}</div></td>
              <td className="small muted">{s.cat}</td>
              <td className="small">{s.cost === "free" ? "free" : s.cost}</td>
              <td className="small">{s.hits}</td>
              <td><span className={`tag ${s.status === "confirmed" ? "ok" : ""}`}>{s.status}</span></td>
              <td><button className="btn sm" onClick={() => act({ method: "PATCH", path: `/signals/${s.code}`, body: { status: s.status === "confirmed" ? "proposed" : "confirmed" } })}>{s.status === "confirmed" ? "Unconfirm" : "Confirm"}</button></td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function Signals() {
  const { S, act } = useApp();
  const free = S.signals.filter((s) => s.cost === "free");
  const paid = S.signals.filter((s) => s.cost !== "free");
  return (
    <>
      <div className="banner" style={{ marginBottom: ".9rem" }}>
        <b>One signal per email.</b> The writer picks the highest-ranked confirmed signal that fired and uses it as the hook. Everything else becomes follow-up material.
      </div>
      <h2 className="sec">Confirmed by default <span className="n">{free.length} · deterministic, free</span></h2>
      <SignalTable rows={free} act={act} />
      <h2 className="sec">Paid, off by default <span className="n">{paid.length} · needs a confirmed budget</span></h2>
      <SignalTable rows={paid} act={act} />
      <div className="card pad" style={{ marginTop: "1rem" }}>
        <b className="small">How the hook is chosen</b>
        <div className="small muted" style={{ marginTop: ".3rem" }}>
          hiring &gt; funding &gt; AI-built app &gt; tech gap &gt; incumbent agency &gt; industry problem.
          Signals older than 45 days lose half their rank; older than 90 days they are not used as a hook at all.
        </div>
      </div>
    </>
  );
}

/* ============================ settings ============================ */

export function Settings() {
  const { S, act, openModal, toast } = useApp();
  const [product, setProduct] = useState(S.product || "");
  const saveProduct = () => {
    if (product.trim() === (S.product || "").trim()) return;
    act({ method: "PUT", path: "/product", body: { text: product }, message: "Product line saved" });
  };

  const testIntegration = (i) => {
    if (!i.set) { openModal({ type: "key", name: i.name, pairField: i.pair_field }); return; }
    act({ path: `/integrations/${i.name}/test`, onSuccess: (data) => toast(`${i.name}: ${data.test}`) });
  };
  return (
    <>
      <h2 className="sec">Integrations <span className="n">keys stay encrypted on this machine</span></h2>
      <div className="card">
        <table>
          <thead><tr><th>Provider</th><th>Used for</th><th>Test</th><th /></tr></thead>
          <tbody>
            {S.integrations.map((i) => (
              <tr key={i.name}>
                <td><b className="small">{i.label}</b><div className="mono tiny muted">{i.name}</div></td>
                <td className="small muted">{i.used}</td>
                <td>{i.set ? <span className="tag ok">{i.test}</span> : <span className="tag warn">not set</span>}</td>
                <td style={{ textAlign: "right", whiteSpace: "nowrap" }}>
                  {i.set && i.deletable ? (
                    <button className="btn sm danger" style={{ marginRight: ".35rem" }}
                      onClick={() => openModal({ type: "delete-key", name: i.name })}>
                      Delete
                    </button>
                  ) : null}
                  <button className="btn sm" onClick={() => i.set ? testIntegration(i) : openModal({ type: "key", name: i.name, pairField: i.pair_field })}>{i.set ? "Re-test" : "Add key"}</button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <h2 className="sec">What you sell <span className="n">the brief the writer works from</span></h2>
      <div className="card pad">
        <div className="field">
          <label>Product line</label>
          <input value={product} placeholder="e.g. senior engineering capacity, fixed scope"
            onChange={(e) => setProduct(e.target.value)} onBlur={saveProduct} />
          <span className="hint">
            One line. Analysis fills this in from your site; edit it if it missed the point.
            Empty means drafts repeat the signal instead of describing your work.
          </span>
        </div>
        {!S.product ? <div className="banner warn small" style={{ marginTop: ".5rem" }}>Empty — re-run site analysis or type it here.</div> : null}
      </div>

      <h2 className="sec">Model <span className="n">writer, replies and the assistant</span></h2>
      <div className="card pad">
        <div className="rowline" style={{ justifyContent: "space-between", alignItems: "center" }}>
          <div>
            <b className="small">{S.capabilities?.llm || "No model configured"}</b>
            <div className="tiny muted">
              {S.capabilities?.model ? `chosen: ${S.capabilities.model_provider} · ${S.capabilities.model}` : "boot default; pick a model to pin it"}
            </div>
          </div>
          <button className="btn sm" onClick={() => openModal({ type: "key", name: S.capabilities?.model_provider === "openai" ? "OPENAI_API_KEY" : "COMMANDCODE_API_KEY" })}>
            Change model
          </button>
        </div>
        <div className="hint" style={{ marginTop: ".5rem" }}>
          Changing the model takes effect immediately for new drafts, replies and chat turns.
        </div>
      </div>

      <h2 className="sec">Mailboxes <span className="n">{S.mailboxes.length} · warmup running</span></h2>
      <div className="card">
        <table>
          <thead><tr><th>Sending address</th><th>Provider</th><th>Warmup</th><th>Today</th><th /></tr></thead>
          <tbody>
            {S.mailboxes.length === 0 ? <tr><td colSpan="5"><div className="empty">No mailboxes yet.</div></td></tr> : S.mailboxes.map((m) => (
              <tr key={m.id}>
                <td><b className="small">{m.email}</b><div className="tiny muted">{S.project.domain || "no domain"} · {m.dmarc ? "DMARC ok" : "DMARC missing"}</div></td>
                <td className="small">{m.provider}</td>
                <td><div className="small">day {m.warmupDay} of 14</div><div className="progress" style={{ width: 90, marginTop: ".25rem" }}><span style={{ width: `${Math.round(m.warmupDay / 14 * 100)}%`, background: "var(--accent)" }} /></div></td>
                <td className="small">{m.allowance} / {m.cap}</td>
                <td style={{ textAlign: "right" }}><button className="btn sm" onClick={() => act({ path: `/mailboxes/${m.id}/test`, message: "SMTP login ok · IMAP login ok (no message sent)" })}>Test</button></td>
              </tr>
            ))}
          </tbody>
        </table>
        <div style={{ padding: ".6rem .8rem" }}><button className="btn sm" onClick={() => openModal({ type: "mailbox" })}>+ Add mailbox</button></div>
      </div>

      <div className="split" style={{ marginTop: "1rem" }}>
        <div>
          <h2 className="sec">Sending rules</h2>
          <div className="card pad">
            <label className="switch" style={{ display: "flex", marginBottom: ".6rem" }}><input type="checkbox" checked disabled /><span>Require approval before every send</span></label>
            <label className="switch" style={{ display: "flex", marginBottom: ".6rem" }}><input type="checkbox" checked={S.sending.catch_all} disabled /><span>Send to catch-all (risky) addresses</span></label>
            <label className="switch" style={{ display: "flex", marginBottom: ".6rem" }}><input type="checkbox" checked={S.sending.stop_on_reply} disabled /><span>Company-wide stop on reply or opt-out</span></label>
            <div className="grid g2" style={{ marginTop: ".8rem" }}>
              <div className="field"><label>Daily sends, all mailboxes</label><input value={S.sending.daily_sends} readOnly /></div>
              <div className="field"><label>Per company, per day</label><input value={S.sending.per_company_per_day} readOnly /></div>
              <div className="field"><label>Bounce kill switch</label><input value={`${S.sending.bounce_kill}%`} readOnly /></div>
              <div className="field"><label>Quiet hours</label><input value={`${S.sending.quiet_start}–${S.sending.quiet_end} ${S.sending.timezone}`} readOnly /></div>
            </div>
          </div>
        </div>
        <div>
          <h2 className="sec">Compliance &amp; data</h2>
          <div className="card pad">
            <div className="field"><label>Postal address in footer</label><input value={S.sending.postal_address || ""} readOnly /></div>
            <div className="field"><label>Opt-out line</label><input value={S.sending.optout || ""} readOnly /></div>
            <div className="field"><label>Budget: enrich credits per run</label><input value={S.sending.max_credits} readOnly /><span className="hint">Hard stop per run, not a target.</span></div>
            <div className="rowline" style={{ gap: ".4rem", marginTop: ".4rem" }}>
              <a className="btn sm" href="/api/v1/export">Export data</a>
              <button className="btn sm" onClick={() => act({ path: "/backup", message: "Backup written to data/backups/" })}>Backup now</button>
            </div>
            <div className="tiny muted" style={{ marginTop: ".6rem" }}>Local SQLite · backups land in data/backups/</div>
          </div>
        </div>
      </div>
    </>
  );
}
