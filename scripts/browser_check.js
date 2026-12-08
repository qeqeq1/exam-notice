// 用 Chrome DevTools Protocol 逐页打开后台，收集渲染结果与控制台异常。
// 只做文本判断，不截图。
const { spawn } = require("child_process");
const WebSocket = require("ws");
const http = require("http");

const CHROME = "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = 9333;
const BASE = process.argv[2] || "http://127.0.0.1:8083";
const TOKEN = process.argv[3] || "";
const ROUTES = ["/", "/crawl", "/notices", "/exams", "/keys", "/rules", "/audit"];

function getJSON(path) {
  return new Promise((resolve, reject) => {
    http
      .get({ host: "127.0.0.1", port: PORT, path }, (res) => {
        let b = "";
        res.on("data", (d) => (b += d));
        res.on("end", () => {
          try {
            resolve(JSON.parse(b));
          } catch (e) {
            reject(e);
          }
        });
      })
      .on("error", reject);
  });
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  const chrome = spawn(CHROME, [
    "--headless=new",
    "--disable-gpu",
    "--no-first-run",
    "--no-default-browser-check",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + process.env.TEMP + "\\nv-profile",
    "about:blank",
  ]);
  chrome.stderr.on("data", () => {});

  let target = null;
  for (let i = 0; i < 40 && !target; i++) {
    await sleep(250);
    try {
      const list = await getJSON("/json/list");
      target = list.find((t) => t.type === "page");
    } catch {}
  }
  if (!target) {
    console.log("无法连接 Chrome");
    chrome.kill();
    process.exit(1);
  }

  const ws = new WebSocket(target.webSocketDebuggerUrl, { perMessageDeflate: false });
  let id = 0;
  const pending = new Map();
  const errors = [];
  let loaded = false;

  ws.on("message", (raw) => {
    const msg = JSON.parse(raw);
    if (msg.id && pending.has(msg.id)) {
      pending.get(msg.id)(msg.result);
      pending.delete(msg.id);
      return;
    }
    if (msg.method === "Runtime.exceptionThrown") {
      const d = msg.params.exceptionDetails;
      errors.push("异常: " + (d.exception?.description || d.text));
    }
    if (msg.method === "Runtime.consoleAPICalled" && msg.params.type === "error") {
      errors.push("console.error: " + msg.params.args.map((a) => a.value ?? a.description).join(" "));
    }
    if (msg.method === "Page.loadEventFired") loaded = true;
  });

  const send = (method, params = {}) =>
    new Promise((resolve) => {
      const mid = ++id;
      pending.set(mid, resolve);
      ws.send(JSON.stringify({ id: mid, method, params }));
    });

  await new Promise((r) => ws.on("open", r));
  await send("Page.enable");
  await send("Runtime.enable");
  await send("Network.enable");

  if (TOKEN) {
    await send("Network.setCookie", {
      name: "nx_session",
      value: TOKEN,
      domain: "127.0.0.1",
      path: "/",
    });
  }

  for (const r of ROUTES) {
    errors.length = 0;
    loaded = false;
    await send("Page.navigate", { url: BASE + "/admin/#" + r });
    for (let i = 0; i < 40 && !loaded; i++) await sleep(150);
    await sleep(1200);
    const res = await send("Runtime.evaluate", {
      expression:
        "JSON.stringify({url: location.hash, text: document.body.innerText.replace(/\\s+/g,' ').slice(0,180), cards: document.querySelectorAll('.card,.metric').length, rows: document.querySelectorAll('.el-table__row').length})",
      returnByValue: true,
    });
    let info = {};
    try {
      info = JSON.parse(res.result.value);
    } catch {
      info = { text: "解析失败: " + res.result.value };
    }
    console.log(
      `\n[${r}] hash=${info.url} 卡片=${info.cards} 表格行=${info.rows}\n  ${info.text}`
    );
    if (errors.length) console.log("  错误: " + errors.slice(0, 3).join(" | "));
  }

  ws.close();
  chrome.kill();
  setTimeout(() => process.exit(0), 300);
})();
