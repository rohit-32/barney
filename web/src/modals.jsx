import { useEffect, useState } from "react";
import { Btn } from "./ui";
import { useQuery } from "@tanstack/react-query";
import { api } from "./api";
import { useApp } from "./ctx";

function Shell({ title, sub, children, onClose, actions }) {
  return (
    <div className="modal-bg" onClick={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="modal">
        <h3>{title}</h3>
        {sub ? <div className="sub">{sub}</div> : null}
        {children}
        <div className="actions">
          <Btn className="btn" onClick={onClose}>Cancel</Btn>
          {actions}
        </div>
      </div>
    </div>
  );
}

function Step({ n, children }) {
  return (
    <div className="rowline" style={{ alignItems: "flex-start", padding: ".22rem 0", fontSize: ".8rem" }}>
      <span className="tag acc" style={{ minWidth: "1.2rem", textAlign: "center" }}>{n}</span><span>{children}</span>
    </div>
  );
}

function Field({ label, hint, ...props }) {
  return (
    <div className="field">
      <label>{label}</label>
      <input {...props} />
      {hint ? <span className="hint">{hint}</span> : null}
    </div>
  );
}

function MailboxModal({ modal, close }) {
  const { act } = useApp();
  const prefill = (modal && modal.prefill) || {};
  const [provider, setProvider] = useState(prefill.provider || "gmail");
  const [form, setForm] = useState({
    email: prefill.email || "",
    password: "",
    display_name: "",
    host: prefill.host || "",
    port: prefill.port ? String(prefill.port) : "",
    imap_host: "",
    imap_port: "",
    username: "",
    refresh_token: "",
    client_id: "",
    client_secret: "",
    tenant_id: ""
  });
  const set = (key) => (e) => setForm((prev) => ({ ...prev, [key]: e.target.value }));

  const submit = async () => {
    const backend = provider === "m365" ? "microsoft" : provider;
    const body = { provider: backend, email: form.email.trim(), display_name: form.display_name.trim() };
    if (backend === "microsoft") {
      Object.assign(body, { refresh_token: form.refresh_token, client_id: form.client_id, client_secret: form.client_secret, tenant_id: form.tenant_id });
    } else if (backend === "gmail") {
      Object.assign(body, { password: form.password, username: form.email.trim() });
    } else {
      Object.assign(body, {
        host: form.host.trim(), port: Number(form.port) || 587,
        imap_host: form.imap_host.trim(), imap_port: Number(form.imap_port) || 993,
        username: form.username.trim() || form.email.trim(), password: form.password
      });
    }
    const result = await act({ path: "/mailboxes", body, message: "Mailbox added · SMTP and IMAP login ok" });
    if (result) close();
  };

  return (
    <Shell title="Add a mailbox" sub="One mailbox sends and reads its own replies. Add as many as you like; each warms up separately." onClose={close}
      actions={<Btn className="btn primary" onClick={submit}>Test and add</Btn>}>
      <div className="tabs">
        {[["gmail", "Gmail"], ["m365", "Microsoft 365"], ["smtp", "SMTP + IMAP"]].map(([id, label]) => (
          <Btn key={id} className={provider === id ? "on" : ""} onClick={() => setProvider(id)}>{label}</Btn>
        ))}
      </div>

      {provider === "gmail" ? (
        <>
          <Field label="Gmail address" placeholder="you@yourdomain.com" value={form.email} onChange={set("email")} />
          <Field label="App password" type="password" placeholder="16 characters, no spaces" value={form.password} onChange={set("password")} />
          <div className="card pad small" style={{ margin: ".6rem 0" }}>
            <b style={{ fontSize: ".8rem" }}>How to get the app password</b>
            <Step n="1">Google Account → <b>Security</b> → turn on <b>2-Step Verification</b>.</Step>
            <Step n="2">Security → <b>App passwords</b>. Choose <b>Other</b> and name it <code>Barney</code>.</Step>
            <Step n="3">Copy the 16-character password. It is shown once.</Step>
            <Step n="4">Paste it above. Barney tests SMTP and IMAP, then adds the mailbox.</Step>
            <div className="tiny muted" style={{ marginTop: ".35rem" }}>Works with personal Gmail and Google Workspace. No OAuth app needed.</div>
          </div>
          <Field label="Display name" placeholder="Rohit · Outworld Concepts" value={form.display_name} onChange={set("display_name")} />
        </>
      ) : null}

      {provider === "m365" ? (
        <>
          <div className="banner warn small">Microsoft 365 / Exchange Online disables SMTP and IMAP password auth. A work account needs an OAuth refresh token.</div>
          <Field label="Work email" placeholder="you@yourcompany.com" value={form.email} onChange={set("email")} />
          <Field label="Refresh token" type="password" placeholder="stored AES-GCM encrypted" value={form.refresh_token} onChange={set("refresh_token")} />
          <Field label="Client ID" value={form.client_id} onChange={set("client_id")} />
          <Field label="Client secret" type="password" value={form.client_secret} onChange={set("client_secret")} />
          <Field label="Tenant ID" placeholder="common" value={form.tenant_id} onChange={set("tenant_id")} />
          <div className="card pad small" style={{ margin: ".6rem 0" }}>
            <b style={{ fontSize: ".8rem" }}>How to connect</b>
            <Step n="1">Register an app in Entra and grant <b>Mail.Send</b> and <b>Mail.Read</b>.</Step>
            <Step n="2">Complete the consent flow once to obtain a refresh token.</Step>
            <Step n="3">Paste the refresh token, client id and secret above.</Step>
            <Step n="4">Barney tests the token, then stores it encrypted and polls the inbox.</Step>
          </div>
          <Field label="Display name" placeholder="Rohit · Outworld Concepts" value={form.display_name} onChange={set("display_name")} />
        </>
      ) : null}

      {provider === "smtp" ? (
        <>
          <Field label="Email address" placeholder="you@yourdomain.com" value={form.email} onChange={set("email")} />
          <Field label="SMTP host" placeholder="smtp.yourdomain.com" value={form.host} onChange={set("host")} />
          <Field label="SMTP port" placeholder="587" value={form.port} onChange={set("port")} />
          <Field label="IMAP host" placeholder="imap.yourdomain.com" value={form.imap_host} onChange={set("imap_host")} />
          <Field label="IMAP port" placeholder="993" value={form.imap_port} onChange={set("imap_port")} />
          <Field label="Username" placeholder="usually the full email address" value={form.username} onChange={set("username")} />
          <Field label="Password" type="password" value={form.password} onChange={set("password")} />
          <Field label="Display name" placeholder="Rohit · Outworld Concepts" value={form.display_name} onChange={set("display_name")} />
          <div className="tiny muted">Use STARTTLS on 587 or implicit TLS on 465 for SMTP, and 993 for IMAP. Test logs in without sending.</div>
        </>
      ) : null}
    </Shell>
  );
}

function ImportModal({ close }) {
  const { act, toast } = useApp();
  const [text, setText] = useState("");
  const submit = async () => {
    const result = await act({ path: "/companies/import", body: { text } });
    if (result) {
      close();
      toast(`${result.imported} domains imported · ${result.skipped} skipped`);
    }
  };
  return (
    <Shell title="Import domains" sub="One per line, or paste a CSV column. Existing domains are skipped; new ones get profiled immediately." onClose={close}
      actions={<Btn className="btn primary" onClick={submit}>Import domains</Btn>}>
      <div className="field"><label>Domains</label>
        <textarea style={{ minHeight: 120 }} value={text} onChange={(e) => setText(e.target.value)} placeholder={"acme.com\nnorthwindlabs.com\nledgerloop.de"} />
      </div>
      <div className="rowline"><span className="tag">dedupe on domain</span><span className="tag">profile queued</span><span className="tag">no credits until enrich</span></div>
    </Shell>
  );
}

function ProjectModal({ close }) {
  const { act, toast } = useApp();
  const [form, setForm] = useState({ name: "", domain: "" });
  // Analysis takes seconds; without this guard every extra click created another
  // project with the same domain.
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    if (busy) return;
    if (!form.domain.trim()) { toast("A site is required"); return; }
    setBusy(true);
    const result = await act({ path: "/projects", body: { name: form.name.trim(), domain: form.domain.trim() } });
    setBusy(false);
    if (result) {
      close();
      toast("Project created — ICP and offers drafted");
    }
  };
  return (
    <Shell title="Add a project" sub="A project is one site you sell. Its ICP, offers, sequences and mailboxes stay separate." onClose={close}
      actions={<Btn className="btn primary" onClick={submit} disabled={busy}>{busy ? "Analysing…" : "Create and analyse"}</Btn>}>
      <Field label="Project name" placeholder="Outworld Concepts" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
      <Field label="Site" placeholder="https://example.com" value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })} />
    </Shell>
  );
}

