const BASE = "/api/v1";

function withQuery(path, params) {
  const qs = new URLSearchParams();
  Object.entries(params || {}).forEach(([key, value]) => {
    if (value === "" || value === null || value === undefined || value === false) return;
    qs.set(key, String(value));
  });
  const encoded = qs.toString();
  return encoded ? `${path}?${encoded}` : path;
}

let accessToken = null;
let refreshing = null;

export function setAccessToken(token) {
  accessToken = token || null;
}

async function raw(method, path, body, token) {
  const res = await fetch(BASE + path, {
    method,
    credentials: "same-origin",
    headers: {
      ...(body ? { "content-type": "application/json" } : {}),
      ...(token ? { authorization: `Bearer ${token}` } : {})
    },
    body: body ? JSON.stringify(body) : undefined
  });
  let data = null;
  try { data = await res.json(); } catch {}
  return { res, data };
}

function failure(res, data) {
  const err = new Error((data && data.error) || `${res.status} ${res.statusText}`);
  err.status = res.status;
  return err;
}

async function request(method, path, body) {
  const { res, data } = await raw(method, path, body, accessToken);
  if (res.ok) return data;
  if (res.status !== 401) throw failure(res, data);

  // One silent refresh, then retry once. A failed refresh ends the session.
  try {
    await refresh();
  } catch {
    window.dispatchEvent(new Event("barney:unauthorized"));
    throw failure(res, data);
  }
  const retry = await raw(method, path, body, accessToken);
  if (retry.res.ok) return retry.data;
  if (retry.res.status === 401) window.dispatchEvent(new Event("barney:unauthorized"));
  throw failure(retry.res, retry.data);
}

export async function login(username, password) {
  const { res, data } = await raw("POST", "/auth/login", { username, password }, null);
  if (!res.ok) throw failure(res, data);
  accessToken = data.access_token;
  return data;
}

export async function refresh() {
  if (refreshing) return refreshing;
  refreshing = (async () => {
    const { res, data } = await raw("POST", "/auth/refresh", null, null);
    if (!res.ok) throw failure(res, data);
    accessToken = data.access_token;
    return data;
  })().finally(() => { refreshing = null; });
  return refreshing;
}

export async function logout() {
  try { await raw("POST", "/auth/logout", null, accessToken); } catch {}
  accessToken = null;
}

async function authFetch(path, init = {}) {
  const make = () => {
    const headers = new Headers(init.headers || {});
    if (accessToken) headers.set("authorization", `Bearer ${accessToken}`);
    return fetch(BASE + path, { credentials: "same-origin", ...init, headers });
  };
  let res = await make();
  if (res.status !== 401) return res;
  try {
    await refresh();
  } catch {
    window.dispatchEvent(new Event("barney:unauthorized"));
    throw failure(res, null);
  }
  res = await make();
  if (res.status === 401) window.dispatchEvent(new Event("barney:unauthorized"));
  return res;
}

async function downloadFile(path, fallbackName) {
  const res = await authFetch(path);
  if (!res.ok) {
    let data = null;
    try { data = await res.json(); } catch {}
    throw failure(res, data);
  }
  const disposition = res.headers.get("content-disposition") || "";
  const match = /filename="?([^";]+)"?/.exec(disposition);
  const url = URL.createObjectURL(await res.blob());
  const link = document.createElement("a");
  link.href = url;
  link.download = match ? match[1] : fallbackName;
  link.click();
  URL.revokeObjectURL(url);
}

async function downloadCSV() {
  return downloadFile("/export", "barney-export.csv");
}

async function uploadBackup(file) {
  const form = new FormData();
  form.append("backup", file, file.name || "barney-backup.tar.gz");
  const res = await authFetch("/backup/import", { method: "POST", body: form });
  let data = null;
  try { data = await res.json(); } catch {}
  if (!res.ok) throw failure(res, data);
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
  deleteIntegration: (name) => request("DELETE", `/integrations/${name}`),
  setIntegration: (name, value) => request("POST", `/integrations/${name}`, { value }),
  models: (provider) => request("GET", `/models?provider=${encodeURIComponent(provider)}`),
  setModel: (provider, model) => request("PUT", "/model", { provider, model }),
  pause: (paused, reason = "operator") => request("PUT", "/pause", { paused, reason }),
  backup: () => request("POST", "/backup", {}),
  exportBackup: () => downloadFile("/backup/export", "barney-backup.tar.gz"),
  importBackup: (file) => uploadBackup(file),
  logs: (params) => request("GET", withQuery("/admin/logs", params)),
  exportLogs: (params) => downloadFile(withQuery("/admin/logs/export", params), "barney-logs.csv"),
  createProject: (name, domain) => request("POST", "/projects", { name, domain }),
  switchProject: (id) => request("POST", `/projects/${id}/activate`, {}),
  updateProject: (id, name, description) => request("PATCH", `/projects/${id}`, { name, description }),
  deleteProject: (id) => request("DELETE", `/projects/${id}`),
  exportCSV: downloadCSV,
  chatThread: () => request("GET", "/chat/thread"),
  chatClear: () => request("DELETE", "/chat/thread"),
  chat: (message, view) => request("POST", "/chat", { message, view }),
  chatUndo: (id) => request("POST", `/chat/undo/${id}`, {}),
  login, refresh, logout
};
