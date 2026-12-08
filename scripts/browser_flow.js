// 交互检查：登录表单、通知抽屉、考场抽屉。
// 只读取页面文本判断结果，不截图。
const { spawn } = require("child_process");
const WebSocket = require("ws");
const http = require("http");

const CHROME = "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = 9334;
const BASE = process.argv[2] || "http://127.0.0.1:8083";
const ID = process.argv[3] || "";
const SECRET = process.argv[4] || "";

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
    "--user-data-dir=" + process.env.TEMP + "\\nv-profile2",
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

  const evalJS = async (expr) => {
    const r = await send("Runtime.evaluate", { expression: expr, returnByValue: true, awaitPromise: true });
    return r.result?.value;
  };

  const goto = async (hash) => {
    loaded = false;
    await send("Page.navigate", { url: BASE + "/admin/#" + hash });
    for (let i = 0; i < 40 && !loaded; i++) await sleep(150);
    await sleep(1000);
  };

  await new Promise((r) => ws.on("open", r));
  await send("Page.enable");
  await send("Runtime.enable");

  // 1. 登录表单
  await goto("/login");
  await evalJS(`(() => {
    const set = (el, v) => {
      el.value = v;
      el.dispatchEvent(new Event('input', { bubbles: true }));
    };
    const inputs = document.querySelectorAll('input');
    set(inputs[0], ${JSON.stringify(ID)});
    set(inputs[1], ${JSON.stringify(SECRET)});
    return inputs.length;
  })()`);
  await sleep(300);
  await evalJS(`[...document.querySelectorAll('button')].find(b => b.innerText.trim() === '登录').click()`);
  await sleep(2500);
  const after = await evalJS(
    `JSON.stringify({hash: location.hash, text: document.body.innerText.replace(/\\s+/g,' ').slice(0,120)})`
  );
  console.log("[登录] " + after);
  if (errors.length) console.log("  错误: " + errors.slice(0, 2).join(" | "));

  // 2. 通知抽屉
  errors.length = 0;
  await goto("/notices");
  await evalJS(`document.querySelector('.el-table__row').click()`);
  await sleep(1500);
  console.log(
    "[通知抽屉] " +
      (await evalJS(
        `JSON.stringify({open: !!document.querySelector('.el-drawer'), text: (document.querySelector('.el-drawer')||{innerText:''}).innerText.replace(/\\s+/g,' ').slice(0,200)})`
      ))
  );
  if (errors.length) console.log("  错误: " + errors.slice(0, 2).join(" | "));

  // 3. 考场抽屉
  errors.length = 0;
  await goto("/exams");
  await evalJS(`document.querySelector('.el-table__row').click()`);
  await sleep(1800);
  console.log(
    "[考场抽屉] " +
      (await evalJS(
        `JSON.stringify({rooms: document.querySelectorAll('.el-drawer .el-table__row').length, text: (document.querySelector('.el-drawer')||{innerText:''}).innerText.replace(/\\s+/g,' ').slice(0,200)})`
      ))
  );
  if (errors.length) console.log("  错误: " + errors.slice(0, 2).join(" | "));

  ws.close();
  chrome.kill();
  setTimeout(() => process.exit(0), 300);
})();
