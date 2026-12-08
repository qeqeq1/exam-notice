<script setup>
import { computed, onMounted, onUnmounted, ref } from "vue";
import { ElMessage } from "element-plus";
import { api } from "../api.js";

const running = ref(null);
const items = ref([]);
const loading = ref(false);
const error = ref("");
const autoRefresh = ref(true);

const settings = ref({ polite_delay_ms: 10000, cold_start_delay_ms: 3000, workers: 5 });
const savingSettings = ref(false);

async function loadSettings() {
  try {
    settings.value = await api.crawlSettings();
  } catch (e) {
    error.value = e.message;
  }
}

async function saveSettings() {
  savingSettings.value = true;
  try {
    const r = await api.saveCrawlSettings(settings.value);
    settings.value = r.settings;
    ElMessage.success("已保存并立即生效");
  } catch (e) {
    ElMessage.error(e.message);
  } finally {
    savingSettings.value = false;
  }
}

const canTrigger = computed(() => !running.value && !loading.value);

// 只有详情页与签到单阶段有明确总数，列表页按栏目数走，取不到总数时退回不确定态。
const pct = computed(() => {
  const r = running.value;
  if (!r || !r.total) return 0;
  return Math.min(100, Math.round((r.done / r.total) * 100));
});

const eta = computed(() => {
  const r = running.value;
  if (!r || !r.eta_seconds) return 0;
  return r.eta_seconds;
});

