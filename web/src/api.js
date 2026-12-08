// 接口封装。后台页面与 /api/v1 同源，登录后凭 cookie 里的会话令牌访问。
// 页面用 hash 路由，路径形如 /admin/#/crawl，所以这里按 pathname 反推子路径前缀。

const trimmed = location.pathname.replace(/\/+$/, "");
const ROOT = trimmed.endsWith("/admin") ? trimmed.slice(0, -"/admin".length) : "";
export const API = ROOT + "/api/v1";

// 会话失效时由 App 统一跳登录页。
export const authEvents = new EventTarget();

export class ApiError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}

async function request(path, { method = "GET", body, raw = false } = {}) {
  const opt = { method, credentials: "same-origin", headers: {} };
  if (body !== undefined) {
    opt.headers["Content-Type"] = "application/json";
    opt.body = JSON.stringify(body);
  }
  const r = await fetch(API + path, opt);
  if (r.status === 401) {
    authEvents.dispatchEvent(new Event("unauthorized"));
  }
  if (raw) {
    if (!r.ok) throw new ApiError(r.status, "请求失败");
    return r;
  }
  const text = await r.text();
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    throw new ApiError(r.status, "响应不是 JSON");
  }
  if (!r.ok) {
    throw new ApiError(r.status, (data && (data.error || data.message)) || `HTTP ${r.status}`);
  }
  return data;
}

export const api = {
  login: (id, secret) => request("/admin/login", { method: "POST", body: { id, secret } }),
  logout: () => request("/admin/logout", { method: "POST" }),
  me: () => request("/admin/me"),
  status: () => request("/admin/status"),
  overview: () => request("/admin/overview"),
  crawls: () => request("/admin/crawls"),
  crawl: (sync) => request("/admin/crawl" + (sync ? "?sync=1" : ""), { method: "POST" }),
  crawlSettings: () => request("/admin/crawl/settings"),
  saveCrawlSettings: (body) => request("/admin/crawl/settings", { method: "PATCH", body }),
  notices: (q) => request("/notices?" + new URLSearchParams(q).toString()),
  notice: (id) => request("/notices/" + id),
  exams: () => request("/exams"),
  exam: (id) => request("/exams/" + id),
  // 逐人名单只在管理接口下提供，需要管理凭据或后台会话。
  examRoster: (id, q) =>
    request("/admin/exams/" + encodeURIComponent(id) + "/roster?" + new URLSearchParams(q || {}).toString()),
  rosterURL: (id, q) =>
    API + "/admin/exams/" + encodeURIComponent(id) + "/roster?" +
    new URLSearchParams({ ...(q || {}), format: "csv" }).toString(),
  keys: () => request("/admin/keys"),
  createKey: (body) => request("/admin/keys", { method: "POST", body }),
  updateKey: (id, body) => request("/admin/keys/" + encodeURIComponent(id), { method: "PATCH", body }),
  deleteKey: (id) => request("/admin/keys/" + encodeURIComponent(id), { method: "DELETE" }),
  rules: () => request("/admin/rules"),
  saveRules: (body) => request("/admin/rules", { method: "PUT", body }),
  audit: () => request("/admin/audit"),
  fileURL: (key) => API + "/files/" + key,
};
