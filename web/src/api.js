const BASE = "/api/v1";

async function request(method, path, body) {
  const res = await fetch(BASE + path, {
    method,
    headers: body ? { "content-type": "application/json" } : {},
    body: body ? JSON.stringify(body) : undefined
  });
  let data = null;
  try { data = await res.json(); } catch {}
  if (!res.ok) throw new Error((data && data.error) || `${res.status} ${res.statusText}`);
  return data;
}

export const api = {
  request,
  getState: () => request("GET", "/ui/state"),
  analyse: (domain) => request("POST", "/setup/analyse", { domain }),
  apply: (payload) => request("POST", "/setup/apply", payload),
  complete: () => request("POST", "/setup/complete", {}),
  discover: () => request("POST", "/discover", {}),
  importDomains: (text) => request("POST", "/companies/import", { text }),
  addMailbox: (payload) => request("POST", "/mailboxes", payload),
  testMailbox: (id) => request("POST", `/mailboxes/${id}/test`, {}),
  enroll: (templateID, companyIDs) =>
    request("POST", "/campaigns/enroll", { template_id: templateID, company_ids: companyIDs }),
  campaignStatus: (id, status) => request("PATCH", `/campaigns/${id}`, { status }),
  approve: (id) => request("POST", `/outbox/${id}/approve`, {}),
  reject: (id) => request("POST", `/outbox/${id}/reject`, {}),
  bulkApprove: (campaignID = "") => request("POST", "/outbox/approve", { campaign_id: campaignID }),
  bulkReject: (ids) => request("POST", "/outbox/reject", { ids }),
  editDraft: (id, data) => request("PATCH", `/outbox/${id}`, data),
  snooze: (id, days) => request("POST", `/conversations/${id}/snooze`, { days }),
  suppress: (value, kind, reason, conversationID) =>
    request("POST", "/suppressions", { value, kind, reason, conversation_id: conversationID }),
  signal: (code, status) => request("PATCH", `/signals/${code}`, { status }),
  testIntegration: (name) => request("POST", `/integrations/${name}/test`, {}),
  setIntegration: (name, value) => request("POST", `/integrations/${name}`, { value }),
  pause: (paused, reason = "operator") => request("PUT", "/pause", { paused, reason }),
  backup: () => request("POST", "/backup", {}),
  createProject: (name, domain) => request("POST", "/projects", { name, domain }),
  exportURL: () => BASE + "/export",
  chatThread: () => request("GET", "/chat/thread"),
  chatClear: () => request("DELETE", "/chat/thread"),
  chat: (message, view) => request("POST", "/chat", { message, view }),
  chatUndo: (id) => request("POST", `/chat/undo/${id}`, {})
};