function fmtDur(ms) {
  if (!ms || ms < 0) return "0 秒";
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s} 秒`;
  const m = Math.floor(s / 60);
  const rest = s % 60;
  if (m < 60) return rest ? `${m} 分 ${rest} 秒` : `${m} 分`;
  const h = Math.floor(m / 60);
  return `${h} 小时 ${m % 60} 分`;
}

async function load() {
  try {
    const r = await api.crawls();
    running.value = r.running;
    items.value = r.items || [];
  } catch (e) {
    error.value = e.message;
  }
}

async function trigger(sync) {
  error.value = "";
  loading.value = true;
  try {
    const r = await api.crawl(sync);
    if (sync) {
      ElMessage.success(`抓取完成：${r.notices} 条通知，${r.seats} 条座位，用时 ${r.elapsed_ms} ms`);
    } else {
      ElMessage.info("已提交，抓取在后台执行");
    }
    await load();
  } catch (e) {
    error.value = e.message;
    ElMessage.error(e.message);
  } finally {
    loading.value = false;
  }
}

let timer = null;
// 抓取中每秒拉一次进度，空闲时 5 秒一次，减少日志里的轮询记录。
async function tick() {
  if (autoRefresh.value) await load();
  timer = setTimeout(tick, running.value ? 1000 : 5000);
}
onMounted(() => {
  load();
  loadSettings();
  timer = setTimeout(tick, 1000);
});
onUnmounted(() => clearTimeout(timer));
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">抓取</h2>
        <div class="page-sub">计划时刻由配置决定，这里可以随时手动触发一次</div>
      </div>
      <div style="display: flex; gap: 10px; align-items: center">
        <el-switch v-model="autoRefresh" active-text="自动刷新" />
        <el-button :disabled="!canTrigger" :loading="loading" type="primary" @click="trigger(false)">
          立即抓取
        </el-button>
        <el-button :disabled="!canTrigger" :loading="loading" @click="trigger(true)">
          同步执行
        </el-button>
      </div>
    </div>

    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" style="margin-bottom: 14px" />

    <div v-if="running" class="card running">
      <div class="card-title">
        <span>正在抓取：{{ running.stage || "启动中" }}</span>
        <span class="mono">{{ running.start_at }}</span>
      </div>
      <el-progress v-if="running.total > 0" :percentage="pct" :stroke-width="16" text-inside />
      <el-progress v-else :percentage="100" :indeterminate="true" :duration="3" :show-text="false" />
      <div class="progress-line">
        <span v-if="running.total > 0" class="mono">{{ running.done }} / {{ running.total }}</span>
        <span v-if="running.current" class="mono ellipsis">{{ running.current }}</span>
        <span class="muted">已用 {{ fmtDur(running.elapsed_ms) }}</span>
        <span v-if="eta" class="muted">预计剩余 {{ fmtDur(eta * 1000) }}</span>
      </div>
      <div class="page-sub" style="margin-top: 8px">
        同一时刻只跑一个任务，页面关掉也不影响，进度随时可以从这里看。
      </div>
    </div>

    <div class="card">
      <div class="card-title">
        <span>抓取参数</span>
        <span class="page-sub">保存后立即生效，不需要重启</span>
      </div>
      <el-form :inline="true" class="settings-form">
        <el-form-item label="常规间隔">
          <el-input-number v-model="settings.polite_delay_ms" :min="100" :max="600000" :step="500" />
          <span class="unit">毫秒</span>
        </el-form-item>
        <el-form-item label="冷启动间隔">
          <el-input-number v-model="settings.cold_start_delay_ms" :min="0" :max="600000" :step="500" />
          <span class="unit">毫秒</span>
        </el-form-item>
        <el-form-item label="并发数">
          <el-input-number v-model="settings.workers" :min="1" :max="32" />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" :loading="savingSettings" @click="saveSettings">保存</el-button>
        </el-form-item>
      </el-form>
      <div class="page-sub" style="line-height: 1.9">
        常规间隔用于增量抓取。冷启动间隔只在缓存为空、需要全量抓取时使用，填 0 表示不单独放宽。
        实际速率只受间隔限制，并发数设得再大也不会突破。
      </div>
    </div>

    <div class="card">
      <div class="card-title">历史记录（最近 20 次，进程重启后清空）</div>
      <el-table :data="items" size="small" empty-text="还没有记录">
        <el-table-column prop="id" label="任务" width="170" />
        <el-table-column prop="trigger" label="触发" width="90" />
        <el-table-column prop="start_at" label="开始" width="170" />
        <el-table-column prop="end_at" label="结束" width="170" />
        <el-table-column label="结果" width="90">
          <template #default="{ row }">
            <el-tag v-if="row.running" size="small" type="warning">进行中</el-tag>
            <el-tag v-else-if="row.ok" size="small" type="success">成功</el-tag>
            <el-tag v-else size="small" type="danger">失败</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="notices" label="通知" width="80" />
        <el-table-column prop="exams" label="考试" width="80" />
        <el-table-column prop="seats" label="座位" width="90" />
        <el-table-column label="耗时" width="110">
          <template #default="{ row }">{{ fmtDur(row.elapsed_ms) }}</template>
        </el-table-column>
        <el-table-column label="停在" width="130">
          <template #default="{ row }">
            <span class="mono muted">{{ row.ok ? "-" : row.stage || "-" }}</span>
          </template>
        </el-table-column>
        <el-table-column label="错误" min-width="200">
          <template #default="{ row }">
            <span class="mono muted">{{ row.error || "-" }}</span>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div class="card">
      <div class="card-title">手工触发方式</div>
      <p class="page-sub" style="line-height: 1.9; margin: 0">
        接口 <span class="mono">POST /api/v1/admin/crawl</span> 默认异步，返回 202 与任务记录，用
        <span class="mono">GET /api/v1/admin/crawls</span> 轮询。
        带 <span class="mono">?sync=1</span> 时同步等待，返回条数与耗时，适合脚本。
        同一时刻只允许一个抓取任务，重复提交返回 409。
      </p>
    </div>
  </div>
</template>

<style scoped>
.running {
  margin-bottom: 16px;
}

.progress-line {
  display: flex;
  flex-wrap: wrap;
  gap: 18px;
  margin-top: 10px;
  font-size: 13px;
  line-height: 1.6;
}

.ellipsis {
  max-width: 460px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.settings-form {
  margin-bottom: 4px;
}

.settings-form :deep(.el-form-item) {
  margin-bottom: 12px;
  margin-right: 26px;
}

.unit {
  margin-left: 8px;
  font-size: 13px;
}
</style>
