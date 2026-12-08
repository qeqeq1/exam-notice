<script setup>
import { computed, onMounted, ref } from "vue";
import { api } from "../api.js";

const rows = ref([]);
const unknown = ref(0);
const note = ref("");
const loading = ref(false);
const error = ref("");

const totals = computed(() => {
  const t = { requests: 0, unauthorized: 0, rate_limited: 0, seat_queries: 0 };
  for (const r of rows.value) {
    t.requests += r.requests || 0;
    t.unauthorized += r.unauthorized || 0;
    t.rate_limited += r.rate_limited || 0;
    t.seat_queries += r.seat_queries || 0;
  }
  return t;
});

async function load() {
  loading.value = true;
  error.value = "";
  try {
    const r = await api.audit();
    rows.value = r.items || [];
    unknown.value = r.unknown_calls || 0;
    note.value = r.note || "";
  } catch (e) {
    error.value = e.message;
  } finally {
    loading.value = false;
  }
}

onMounted(load);
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">调用统计</h2>
        <div class="page-sub">{{ note }}</div>
      </div>
      <el-button @click="load">
        <el-icon><Refresh /></el-icon>
        <span>刷新</span>
      </el-button>
    </div>

    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" style="margin-bottom: 14px" />

    <div class="grid cols-4" style="margin-bottom: 16px">
      <div class="metric">
        <div class="metric-label">总调用</div>
        <div class="metric-value">{{ totals.requests }}</div>
      </div>
      <div class="metric">
        <div class="metric-label">座位查询</div>
        <div class="metric-value">{{ totals.seat_queries }}</div>
      </div>
      <div class="metric">
        <div class="metric-label">鉴权失败</div>
        <div class="metric-value">{{ totals.unauthorized + unknown }}</div>
        <div class="metric-foot">其中凭据名不存在 {{ unknown }} 次</div>
      </div>
      <div class="metric">
        <div class="metric-label">限流拒绝</div>
        <div class="metric-value">{{ totals.rate_limited }}</div>
      </div>
    </div>

    <div class="card">
      <el-table :data="rows" size="small" v-loading="loading">
        <el-table-column prop="id" label="凭据" width="130" />
        <el-table-column label="管理" width="80">
          <template #default="{ row }">
            <el-tag v-if="row.admin" size="small" type="warning" effect="plain">管理</el-tag>
            <span v-else class="muted">-</span>
          </template>
        </el-table-column>
        <el-table-column prop="requests" label="调用" width="100" sortable />
        <el-table-column prop="seat_queries" label="座位查询" width="110" sortable />
        <el-table-column prop="unauthorized" label="鉴权失败" width="110" sortable />
        <el-table-column prop="rate_limited" label="限流拒绝" width="110" sortable />
        <el-table-column label="最近使用" width="170">
          <template #default="{ row }">
            <span class="mono muted">{{ row.last_seen_at || "-" }}</span>
          </template>
        </el-table-column>
        <el-table-column label="最近路径" min-width="200">
          <template #default="{ row }">
            <span class="mono muted">{{ row.last_path || "-" }}</span>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div class="card">
      <div class="card-title">怎么用这份统计</div>
      <p class="page-sub" style="line-height: 1.9; margin: 0">
        座位查询次数是判断批量枚举的主要信号。某个凭据在短时间内把学号查询打满到每分钟上限，
        说明它可能在拼名单，应当先联系调用方，必要时吊销凭据。
        计数只在内存里，进程重启清零；需要长期留存请接日志系统。
      </p>
    </div>
  </div>
</template>
