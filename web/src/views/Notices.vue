<script setup>
import { onMounted, ref } from "vue";
import { api } from "../api.js";

const keyword = ref("");
const category = ref("");
const column = ref("");
const page = ref(1);
const size = 20;
const rows = ref([]);
const total = ref(0);
const counts = ref({});
const loading = ref(false);
const error = ref("");

const detail = ref(null);
const detailOpen = ref(false);
const detailLoading = ref(false);

async function load() {
  loading.value = true;
  error.value = "";
  try {
    const q = { limit: size, offset: (page.value - 1) * size };
    if (keyword.value) q.q = keyword.value;
    if (category.value) q.category = category.value;
    if (column.value) q.column = column.value;
    const r = await api.notices(q);
    rows.value = r.items || [];
    total.value = r.total || 0;
    counts.value = r.counts || {};
  } catch (e) {
    error.value = e.message;
  } finally {
    loading.value = false;
  }
}

function search() {
  page.value = 1;
  load();
}

function onPage(p) {
  page.value = p;
  load();
}

async function open(row) {
  detailOpen.value = true;
  detailLoading.value = true;
  detail.value = null;
  try {
    detail.value = await api.notice(row.id);
  } catch (e) {
    detail.value = { title: row.title, error: e.message };
  } finally {
    detailLoading.value = false;
  }
}

onMounted(load);
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">通知</h2>
        <div class="page-sub">共 {{ total }} 条，按抓取结果检索</div>
      </div>
    </div>

    <div class="card">
      <div class="filters">
        <el-input v-model="keyword" placeholder="标题关键词" clearable style="width: 240px" @keyup.enter="search" />
        <el-select v-model="category" placeholder="全部分类" clearable style="width: 160px" @change="search">
          <el-option v-for="(n, k) in counts" :key="k" :label="k + '（' + n + '）'" :value="k" />
        </el-select>
        <el-select v-model="column" placeholder="全部栏目" clearable style="width: 200px" @change="search">
          <el-option label="通知公告" value="通知公告" />
          <el-option label="培养工作通知公告" value="培养工作通知公告" />
          <el-option label="教育管理通知公告" value="教育管理通知公告" />
          <el-option label="通知公告（旧）" value="通知公告（旧）" />
        </el-select>
        <el-button type="primary" @click="search">查询</el-button>
        <el-button @click="load">刷新</el-button>
      </div>
    </div>

    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" style="margin: 14px 0" />

    <div class="card">
      <el-table :data="rows" size="small" v-loading="loading" @row-click="open" style="cursor: pointer">
        <el-table-column prop="date" label="日期" width="110" />
        <el-table-column prop="title" label="标题" min-width="360" show-overflow-tooltip />
        <el-table-column prop="category" label="分类" width="110" />
        <el-table-column prop="column" label="栏目" width="150" show-overflow-tooltip />
        <el-table-column label="标记" width="120">
          <template #default="{ row }">
            <el-tag v-if="row.is_exam" size="small" type="warning" effect="plain">考试</el-tag>
            <el-tag v-if="row.seat_count" size="small" type="success" effect="plain" style="margin-left: 4px">
              座位
            </el-tag>
            <el-tag v-if="row.status === 'gone'" size="small" type="info" effect="plain">下线</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="原文" width="80">
          <template #default="{ row }">
            <a :href="row.url" target="_blank" rel="noreferrer" @click.stop>打开</a>
          </template>
        </el-table-column>
      </el-table>
      <div class="pager">
        <el-pagination
          layout="prev, pager, next, total"
          :total="total"
          :page-size="size"
          :current-page="page"
          @current-change="onPage"
        />
      </div>
    </div>

    <el-drawer v-model="detailOpen" size="560px" :title="detail?.title || '通知详情'">
      <div v-loading="detailLoading">
        <el-descriptions v-if="detail && !detail.error" :column="1" size="small" border>
          <el-descriptions-item label="日期">{{ detail.date }}</el-descriptions-item>
          <el-descriptions-item label="栏目">{{ detail.column }}</el-descriptions-item>
          <el-descriptions-item label="分类">{{ detail.category }}</el-descriptions-item>
          <el-descriptions-item label="状态">{{ detail.status === "gone" ? "已下线" : "正常" }}</el-descriptions-item>
          <el-descriptions-item label="原文">
            <a :href="detail.url" target="_blank" rel="noreferrer">{{ detail.url }}</a>
          </el-descriptions-item>
        </el-descriptions>

        <div v-if="detail?.attachments?.length" style="margin-top: 14px">
          <div class="card-title">附件</div>
          <div v-for="a in detail.attachments" :key="a.url" style="margin: 6px 0">
            <a :href="a.url" target="_blank" rel="noreferrer">{{ a.name }}</a>
            <span v-if="!a.name.toLowerCase().endsWith(a.ext)" class="muted mono" style="margin-left: 8px">
              {{ a.ext }}
            </span>
          </div>
        </div>

        <div v-if="detail?.text" style="margin-top: 14px">
          <div class="card-title">正文</div>
          <pre class="text">{{ detail.text }}</pre>
        </div>

        <el-alert v-if="detail?.error" :title="detail.error" type="error" :closable="false" show-icon />
      </div>
    </el-drawer>
  </div>
</template>

<style scoped>
.filters {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
}

.pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 12px;
}

.text {
  white-space: pre-wrap;
  word-break: break-word;
  font-family: inherit;
  font-size: 13px;
  line-height: 1.8;
  background: #fafbfd;
  border: 1px solid var(--line);
  border-radius: 8px;
  padding: 12px;
  max-height: 46vh;
  overflow: auto;
  margin: 0;
}
</style>