function ProjectEditModal({ close }) {
  const { S, act, toast, setView } = useApp();
  const active = (S.projects || []).find((p) => p.active) || {};
  const only = (S.projects || []).length <= 1;
  const [form, setForm] = useState({ name: S.project.name || "", description: S.project.description || "" });
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);

  const save = async () => {
    if (!form.name.trim()) { toast("A project name is required"); return; }
    setBusy(true);
    const result = await act({
      method: "PATCH",
      path: `/projects/${active.id}`,
      body: { name: form.name.trim(), description: form.description.trim() },
      message: "Project updated"
    });
    setBusy(false);
    if (result) close();
  };

  const remove = async () => {
    if (only) { toast("The only project can't be deleted"); return; }
    if (!confirming) { setConfirming(true); return; }
    setBusy(true);
    const result = await act({ method: "DELETE", path: `/projects/${active.id}`, message: "Project deleted" });
    setBusy(false);
    if (result) { setView("today"); close(); }
  };

  return (
    <Shell title="Edit project" sub="The name and description identify this workspace. ICP, offers and sequences stay in Settings." onClose={close}
      actions={<>
        <Btn className="btn danger" style={{ marginRight: "auto" }} onClick={remove} disabled={busy || only}>
          {confirming ? "Delete this project?" : "Delete project"}
        </Btn>
        <Btn className="btn primary" onClick={save} disabled={busy || !form.name.trim()}>Save changes</Btn>
      </>}>
      <Field label="Project name" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
      <div className="field">
        <label>Description</label>
        <textarea style={{ minHeight: 80 }} value={form.description} placeholder="What this project sells, and to whom."
          onChange={(e) => setForm({ ...form, description: e.target.value })} />
      </div>
      {only ? <div className="hint">The only project can't be deleted.</div> : null}
      {confirming ? <div className="hint" style={{ color: "var(--danger)" }}>Deleting removes this workspace's leads, drafts and mailboxes. Click again to confirm.</div> : null}
    </Shell>
  );
}

function PreviewModal({ modal, close }) {
  const { S } = useApp();
  const tpl = S.templates.find((t) => t.id === modal.tplId);
  const step = tpl && tpl.steps[modal.step];
  if (!tpl || !step) return null;
  const company = S.companies[0] || { name: "your company", prospects: [] };
  const prospect = company.prospects[0] || { name: "there", email: "" };
  const body = step.body.replace(/{{first_name}}/g, prospect.name.split(" ")[0]).replace(/{{company}}/g, company.name);
  return (
    <Shell title={`${tpl.name} · step ${modal.step + 1}`} sub={`Rendered for ${prospect.name}, ${company.name}. Merge tags resolved, footer appended.`} onClose={close}
      actions={<Btn className="btn primary" onClick={close}>Close</Btn>}>
      <div className="mail">
        <div className="h">To <b>{prospect.email || "no address yet"}</b><br />Subject <b>{step.subject}</b></div>
        <div className="body">{body}</div>
        <div className="foot">{`--\n${S.sending.optout || ""}\n${S.sending.postal_address || ""}`}</div>
      </div>
    </Shell>
  );
}

function EditDraftModal({ modal, close }) {
  const { act } = useApp();
  const [subject, setSubject] = useState(modal.draft.subject);
  const [body, setBody] = useState(modal.draft.body);
  const submit = async () => {
    const result = await act({ method: "PATCH", path: `/outbox/${modal.draft.id}`, body: { subject, body }, message: "Draft updated" });
    if (result) close();
  };
  return (
    <Shell title="Edit draft" sub={`${modal.draft.company} · ${modal.draft.email}`} onClose={close}
      actions={<Btn className="btn primary" onClick={submit}>Save draft</Btn>}>
      <Field label="Subject" value={subject} onChange={(e) => setSubject(e.target.value)} />
      <div className="field"><label>Body</label><textarea style={{ minHeight: 180 }} value={body} onChange={(e) => setBody(e.target.value)} /></div>
    </Shell>
  );
}

function EditReplyModal({ modal, close }) {
  const { act } = useApp();
  const [body, setBody] = useState(modal.convo.draft || "");
  const submit = async () => {
    const result = await act({ method: "PATCH", path: `/outbox/${modal.convo.draft_id}`, body: { body }, message: "Reply updated" });
    if (result) close();
  };
  return (
    <Shell title="Edit reply" sub={`${modal.convo.from} · ${modal.convo.company}`} onClose={close}
      actions={<Btn className="btn primary" onClick={submit}>Save reply</Btn>}>
      <div className="field"><label>Reply</label><textarea style={{ minHeight: 200 }} value={body} onChange={(e) => setBody(e.target.value)} /></div>
    </Shell>
  );
}

function KeyModal({ modal, close }) {
  const { act, toast } = useApp();
  const [value, setValue] = useState("");
  const [pair, setPair] = useState("");
  // Providers with a model catalogue get a picker; Serper and Enrich do not.
  const needsModel = modal.name === "ANTHROPIC_API_KEY" || modal.name === "OPENAI_API_KEY" || modal.name === "COMMANDCODE_API_KEY";
  const inferredProvider = { ANTHROPIC_API_KEY: "anthropic", OPENAI_API_KEY: "openai", COMMANDCODE_API_KEY: "commandcode" }[modal.name] || "";
  // Changing a saved model jumps straight to the catalogue; adding a key starts on the key form.
  const [provider, setProvider] = useState(modal.pickModel ? inferredProvider : "");
  const [model, setModel] = useState("");
  const [saving, setSaving] = useState(false);

  // Save the key first, then read the catalogue it unlocks. The provider comes
  // from the secret name, because the API stores keys by secret.
  const submitKey = async () => {
    if (!value.trim()) return;
    const combined = modal.name === "DATAFORSEO_LOGIN" && !pair.trim() && (() => {
      const v = value.trim().replace(/^basic\s+/i, "");
      if (v.includes(":")) return true;
      try { return atob(v.replace(/\s+/g, "")).includes(":"); } catch { return false; }
    })();
    if (modal.pairField && !pair.trim() && !combined) { toast(`${modal.pairField} is required`); return; }
    setSaving(true);
    const saved = await act({ path: `/integrations/${modal.name}`, body: { value, pair } });
    if (!saved) { setSaving(false); return; }
    // Always prove the key with a real call. The models catalogue is public on
    // some providers, so it cannot stand in for validation.
    const test = await act({ path: `/integrations/${modal.name}/test` });
    setSaving(false);
    if (!test) return;
    if (inferredProvider) {
      toast(`${modal.name}: ${test.test}`);
      setProvider(inferredProvider);
    } else {
      close();
      toast(`${modal.name}: ${test.test}`);
    }
  };

  const catalogue = useQuery({
    queryKey: ["models", provider],
    queryFn: () => api.models(provider),
    enabled: Boolean(provider)
  });

  useEffect(() => {
    if (!catalogue.data) return;
    if (!model) setModel(catalogue.data.selected || catalogue.data.default || "");
  }, [catalogue.data]);

  const chooseModel = async () => {
    if (!model) return;
    setSaving(true);
    const saved = await act({ method: "PUT", path: "/model", body: { provider, model }, message: `Model set to ${model}` });
    setSaving(false);
    if (saved) close();
  };

  if (needsModel && provider) {
    return (
      <Shell title={`Choose a model`} sub={`${provider} answered. Pick the model the writer, replies and assistant will use.`}
        onClose={close}
        actions={<Btn className="btn primary" onClick={chooseModel} disabled={saving || !model}>Use this model</Btn>}>
        {catalogue.isLoading ? <div className="hint">Loading the catalogue…</div> : null}
        {catalogue.error ? <div className="banner bad small">{catalogue.error.message}</div> : null}
        {catalogue.data ? (
          <>
            <div className="field">
              <label>Model</label>
              <select value={model} onChange={(e) => setModel(e.target.value)}>
                {(catalogue.data.models || []).map((m) => (
                  <option key={m.id} value={m.id}>{m.name} · {m.id}</option>
                ))}
              </select>
              <span className="hint">Only models this key can call are listed. Switching applies immediately, no restart.</span>
            </div>
          </>
        ) : null}
      </Shell>
    );
  }

  return (
    <Shell title={`Add ${modal.name}`} sub="Stored AES-GCM encrypted on this machine." onClose={close}
      actions={<Btn className="btn primary" onClick={submitKey} disabled={saving}>{needsModel ? "Save key" : "Save and test"}</Btn>}>
      <Field label={modal.pairField ? "Login" : "API key"} type="text" value={value} onChange={(e) => setValue(e.target.value)}
        hint={modal.name === "DATAFORSEO_LOGIN" ? "Login, login:password, or base64 of login:password." : (needsModel ? "The key is tested, then you choose a model." : undefined)} />
      {modal.pairField ? (
        <Field label="Password" type="password" value={pair} onChange={(e) => setPair(e.target.value)}
          hint="Leave blank if the login field already contains login:password or its base64." />
      ) : null}
      {needsModel ? <div className="hint">Using {inferredProvider || "this provider"}; models load after the key is saved.</div> : null}
    </Shell>
  );
}

function DeleteKeyModal({ modal, close }) {
  const { act, toast } = useApp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const remove = async () => {
    setBusy(true);
    setError("");
    try {
      const result = await act({ method: "DELETE", path: `/integrations/${modal.name}`, message: "Key deleted" });
      if (!result) { setError("Could not delete the key"); return; }
      close();
      if (result.env) toast("Removed from the store, but it is still set in the environment");
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Shell title={`Delete ${modal.name}?`}
      sub="The stored key is erased and every provider call that needs it stops until you add a new one. This cannot be undone."
      onClose={close}
      actions={<Btn className="btn danger" onClick={remove} disabled={busy}>{busy ? "Deleting…" : "Delete key"}</Btn>}>
      <div className="banner warn small">Runs that need this provider will be skipped, not failed silently.</div>
      {error ? <div className="banner bad small" style={{ marginTop: ".5rem" }}>{error}</div> : null}
    </Shell>
  );
}

function TemplateModal({ modal, close }) {
  const { S, act, toast } = useApp();
  const existing = (S.templates || []).find((t) => t.id === modal.tplId);
  const baseSteps = existing ? existing.steps.map((st) => ({ ...st })) : [];
  const initialSteps = modal.addStep && baseSteps.length < 3
    ? [...baseSteps, { delay: "", delay_hours: 0, subject: "", body: "" }]
    : baseSteps;
  const [form, setForm] = useState({
    name: existing ? existing.name : "",
    offer: existing ? (existing.offer || "") : ((S.offers || [])[0]?.id || ""),
    steps: initialSteps.length ? initialSteps : [{ delay: "", delay_hours: 0, subject: "", body: "" }]
  });
  const setStep = (i, key, value) => setForm((prev) => ({
    ...prev,
    steps: prev.steps.map((st, j) => (j === i ? { ...st, [key]: value } : st))
  }));
  const addStep = () => {
    if (form.steps.length >= 3) { toast("A sequence is at most three steps"); return; }
    setForm((prev) => ({ ...prev, steps: [...prev.steps, { delay: "", delay_hours: 0, subject: "", body: "" }] }));
  };
  const removeStep = (i) => setForm((prev) => ({ ...prev, steps: prev.steps.filter((_, j) => j !== i) }));

  const save = async () => {
    if (!form.name.trim()) { toast("A sequence name is required"); return; }
    const steps = form.steps.map((st) => ({
      subject: (st.subject || "").trim(),
      body: (st.body || "").trim(),
      delay: (st.delay || "").trim(),
      delay_hours: Number(st.delay_hours) || 0
    }));
    if (!steps.length || steps.some((st) => !st.subject || !st.body)) {
      toast("Every step needs a subject and a body");
      return;
    }
    const path = existing ? `/templates/${existing.id}` : "/templates";
    const method = existing ? "PATCH" : "POST";
    const result = await act({
      method,
      path,
      body: { name: form.name.trim(), offer: form.offer || "", steps },
      message: existing ? "Sequence updated" : "Sequence created"
    });
    if (result) close();
  };

  return (
    <Shell title={existing ? "Edit sequence" : "New sequence"} sub="Up to three steps. Delays default to 72-hour gaps between follow-ups." onClose={close}
      actions={<Btn className="btn primary" onClick={save}>Save sequence</Btn>}>
      <Field label="Name" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
      <div className="field">
        <label>Offer</label>
        <select value={form.offer} onChange={(e) => setForm({ ...form, offer: e.target.value })}>
          <option value="">No offer</option>
          {(S.offers || []).map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
        </select>
      </div>
      {form.steps.map((st, i) => (
        <div className="card pad small" style={{ marginBottom: ".6rem" }} key={i}>
          <div className="rowline spread" style={{ marginBottom: ".4rem" }}>
            <b className="small">Step {i + 1}</b>
            {form.steps.length > 1 ? <Btn className="btn sm ghost" onClick={() => removeStep(i)}>Remove</Btn> : null}
          </div>
          <Field label="Delay label" placeholder={i === 0 ? "Day 0" : "Day 3"} value={st.delay || ""} onChange={(e) => setStep(i, "delay", e.target.value)} />
          <div className="field"><label>Subject</label><input value={st.subject || ""} onChange={(e) => setStep(i, "subject", e.target.value)} /></div>
          <div className="field"><label>Body</label><textarea style={{ minHeight: 90 }} value={st.body || ""} onChange={(e) => setStep(i, "body", e.target.value)} /></div>
          <div className="field"><label>Delay hours</label><input type="number" min="0" value={st.delay_hours || 0} onChange={(e) => setStep(i, "delay_hours", Number(e.target.value))} /></div>
        </div>
      ))}
      <Btn className="btn sm" onClick={addStep} disabled={form.steps.length >= 3}>Add step</Btn>
    </Shell>
  );
}

export function ModalRoot({ modal, close }) {
  if (!modal) return null;
  switch (modal.type) {
    case "mailbox": return <MailboxModal modal={modal} close={close} />;
    case "template": return <TemplateModal modal={modal} close={close} />;
    case "import": return <ImportModal close={close} />;
    case "project": return <ProjectModal close={close} />;
    case "project-edit": return <ProjectEditModal close={close} />;
    case "preview": return <PreviewModal modal={modal} close={close} />;
    case "editDraft": return <EditDraftModal modal={modal} close={close} />;
    case "editReply": return <EditReplyModal modal={modal} close={close} />;
    case "key": return <KeyModal modal={modal} close={close} />;
    case "delete-key": return <DeleteKeyModal modal={modal} close={close} />;
    default: return null;
  }
}
