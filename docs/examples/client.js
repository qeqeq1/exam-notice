#!/usr/bin/env node
// exam-notice 客户端示例：只用 Node 内置模块，Node 18 及以上可直接运行。
//
// 用法：
//     export NJ_BASE=http://127.0.0.1:8081
//     export NJ_KEY_ID=local
//     export NJ_KEY_SECRET=<密钥>
//     node client.js 202401010001
//     node client.js --exams
//     node client.js --notices 5

const crypto = require("node:crypto");

const BASE = (process.env.NJ_BASE || "http://127.0.0.1:8081").replace(/\/+$/, "");
const KEY_ID = process.env.NJ_KEY_ID || "";
const SECRET = process.env.NJ_KEY_SECRET || "";

class ExamClient {
  constructor(base, keyId, secret, timeoutMs = 15000) {
    this.base = base.replace(/\/+$/, "");
    this.keyId = keyId;
    this.secret = secret;
    this.timeoutMs = timeoutMs;
  }

  // 五行原文，顺序固定：方法、路径、原始查询串、时间戳、随机串。
  sign(method, path, rawQuery, ts, nonce) {
    const canonical = [method.toUpperCase(), path, rawQuery, ts, nonce].join("\n");
    return crypto.createHmac("sha256", this.secret).update(canonical).digest("hex");
  }

  async get(path, params = {}) {
    // 查询串自己拼，拼出来什么就签什么，只编码一次。
    const rawQuery = new URLSearchParams(params).toString();
    const ts = String(Math.floor(Date.now() / 1000));
    const nonce = crypto.randomUUID().replace(/-/g, "");

    const url = this.base + path + (rawQuery ? "?" + rawQuery : "");
    const ac = new AbortController();
    const timer = setTimeout(() => ac.abort(), this.timeoutMs);
    try {
      const resp = await fetch(url, {
        headers: {
          "X-Key-Id": this.keyId,
          "X-Timestamp": ts,
          "X-Nonce": nonce,
          "X-Signature": this.sign("GET", path, rawQuery, ts, nonce),
          Accept: "application/json",
        },
        signal: ac.signal,
      });
      const text = await resp.text();
      if (!resp.ok) {
        throw new Error(`HTTP ${resp.status} ${JSON.stringify(text)}`);
      }
      return JSON.parse(text);
    } finally {
      clearTimeout(timer);
    }
  }

  seat(sid) {
    return this.get("/api/v1/seat", { sid });
  }

  exams() {
    return this.get("/api/v1/exams");
  }

  notices({ limit = 20, category, q } = {}) {
    const params = { limit };
    if (category) params.category = category;
    if (q) params.q = q;
    return this.get("/api/v1/notices", params);
  }
}

async function main(argv) {
  if (!KEY_ID || !SECRET) {
    console.error("先设置环境变量 NJ_KEY_ID 与 NJ_KEY_SECRET");
    process.exit(2);
  }
  const cli = new ExamClient(BASE, KEY_ID, SECRET);

  if (argv.length === 0) {
    console.log(JSON.stringify(await cli.get("/api/v1/meta"), null, 2));
  } else if (argv[0] === "--exams") {
    const data = await cli.exams();
    for (const e of data.exams) {
      console.log(`${e.exam_date} ${e.exam_start}  ${e.course}  ${e.location}  座位 ${e.seats}`);
    }
  } else if (argv[0] === "--notices") {
    const data = await cli.notices({ limit: Number(argv[1] || 5) });
    console.log(`共 ${data.total} 条`);
    for (const n of data.items) {
      console.log(`${n.date}  ${n.category}  ${n.title.slice(0, 60)}`);
    }
  } else {
    console.log(JSON.stringify(await cli.seat(argv[0]), null, 2));
  }
}

main(process.argv.slice(2)).catch((err) => {
  console.error(err.message);
  process.exit(1);
});
