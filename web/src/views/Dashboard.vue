<script setup>
import { computed, onMounted, onUnmounted, ref } from "vue";
import { api } from "../api.js";

const status = ref(null);
const overview = ref(null);
const error = ref("");
const now = ref(Date.now());

const countdown = computed(() => {
  if (!status.value?.next_run) return "-";
  const target = new Date(status.value.next_run.replace(" ", "T")).getTime();
  let s = Math.max(0, Math.round((target - now.value) / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  s = s % 60;
  if (h > 0) return `${h} 小时 ${m} 分`;
  if (m > 0) return `${m} 分 ${s} 秒`;
  return `${s} 秒`;
});

const health = computed(() => {
  if (!status.value) return { cls: "warn", text: "状态未知" };
  if (status.value.degraded) return { cls: "bad", text: `连续 ${status.value.failures} 次抓取失败` };
  if (status.value.running) return { cls: "warn", text: "正在抓取" };
  return { cls: "ok", text: "运行正常" };
});

const categories = computed(() => {
  const c = overview.value?.categories || {};
  const items = Object.entries(c).sort((a, b) => b[1] - a[1]);
  const max = Math.max(1, ...items.map((x) => x[1]));
  return items.map(([name, n]) => ({ name, n, pct: Math.round((n / max) * 100) }));
});

const cache = computed(() => status.value?.cache || {});
const stats = computed(() => overview.value?.stats || {});
const exams = computed(() => overview.value?.exams || []);
const crawls = computed(() => (status.value?.crawls || []).slice(0, 6));

function fmtBytes(n) {
  if (!n) return "0";
  if (n < 1024) return n + " B";
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + " KB";
  return (n / 1024 / 1024).toFixed(1) + " MB";
}

async function load() {
  error.value = "";
  try {
    const [s, o] = await Promise.all([api.status(), api.overview()]);
    status.value = s;
    overview.value = o;
  } catch (e) {
    error.value = e.message;
  }
}

let t1 = null;
let t2 = null;
onMounted(() => {
  load();
  t1 = setInterval(() => (now.value = Date.now()), 1000);
  t2 = setInterval(load, 20000);
});
onUnmounted(() => {
  clearInterval(t1);
  clearInterval(t2);
});
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">总览</h2>
        <div class="page-sub">数据时间 {{ status?.generated_at || "-" }}</div>
      </div>
      <el-button @click="load">
        <el-icon><Refresh /></el-icon>
        <span>刷新</span>
      </el-button>
    </div>

    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" style="margin-bottom: 14px" />
    <el-alert
      v-if="status?.degraded"
      :title="`最近连续 ${status.failures} 次抓取失败，当前仍在返回 ${status.generated_at} 的旧数据`"
      type="warning"
      show-icon
      :closable="false"
      style="margin-bottom: 14px"
    />

    <div class="grid cols-4">
      <div class="metric">
        <div class="metric-label">服务状态</div>
        <div class="metric-value" style="font-size: 20px">
          <span class="dot" :class="health.cls"></span>{{ health.text }}
        </div>
        <div class="metric-foot">已运行 {{ status?.uptime || "-" }}</div>
      </div>
      <div class="metric">
        <div class="metric-label">通知总数</div>
        <div class="metric-value">{{ stats.notices ?? "-" }}</div>
        <div class="metric-foot">考试相关 {{ stats.exams ?? "-" }} 条</div>
      </div>
      <div class="metric">
        <div class="metric-label">座位记录</div>
        <div class="metric-value">{{ (stats.seats ?? 0).toLocaleString() }}</div>
        <div class="metric-foot">{{ stats.exams_with_roster ?? 0 }} 场有签到单</div>
      </div>
      <div class="metric">
        <div class="metric-label">下次抓取</div>
        <div class="metric-value" style="font-size: 20px">{{ countdown }}</div>
        <div class="metric-foot">{{ status?.next_run || "未启用定时抓取" }}</div>
      </div>
    </div>

    <div class="grid cols-2" style="margin-top: 16px">
      <div class="card">
        <div class="card-title">
          <span>抓取计划与缓存</span>
          <el-tag size="small" effect="plain">{{ status?.plan || "-" }}</el-tag>
        </div>
        <el-descriptions :column="2" size="small" border>
          <el-descriptions-item label="上次成功">{{ status?.last_success || "-" }}</el-descriptions-item>
          <el-descriptions-item label="连续失败">{{ status?.failures ?? 0 }} 次</el-descriptions-item>
          <el-descriptions-item label="页面缓存">{{ cache.pages ?? 0 }} 页</el-descriptions-item>
          <el-descriptions-item label="下线标记">{{ cache.gone ?? 0 }} 个</el-descriptions-item>
          <el-descriptions-item label="签到单原件">{{ cache.sheets ?? 0 }} 份</el-descriptions-item>
          <el-descriptions-item label="缓存占用">{{ fmtBytes(cache.bytes) }}</el-descriptions-item>
          <el-descriptions-item label="凭据数量">{{ status?.keys ?? 0 }}</el-descriptions-item>
          <el-descriptions-item label="数据占用">{{ fmtBytes(overview?.data_bytes) }}</el-descriptions-item>
        </el-descriptions>
      </div>

      <div class="card">
        <div class="card-title">分类分布</div>
        <div class="bars">
          <div v-for="c in categories" :key="c.name" class="bar-row">
            <span class="muted">{{ c.name }}</span>
            <div class="bar-track"><div class="bar-fill" :style="{ width: c.pct + '%' }"></div></div>
            <span class="mono">{{ c.n }}</span>
          </div>
        </div>
      </div>
    </div>

    <div class="card">
      <div class="card-title">
        <span>最近抓取</span>
        <router-link to="/crawl" class="page-sub">查看全部</router-link>
      </div>
      <el-table :data="crawls" size="small" empty-text="暂无记录，进程启动后才有">
        <el-table-column prop="start_at" label="开始时间" width="170" />
        <el-table-column prop="trigger" label="触发" width="100" />
        <el-table-column label="结果" width="100">
          <template #default="{ row }">
            <el-tag v-if="row.running" size="small" type="warning">进行中</el-tag>
            <el-tag v-else-if="row.ok" size="small" type="success">成功</el-tag>
            <el-tag v-else size="small" type="danger">失败</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="notices" label="通知" width="80" />
        <el-table-column prop="seats" label="座位" width="90" />
        <el-table-column label="耗时" width="100">
          <template #default="{ row }">{{ row.elapsed_ms }} ms</template>
        </el-table-column>
        <el-table-column label="错误" min-width="200">
          <template #default="{ row }">
            <span class="muted">{{ row.error || "-" }}</span>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div class="card">
      <div class="card-title">
        <span>考试与考场</span>
        <router-link to="/exams" class="page-sub">查看座位表</router-link>
      </div>
      <el-table :data="exams" size="small">
        <el-table-column prop="course" label="课程" min-width="180" />
        <el-table-column prop="exam_date" label="日期" width="110" />
        <el-table-column label="时间" width="130">
          <template #default="{ row }">{{ row.exam_start }}-{{ row.exam_end }}</template>
        </el-table-column>
        <el-table-column prop="rooms" label="考场数" width="90" />
        <el-table-column prop="seats" label="座位数" width="90" />
        <el-table-column label="状态" width="90">
          <template #default="{ row }">
            <el-tag size="small" :type="row.past ? 'info' : 'success'" effect="plain">
              {{ row.past ? "已结束" : "待考" }}
            </el-tag>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </div>
</template>
