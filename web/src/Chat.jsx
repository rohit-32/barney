import { useEffect, useMemo, useRef, useState } from "react";
import { Btn } from "./ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./api";
import { useApp } from "./ctx";
import MD from "./md.jsx";

const OPENERS = {
  setup: ["Review my ICP", "Suggest three offers", "Change the target industries"],
  leads: ["Why does the top company score highest?", "Find more companies like these", "Browse their site"],
  sequences: ["Draft a three-step sequence", "Tighten the follow-ups", "Pause this sequence"],
  outbox: ["Which drafts are weakest?", "Reject the risky ones"],
  inbox: ["What should I reply?", "Snooze this thread 90 days"],
  signals: ["Which signals should I confirm?", "Turn on SERP rank"],
  settings: ["Add a mailbox", "Lower the daily cap", "Set the postal address"],
  today: ["What should I do next?", "Change my ICP", "Create a sequence"]
};

export default function Chat() {
  const { S, view, setView, openModal, toast } = useApp();
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState("");
  const scroller = useRef(null);

  const activeID = (S.projects || []).find((p) => p.active)?.id || "";
  // The thread is per workspace, so the active project is part of the key: a
  // switch must never show the previous project's messages.
  const thread = useQuery({
    queryKey: ["chat", activeID],
    queryFn: api.chatThread,
    enabled: !!S.capabilities?.chat,
    refetchOnWindowFocus: true
  });

  const send = useMutation({
    mutationFn: (message) => api.chat(message, view),
    onSuccess: (reply) => {
      queryClient.invalidateQueries({ queryKey: ["chat", activeID] });
      queryClient.invalidateQueries({ queryKey: ["state"] });
      reply.tool_runs?.forEach((run) => {
        if (run.name === "open_mailbox_form") {
          openModal({ type: "mailbox", prefill: run.extra?.prefill || {} });
        }
      });
      if (reply.tool_runs?.some((r) => /ICP|offers|sequence|rules/.test(r.summary))) setView(view);
    },
    onError: (err) => toast(err.message)
  });

  const undo = useMutation({
    mutationFn: (id) => api.chatUndo(id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["chat", activeID] });
      queryClient.invalidateQueries({ queryKey: ["state"] });
      toast("Change reverted");
    },
    onError: (err) => toast(err.message)
  });

  const messages = thread.data?.messages || [];
  useEffect(() => {
    if (open && scroller.current) scroller.current.scrollTop = scroller.current.scrollHeight;
  }, [open, messages.length, send.isPending, send.variables]);

  const chips = useMemo(() => OPENERS[view] || OPENERS.today, [view]);
  const enabled = !!S.capabilities?.chat;

  const submit = (text) => {
    const message = (text ?? draft).trim();
    if (!message || send.isPending) return;
    setDraft("");
    return send.mutateAsync(message).catch(() => {});
  };

  if (!open) {
    return (
      <Btn className="chat-fab" onClick={() => setOpen(true)} title="Chat with the assistant" aria-label="Open assistant chat">
        <svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
          <path d="M4 5.5A2.5 2.5 0 0 1 6.5 3h11A2.5 2.5 0 0 1 20 5.5v7a2.5 2.5 0 0 1-2.5 2.5H10l-4.4 3.6c-.6.5-1.6.1-1.6-.8V5.5Z"
            fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinejoin="round" />
          <circle cx="8.5" cy="9" r="1" fill="currentColor" />
          <circle cx="12" cy="9" r="1" fill="currentColor" />
          <circle cx="15.5" cy="9" r="1" fill="currentColor" />
        </svg>
        <span className="chat-fab-label">Assistant</span>
      </Btn>
    );
  }

  return (
    <>
      <div className="chat-backdrop" onClick={() => setOpen(false)} aria-hidden="true" />
      <aside className="chat">
      <header>
        <b>Assistant</b>
        <span className="tiny muted" title="The assistant only sees this project">
          only {S.project.domain || S.project.name || "this project"}
        </span>
        <span style={{ flex: 1 }} />
        <Btn className="btn ghost sm" title="Start over" onClick={() => api.chatClear().then(() => queryClient.invalidateQueries({ queryKey: ["chat", activeID] }))}>Clear</Btn>
        <Btn className="btn ghost sm" onClick={() => setOpen(false)} title="Close" aria-label="Close assistant">×</Btn>
      </header>

      {!enabled ? (
        <div className="chat-empty">
          <p>The assistant needs a tool-capable model key.</p>
          <p className="tiny muted">Add an Anthropic, OpenAI or CommandCode key in Settings, then pick a model.</p>
          <Btn className="btn sm" onClick={() => setView("settings")}>Open Settings</Btn>
        </div>
      ) : (
        <>
          <div className="chat-log" ref={scroller}>
            {messages.length === 0 ? (
              <div className="chat-empty">
                <p>Ask me to change the ICP, research a site, or write a sequence.</p>
                <div className="chips">
                  {chips.map((c) => <Btn className="chip" key={c} onClick={() => submit(c)}>{c}</Btn>)}
                </div>
              </div>
            ) : messages.map((m) => (
              <div className={`chat-msg ${m.role}`} key={m.id}>
                <div className="who">{m.role === "user" ? "You" : "Barney"}</div>
                <div className="body">{m.role === "user" ? m.content : <MD text={m.content} />}</div>
                {m.tool_calls?.length ? (
                  <div className="chips">
                    {m.tool_calls.map((c, i) => <span className="tag" key={i}>{c.name} · {c.summary}</span>)}
                  </div>
                ) : null}
              </div>
            ))}
            {send.isPending && send.variables ? (
              <div className="chat-msg user"><div className="who">You</div><div className="body">{send.variables}</div></div>
            ) : null}
            {send.isPending ? <div className="chat-msg assistant"><div className="who">Barney</div><div className="body muted">Thinking…</div></div> : null}
            {send.data?.undo?.length ? (
              <div className="chips" style={{ padding: "0 .9rem .4rem" }}>
                {send.data.undo.map((u) => (
                  <Btn className="chip" key={u.id} onClick={() => undo.mutateAsync(u.id).catch(() => {})}>Undo {u.target}</Btn>
                ))}
              </div>
            ) : null}
          </div>

          <div className="chat-input">
            <textarea
              value={draft}
              placeholder="Ask Barney…"
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); submit(); }
              }}
            />
            <Btn className="btn primary sm" onClick={() => submit()} disabled={send.isPending || !draft.trim()}>Send</Btn>
          </div>
        </>
      )}
      </aside>
    </>
  );
}
