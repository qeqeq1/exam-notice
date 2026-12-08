<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api, authEvents } from "./api.js";
import { markLoggedIn, routes } from "./router.js";

const route = useRoute();
const router = useRouter();
const me = ref(null);
const status = ref(null);

const isPublic = computed(() => route.meta.public === true);
const menu = computed(() => routes.filter((r) => !r.meta.public));

const health = computed(() => {
  if (!status.value) return { cls: "warn", text: "状态未知" };
  if (status.value.degraded) return { cls: "bad", text: "抓取连续失败" };
  if (status.value.running) return { cls: "warn", text: "正在抓取" };
  return { cls: "ok", text: "正常" };
});

async function loadMe() {
  try {
    const r = await api.me();
    me.value = r.key;
  } catch {
    me.value = null;
  }
}

async function loadStatus() {
  try {
    status.value = await api.status();
  } catch {
    status.value = null;
  }
}

async function logout() {
  await api.logout().catch(() => {});
  markLoggedIn(false);
  me.value = null;
  router.push("/login");
}

function onUnauthorized() {
  markLoggedIn(false);
  me.value = null;
  if (!route.meta.public) router.push("/login");
}

// 登录后跳转会复用同一个 App 实例，这里跟着路由把用户与状态重新取一次。
watch(
  () => route.fullPath,
  () => {
    if (!isPublic.value) {
      loadMe();
      loadStatus();
    }
  }
);

let timer = null;
onMounted(() => {
  authEvents.addEventListener("unauthorized", onUnauthorized);
  loadMe();
  loadStatus();
  timer = setInterval(() => {
    if (!isPublic.value) loadStatus();
  }, 15000);
});
onUnmounted(() => {
  authEvents.removeEventListener("unauthorized", onUnauthorized);
  if (timer) clearInterval(timer);
});
</script>

<template>
  <router-view v-if="isPublic" />

  <el-container v-else class="shell">
    <el-aside width="208px" class="side">
      <div class="brand">
        <div class="brand-mark">NE</div>
        <div>
          <div class="brand-name">exam-notice</div>
          <div class="brand-sub">考试与座位查询</div>
        </div>
      </div>
      <el-menu :default-active="route.path" router class="side-menu">
        <el-menu-item v-for="m in menu" :key="m.path" :index="m.path">
          <el-icon><component :is="m.meta.icon" /></el-icon>
          <span>{{ m.meta.title }}</span>
        </el-menu-item>
      </el-menu>
      <div class="side-foot">
        <span class="dot" :class="health.cls"></span>{{ health.text }}
        <div class="side-foot-sub">{{ status?.version ? "版本 " + status.version : "" }}</div>
      </div>
    </el-aside>

    <el-container>
      <el-header class="top">
        <div class="top-left">
          <span class="muted">数据时间</span>
          <span class="mono">{{ status?.generated_at || "-" }}</span>
          <el-tag v-if="status?.plan" size="small" type="info" effect="plain">{{ status.plan }}</el-tag>
        </div>
        <div class="top-right">
          <span class="muted">{{ me?.id || "" }}</span>
          <el-button link type="primary" @click="logout">退出</el-button>
        </div>
      </el-header>
      <el-main class="main">
        <router-view />
      </el-main>
    </el-container>
  </el-container>
</template>

<style scoped>
.shell {
  height: 100%;
}

.side {
  background: #12161f;
  color: #cfd6e4;
  display: flex;
  flex-direction: column;
}

.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 18px 16px 14px;
}

.brand-mark {
  width: 30px;
  height: 30px;
  border-radius: 8px;
  background: #3b5bdb;
  color: #fff;
  font-weight: 700;
  font-size: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.brand-name {
  font-weight: 600;
  color: #eef2fa;
  font-size: 14px;
}

.brand-sub {
  font-size: 11px;
  color: #7d879b;
}

.side-menu {
  border-right: 0;
  background: transparent;
  flex: 1;
}

.side-menu :deep(.el-menu-item) {
  color: #b6bfd0;
  height: 42px;
  margin: 2px 10px;
  border-radius: 8px;
}

.side-menu :deep(.el-menu-item:hover) {
  background: #1b2230;
  color: #eef2fa;
}

.side-menu :deep(.el-menu-item.is-active) {
  background: #1e2a45;
  color: #fff;
}

.side-foot {
  padding: 12px 18px 18px;
  font-size: 12px;
  color: #9aa4b8;
  border-top: 1px solid #1d2431;
}

.side-foot-sub {
  margin-top: 4px;
  color: #6d7789;
}

.top {
  background: var(--panel);
  border-bottom: 1px solid var(--line);
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: 52px;
}

.top-left {
  display: flex;
  align-items: center;
  gap: 10px;
}

.top-right {
  display: flex;
  align-items: center;
  gap: 12px;
}

.main {
  padding: 20px 24px 32px;
}
</style>
