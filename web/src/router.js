import { createRouter, createWebHashHistory } from "vue-router";
import { api } from "./api.js";

import Login from "./views/Login.vue";
import Dashboard from "./views/Dashboard.vue";
import Crawl from "./views/Crawl.vue";
import Notices from "./views/Notices.vue";
import Exams from "./views/Exams.vue";
import Keys from "./views/Keys.vue";
import Rules from "./views/Rules.vue";
import Audit from "./views/Audit.vue";

export const routes = [
  { path: "/login", component: Login, meta: { public: true, title: "登录" } },
  { path: "/", component: Dashboard, meta: { title: "总览", icon: "Odometer" } },
  { path: "/crawl", component: Crawl, meta: { title: "抓取", icon: "Refresh" } },
  { path: "/notices", component: Notices, meta: { title: "通知", icon: "Document" } },
  { path: "/exams", component: Exams, meta: { title: "考场", icon: "Grid" } },
  { path: "/keys", component: Keys, meta: { title: "凭据", icon: "Key" } },
  { path: "/rules", component: Rules, meta: { title: "分类规则", icon: "Filter" } },
  { path: "/audit", component: Audit, meta: { title: "调用统计", icon: "DataLine" } },
];

const router = createRouter({
  history: createWebHashHistory(),
  routes,
});

// 未登录时直接跳登录页。令牌在 cookie 里，前端只能靠一次校验接口判断。
let verified = false;
router.beforeEach(async (to) => {
  if (to.meta.public) return true;
  if (verified) return true;
  try {
    await api.me();
    verified = true;
    return true;
  } catch {
    return { path: "/login", query: { next: to.fullPath } };
  }
});

export function markLoggedIn(v) {
  verified = v;
}

export default router;
