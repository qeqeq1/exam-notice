// 调用验证的端到端测试客户端。只在本地联调时使用，不参与构建。
// 默认从 config.json 读取第一组凭据，无需手动导出密钥。
// 用法：node scripts/sign_test.js [baseURL]
const crypto = require("crypto");
const fs = require("fs");
const path = require("path");

const cfgPath = process.env.CONFIG || path.join(__dirname, "..", "config.json");
let cfg = { api_keys: [], base_path: "" };
try {
  cfg = JSON.parse(fs.readFileSync(cfgPath, "utf8"));
} catch (e) {
  console.error("读取配置失败：" + cfgPath + "，" + e.message);
  process.exit(1);
}

const KEY = process.env.KEY_ID || (cfg.api_keys[0] && cfg.api_keys[0].id) || "local";
const SECRET = process.env.KEY_SECRET || (cfg.api_keys[0] && cfg.api_keys[0].secret) || "";
const PORT = (cfg.listen || ":8080").replace(/^.*:/, "");
const BASE =
  process.env.BASE ||
  process.argv[2] ||
  "http://127.0.0.1:" + (PORT === "8080" ? "8080" : PORT);
const PREFIX = cfg.base_path || "";

if (!SECRET) {
  console.error("配置里没有可用密钥，先用 examd key 生成一组。");
  process.exit(1);
}

function sign(method, path, query, ts, nonce) {
  const canon = [method.toUpperCase(), path, query, ts, nonce].join("\n");
  return crypto.createHmac("sha256", SECRET).update(canon).digest("hex");
}

async function call(method, p, query, opts = {}) {
  const ts = opts.ts || String(Math.floor(Date.now() / 1000));
  const nonce = opts.nonce || crypto.randomBytes(8).toString("hex");
  const sig = opts.sig || sign(method, PREFIX + p, query, ts, nonce);
  const headers = {
    "X-Key-Id": opts.keyId || KEY,
    "X-Timestamp": ts,
    "X-Nonce": nonce,
    "X-Signature": sig,
  };
  const url = BASE + PREFIX + p + (query ? "?" + query : "");
  const r = await fetch(url, { method, headers });
  return {
    status: r.status,
    body: await r.text(),
    replay: r.headers.get("x-replay") || "",
    nonce,
    ts,
  };
}

(async () => {
  const cases = [];
  const rec = (name, r, extra = "") =>
    cases.push([name, r.status, (r.body || "").slice(0, 110) + extra]);

  rec("健康检查（免签）", await call("GET", "/healthz", ""));
  rec(
    "座位查询（无凭据）",
    await fetch(BASE + PREFIX + "/api/v1/seat?sid=202401010001").then(async (r) => ({
      status: r.status,
      body: await r.text(),
    }))
  );
  rec("座位查询（签名错误）", await call("GET", "/api/v1/seat", "sid=202401010001", { sig: "deadbeef" }));
  rec(
    "座位查询（时间戳过期）",
    await call("GET", "/api/v1/seat", "sid=202401010001", {
      ts: String(Math.floor(Date.now() / 1000) - 3600),
    })
  );

  const ok = await call("GET", "/api/v1/seat", "sid=202401010001");
  rec("座位查询（正常）", ok);
  const dup = await call("GET", "/api/v1/seat", "sid=202401010001", { nonce: ok.nonce, ts: ok.ts });
  rec(
    "随机串重放",
    dup,
    "  X-Replay=" + (dup.replay || "无") + (dup.body === ok.body ? "  与首次一致" : "  与首次不同")
  );

  const exams = await call("GET", "/api/v1/exams", "");
  rec("考试列表", exams);
  rec("通知列表", await call("GET", "/api/v1/notices", "limit=2"));

  // 取第一份真实签到单的 file_key，避免硬编码过期键值。
  let fileKey = "";
  try {
    const list = JSON.parse(exams.body);
    const first = (list.exams || []).find((e) => e.source_file);
    fileKey = first ? first.source_file : "";
  } catch (e) {}
  if (fileKey) rec("源文件下载", await call("GET", "/api/v1/files/" + fileKey, ""));
  else rec("源文件下载", { status: "-", body: "当前数据里没有签到单" });

  // 限流：连续请求，超出桶容量应出现 429
  let codes = {};
  for (let i = 0; i < 140; i++) {
    const r = await call("GET", "/api/v1/meta", "");
    codes[r.status] = (codes[r.status] || 0) + 1;
  }
  cases.push(["限流（连打 140 次）", Object.keys(codes).join("/"), JSON.stringify(codes)]);

  const w = [18, 22, 8];
  for (const [n, s, b] of cases) {
    console.log(n.padEnd(w[0], " ") + String(s).padEnd(w[2], " ") + b);
  }
})();
