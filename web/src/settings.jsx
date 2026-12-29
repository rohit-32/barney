import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Btn } from "./ui";
import { api } from "./api";
import { useApp } from "./ctx";

const LLM_KEYS = ["ANTHROPIC_API_KEY", "OPENAI_API_KEY", "COMMANDCODE_API_KEY"];
const TABS = [
  ["general", "General"],
  ["model", "Model"],
  ["providers", "Providers"],
  ["offers", "Offers"],
  ["sending", "Sending & data"]
];

export function Settings() {
  const { S, act, openModal, toast } = useApp();
  const queryClient = useQueryClient();
  const backupInput = useRef(null);
  const [importing, setImporting] = useState(false);
  const [tab, setTab] = useState("general");
  const [product, setProduct] = useState(S.product || "");
  const [rules, setRules] = useState({ ...S.sending });
  const [offers, setOffers] = useState((S.offers || []).map((o) => ({ ...o })));
  const [prompt, setPrompt] = useState(S.agentPrompt || "");

  const savePrompt = () => {
    return act({ method: "PUT", path: "/agent-prompt", body: { text: prompt }, message: "Agent prompt saved" });
  };
  const resetPrompt = () => {
    setPrompt(S.agentPromptDefault || "");
    return act({ method: "PUT", path: "/agent-prompt", body: { text: "" }, message: "Agent prompt reset to default" });
  };

  const saveProduct = () => {
    if (product.trim() === (S.product || "").trim()) return;
    act({ method: "PUT", path: "/product", body: { text: product }, message: "Product line saved" });
  };
  const setRule = (key, value) => setRules((prev) => ({ ...prev, [key]: value }));
  const saveRules = () => {
    return act({
      method: "PUT",
      path: "/sending",
      body: {
        daily_sends: Number(rules.daily_sends) || 0,
        per_company_day: Number(rules.per_company_per_day) || 0,
        max_credits: Number(rules.max_credits) || 0,
        bounce_kill: Number(rules.bounce_kill) || 0,
        quiet_start: rules.quiet_start || "",
        quiet_end: rules.quiet_end || "",
        timezone: rules.timezone || "",
        postal_address: rules.postal_address || "",
        optout: rules.optout || "",
        catch_all: Boolean(rules.catch_all),
        stop_on_reply: Boolean(rules.stop_on_reply)
      },
      message: "Sending rules saved"
    });
  };
  const exportData = async () => {
    try {
      await api.exportCSV();
      toast("Export downloaded");
    } catch (err) {
      toast(err.message);
    }
  };
  const exportBackup = async () => {
    try {
      await api.exportBackup();
      toast("Backup archive downloaded");
    } catch (err) {
      toast(err.message);
    }
  };
  const importBackup = async (e) => {
    const file = e.target.files?.[0];
    if (!file) return;
    e.target.value = "";
    if (!window.confirm("Import this backup? This replaces ALL projects, settings, mailboxes and secrets. A safety snapshot of the current server data is saved first.")) return;
    setImporting(true);
    try {
      const result = await api.importBackup(file);
      queryClient.invalidateQueries({ queryKey: ["state"] });
      queryClient.invalidateQueries({ queryKey: ["chat"] });
      toast(`Backup restored · ${result.projects} projects · reloading`);
      setTimeout(() => window.location.reload(), 700);
    } catch (err) {
      toast(err.message);
    } finally {
      setImporting(false);
    }
  };
  const testIntegration = (i) => {
    if (!i.set) { openModal({ type: "key", name: i.name, pairField: i.pair_field }); return; }
    return act({ path: `/integrations/${i.name}/test`, onSuccess: (data) => toast(`${i.name}: ${data.test}`) });
  };

  const setOffer = (i, key, value) => setOffers((prev) => prev.map((o, j) => (j === i ? { ...o, [key]: value } : o)));
  const addOffer = () => setOffers((prev) => [...prev, {
    id: `of${Date.now().toString(36)}${prev.length}`,
    name: "",
    on: false,
    angle: "",
    signal: "",
    proof: "",
    cta: ""
  }]);
  const removeOffer = (i) => {
    if (offers.length <= 1) { toast("At least one offer is required"); return; }
    setOffers((prev) => prev.filter((_, j) => j !== i));
  };
  const saveOffers = () => {
    if (!offers.length) { toast("At least one offer is required"); return; }
    if (offers.some((o) => !String(o.name || "").trim())) { toast("Each offer needs a name"); return; }
    return act({ method: "PUT", path: "/offers", body: { offers }, message: "Offers saved" });
  };

  const llmKeys = S.integrations.filter((i) => LLM_KEYS.includes(i.name));
  const providerKeys = S.integrations.filter((i) => !LLM_KEYS.includes(i.name));

  const keysTable = (rows) => (
    <div className="card">
      <table>
        <thead><tr><th>Provider</th><th>Used for</th><th>Test</th><th /></tr></thead>
        <tbody>
          {rows.length === 0 ? <tr><td colSpan="4"><div className="empty">No keys in this group.</div></td></tr> : rows.map((i) => (
            <tr key={i.name}>
              <td><b className="small">{i.label}</b><div className="mono tiny muted">{i.name}</div></td>
              <td className="small muted">{i.used}</td>
              <td>{i.set ? <span className="tag ok">{i.test}</span> : <span className="tag warn">not set</span>}</td>
              <td style={{ textAlign: "right", whiteSpace: "nowrap" }}>
                {i.set && i.deletable ? (
                  <Btn className="btn sm danger" style={{ marginRight: ".35rem" }}
                    onClick={() => openModal({ type: "delete-key", name: i.name })}>
                    Delete
                  </Btn>
                ) : null}
                <Btn className="btn sm" onClick={() => i.set ? testIntegration(i) : openModal({ type: "key", name: i.name, pairField: i.pair_field })}>{i.set ? "Re-test" : "Add key"}</Btn>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );

  return (
    <>
      <div className="tabs" role="tablist" style={{ marginBottom: "1rem" }}>
        {TABS.map(([id, label]) => (
          <Btn key={id} role="tab" aria-selected={tab === id} className={tab === id ? "on" : ""} onClick={() => setTab(id)}>{label}</Btn>
        ))}
      </div>

      {tab === "general" ? (
        <>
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
            {!S.product ? <div className="banner warn small" style={{ marginTop: ".5rem" }}>Empty - re-run site analysis or type it here.</div> : null}
          </div>

          <h2 className="sec" style={{ marginTop: "1rem" }}>Agent prompt <span className="n">system instructions for chat</span></h2>
          <div className="card pad">
            <div className="field">
              <label>Base system prompt</label>
              <textarea rows={14} className="mono" value={prompt} onChange={(e) => setPrompt(e.target.value)} />
              <span className="hint">
                Project, ICP, offers, companies, and the current screen are appended automatically on every chat turn.
              </span>
            </div>
            <div className="rowline" style={{ gap: ".5rem" }}>
              <Btn className="btn sm primary" onClick={savePrompt}>Save prompt</Btn>
              <Btn className="btn sm ghost" onClick={resetPrompt}>Reset to default</Btn>
            </div>
          </div>

          <h2 className="sec" style={{ marginTop: "1rem" }}>Mailboxes <span className="n">{S.mailboxes.length} · warmup running</span></h2>
          <div className="card">
            <table>
              <thead><tr><th>Sending address</th><th>Provider</th><th>Warmup</th><th>Today</th><th /></tr></thead>
              <tbody>
                {S.mailboxes.length === 0 ? <tr><td colSpan="5"><div className="empty">No mailboxes yet.</div></td></tr> : S.mailboxes.map((m) => (
                  <tr key={m.id}>
                    <td>
                      <b className="small">{m.email}</b>
                      <div className="tiny muted">{m.email.split("@")[1] || S.project.domain || "no domain"} · {m.dmarc ? "DMARC ok" : "DMARC missing"} · {m.status === "bad" ? "connection failed" : "connection ok"}</div>
                      {m.error ? <div className="tiny" style={{ color: "var(--danger)" }}>{m.error}</div> : null}
                    </td>
                    <td className="small">{m.provider}</td>
                    <td><div className="small">day {m.warmupDay} of 14</div><div className="progress" style={{ width: 90, marginTop: ".25rem" }}><span style={{ width: `${Math.round(m.warmupDay / 14 * 100)}%`, background: "var(--accent)" }} /></div></td>
                    <td className="small">{m.allowance} / {m.cap}</td>
                    <td style={{ textAlign: "right" }}><Btn className="btn sm" onClick={() => act({
                      path: `/mailboxes/${m.id}/test`,
                      onSuccess: (d) => toast(d.dmarc ? "All checks ok · SMTP, IMAP, DMARC" : "SMTP and IMAP ok · DMARC missing")
                    })}>Test</Btn></td>
                  </tr>
                ))}
              </tbody>
            </table>
            <div style={{ padding: ".6rem .8rem" }}><Btn className="btn sm" onClick={() => openModal({ type: "mailbox" })}>+ Add mailbox</Btn></div>
          </div>
        </>
      ) : null}

      {tab === "model" ? (
        <>
          <h2 className="sec">Model <span className="n">writer, replies and the assistant</span></h2>
          <div className="card pad">
            <div className="rowline" style={{ justifyContent: "space-between", alignItems: "center" }}>
              <div>
                <b className="small">{S.capabilities?.llm || "No model configured"}</b>
                <div className="tiny muted">
                  {S.capabilities?.model ? `chosen: ${S.capabilities.model_provider} · ${S.capabilities.model}` : "boot default; pick a model to pin it"}
                </div>
              </div>
              <Btn className="btn sm" onClick={() => {
                const name = { openai: "OPENAI_API_KEY", anthropic: "ANTHROPIC_API_KEY", commandcode: "COMMANDCODE_API_KEY" }[S.capabilities?.model_provider] || "COMMANDCODE_API_KEY";
                const saved = S.integrations.find((i) => i.name === name)?.set;
                openModal({ type: "key", name, pickModel: saved });
              }}>
                Change model
              </Btn>
            </div>
            <div className="hint" style={{ marginTop: ".5rem" }}>
              Changing the model takes effect immediately for new drafts, replies and chat turns.
            </div>
          </div>

          <h2 className="sec" style={{ marginTop: "1rem" }}>Model keys <span className="n">Anthropic, OpenAI or CommandCode</span></h2>
          {keysTable(llmKeys)}
        </>
      ) : null}

      {tab === "providers" ? (
        <>
          <h2 className="sec">Providers <span className="n">search, enrichment and rank signals</span></h2>
          <div className="banner" style={{ marginBottom: ".8rem" }}>
            Keys stay encrypted on this machine. DataForSEO needs both a login and password.
          </div>
          {keysTable(providerKeys)}
        </>
      ) : null}

      {tab === "offers" ? (
        <>
          <h2 className="sec">Offers <span className="n">the angles the writer can lead with</span></h2>
          <div className="banner" style={{ marginBottom: ".8rem" }}>
            Toggle offers to include them in discovery and sequences. Enabled offers without a template get one created on save.
          </div>
          <div className="grid g2">
            {offers.map((o, i) => (
              <div className={`offer ${o.on ? "" : "off"}`} key={o.id || i}>
                <div className="rowline spread" style={{ marginBottom: ".5rem" }}>
                  <input value={o.name || ""} placeholder="Offer name" aria-label="Offer name"
                    onChange={(e) => setOffer(i, "name", e.target.value)} />
                  <label className="switch" style={{ marginLeft: ".5rem" }}>
                    <input type="checkbox" checked={Boolean(o.on)} onChange={(e) => setOffer(i, "on", e.target.checked)} />
                    <span className="tiny muted">run</span>
                  </label>
                </div>
                <div className="grid g2">
                  <div className="field"><label>Angle</label><input value={o.angle || ""} onChange={(e) => setOffer(i, "angle", e.target.value)} /></div>
                  <div className="field"><label>Trigger signal</label><input value={o.signal || ""} placeholder="HIRING_ROLE - open role" onChange={(e) => setOffer(i, "signal", e.target.value)} /></div>
                  <div className="field"><label>Proof</label><input value={o.proof || ""} onChange={(e) => setOffer(i, "proof", e.target.value)} /></div>
                  <div className="field"><label>Ask / CTA</label><input value={o.cta || ""} onChange={(e) => setOffer(i, "cta", e.target.value)} /></div>
                </div>
                <div className="rowline" style={{ marginTop: ".5rem" }}>
                  <Btn className="btn sm ghost" disabled={offers.length <= 1} onClick={() => removeOffer(i)}>Remove</Btn>
                </div>
              </div>
            ))}
          </div>
          <div className="rowline" style={{ gap: ".5rem", marginTop: ".9rem" }}>
            <Btn className="btn sm" onClick={addOffer}>+ Add offer</Btn>
            <Btn className="btn sm primary" onClick={saveOffers}>Save offers</Btn>
          </div>
        </>
      ) : null}

      {tab === "sending" ? (
        <div className="split">
          <div>
            <h2 className="sec">Sending rules</h2>
            <div className="card pad">
              <label className="switch" style={{ display: "flex", marginBottom: ".6rem" }}><input type="checkbox" checked disabled /><span>Require approval before every send</span></label>
              <label className="switch" style={{ display: "flex", marginBottom: ".6rem" }}><input type="checkbox" checked={Boolean(rules.catch_all)} onChange={(e) => setRule("catch_all", e.target.checked)} /><span>Send to catch-all (risky) addresses</span></label>
              <label className="switch" style={{ display: "flex", marginBottom: ".6rem" }}><input type="checkbox" checked={Boolean(rules.stop_on_reply)} onChange={(e) => setRule("stop_on_reply", e.target.checked)} /><span>Company-wide stop on reply or opt-out</span></label>
              <div className="grid g2" style={{ marginTop: ".8rem" }}>
                <div className="field"><label>Daily sends, all mailboxes</label><input type="number" min="0" value={rules.daily_sends ?? ""} onChange={(e) => setRule("daily_sends", Number(e.target.value))} /></div>
                <div className="field"><label>Per company, per day</label><input type="number" min="0" value={rules.per_company_per_day ?? ""} onChange={(e) => setRule("per_company_per_day", Number(e.target.value))} /></div>
                <div className="field"><label>Bounce kill switch (%)</label><input type="number" min="0" max="100" value={rules.bounce_kill ?? ""} onChange={(e) => setRule("bounce_kill", Number(e.target.value))} /></div>
                <div className="field"><label>Quiet start</label><input value={rules.quiet_start || ""} placeholder="22:00" onChange={(e) => setRule("quiet_start", e.target.value)} /></div>
                <div className="field"><label>Quiet end</label><input value={rules.quiet_end || ""} placeholder="07:00" onChange={(e) => setRule("quiet_end", e.target.value)} /></div>
                <div className="field"><label>Timezone</label><input value={rules.timezone || ""} placeholder="Asia/Kolkata" onChange={(e) => setRule("timezone", e.target.value)} /></div>
              </div>
              <div className="rowline" style={{ gap: ".4rem", marginTop: ".7rem" }}>
                <Btn className="btn sm primary" onClick={saveRules}>Save sending rules</Btn>
              </div>
            </div>
          </div>
          <div>
            <h2 className="sec">Compliance &amp; data</h2>
            <div className="card pad">
              <div className="field"><label>Postal address in footer</label><input value={rules.postal_address || ""} onChange={(e) => setRule("postal_address", e.target.value)} /></div>
              <div className="field"><label>Opt-out line</label><input value={rules.optout || ""} onChange={(e) => setRule("optout", e.target.value)} /></div>
              <div className="field"><label>Budget: enrich credits per run</label><input type="number" min="0" value={rules.max_credits ?? ""} onChange={(e) => setRule("max_credits", Number(e.target.value))} /><span className="hint">Hard stop per run, not a target.</span></div>
              <div className="rowline" style={{ gap: ".4rem", marginTop: ".4rem" }}>
                <Btn className="btn sm primary" onClick={saveRules}>Save compliance</Btn>
                <Btn className="btn sm" onClick={exportData}>Export data</Btn>
                <Btn className="btn sm" onClick={() => act({ path: "/backup", message: "Backup written to data/backups/" })}>Backup now</Btn>
              </div>
              <div className="tiny muted" style={{ marginTop: ".6rem" }}>Local SQLite · backups land in data/backups/</div>
            </div>

            <h2 className="sec" style={{ marginTop: "1rem" }}>Backup &amp; restore <span className="n">full archive</span></h2>
            <div className="card pad">
              <p className="small muted" style={{ marginTop: 0 }}>
                Export every project, setting, mailbox and encrypted credential in one archive.
                Importing replaces all current data; a pre-import snapshot is saved under <code>data/backups/</code>.
              </p>
              <div className="rowline" style={{ gap: ".5rem", marginTop: ".5rem" }}>
                <Btn className="btn sm primary" onClick={exportBackup}>Export backup</Btn>
                <Btn className="btn sm" loading={importing} onClick={() => backupInput.current?.click()}>
                  {importing ? "Importing…" : "Import backup"}
                </Btn>
                <input ref={backupInput} type="file" accept=".tar.gz,.tgz,application/gzip,application/x-gzip"
                  style={{ display: "none" }} onChange={importBackup} />
              </div>
              <div className="tiny muted" style={{ marginTop: ".6rem" }}>
                The archive contains encrypted secrets and the key needed to restore them — store it securely.
                Imports force a fresh login and keep this install's <code>BARNEY_MASTER_KEY</code> unchanged.
              </div>
            </div>
          </div>
        </div>
      ) : null}
    </>
  );
}
