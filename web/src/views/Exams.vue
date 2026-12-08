<script setup>
import { onMounted, ref, watch } from "vue";
import { api } from "../api.js";

const exams = ref([]);
const loading = ref(false);
const error = ref("");

const drawer = ref(false);
const current = ref(null);
const rooms = ref([]);
const roomLoading = ref(false);
const tab = ref("rooms");

// 逐人名单。服务端分页与过滤，一次最多取 500 行。
const roster = ref([]);
const rosterTotal = ref(0);
const rosterAll = ref(0);
const rosterLoading = ref(false);
const room = ref("");
const keyword = ref("");
const page = ref(1);
const size = ref(50);

let timer = null;
// 请求序号。翻页与筛选可能并发，回来晚的旧结果直接丢弃，避免表格闪回上一页。
let seq = 0;

async function load() {
  loading.value = true;
  error.value = "";
  try {
    const r = await api.exams();
    exams.value = r.exams || [];
  } catch (e) {
    error.value = e.message;
  } finally {
    loading.value = false;
  }
}

function resetRoster() {
  roster.value = [];
  rosterTotal.value = 0;
  rosterAll.value = 0;
  room.value = "";
  keyword.value = "";
  page.value = 1;
  tab.value = "rooms";
}

async function loadRoster() {
  if (!current.value) return;
  const my = ++seq;
  rosterLoading.value = true;
  try {
    const q = {
      limit: size.value,
      offset: (page.value - 1) * size.value,
    };
    if (room.value) q.room = room.value;
    if (keyword.value.trim()) q.q = keyword.value.trim();
    const r = await api.examRoster(current.value.id, q);
    if (my !== seq) return;
    roster.value = r.items || [];
    rosterTotal.value = r.total || 0;
    rosterAll.value = r.all_total || 0;
  } catch (e) {
    if (my === seq) error.value = e.message;
  } finally {
    if (my === seq) rosterLoading.value = false;
  }
}

async function open(row) {
  current.value = row;
  drawer.value = true;
  roomLoading.value = true;
  rooms.value = [];
  resetRoster();
  try {
    const r = await api.exam(row.id);
    rooms.value = r.rooms || [];
  } catch (e) {
    error.value = e.message;
  } finally {
    roomLoading.value = false;
    loadRoster();
  }
}

// 换考场立即回到第一页；关键词输入停 300 毫秒再查，避免每敲一个字打一次接口。
watch(room, () => {
  page.value = 1;
  loadRoster();
});

watch(keyword, () => {
  clearTimeout(timer);
  timer = setTimeout(() => {
    page.value = 1;
    loadRoster();
  }, 300);
});

watch([page, size], loadRoster);

function lookRoom(row) {
  room.value = row.room_no;
  tab.value = "roster";
}

function rosterHref() {
  if (!current.value) return "#";
  const q = {};
  if (room.value) q.room = room.value;
  if (keyword.value.trim()) q.q = keyword.value.trim();
  return api.rosterURL(current.value.id, q);
}

onMounted(load);
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">考场</h2>
        <div class="page-sub">座位号来自各场考试的签到单原件，逐人名单只在管理后台提供</div>
      </div>
      <el-button @click="load">
        <el-icon><Refresh /></el-icon>
        <span>刷新</span>
      </el-button>
    </div>

    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" style="margin-bottom: 14px" />

    <div class="card">
      <el-table :data="exams" size="small" v-loading="loading" @row-click="open" style="cursor: pointer">
        <el-table-column prop="course" label="课程" min-width="200" />
        <el-table-column prop="exam_date" label="日期" width="110" />
        <el-table-column label="时间" width="130">
          <template #default="{ row }">{{ row.exam_start }}-{{ row.exam_end }}</template>
        </el-table-column>
        <el-table-column prop="term" label="学期" width="180" show-overflow-tooltip />
        <el-table-column prop="location" label="地点" min-width="220" show-overflow-tooltip />
        <el-table-column prop="rooms" label="考场" width="80" />
        <el-table-column prop="seats" label="座位" width="80" />
        <el-table-column label="状态" width="90">
          <template #default="{ row }">
            <el-tag size="small" :type="row.past ? 'info' : 'success'" effect="plain">
              {{ row.past ? "已结束" : "待考" }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="原件" width="80">
          <template #default="{ row }">
            <a
              v-if="row.source_url"
              :href="row.source_url"
              target="_blank"
              rel="noreferrer"
              @click.stop
            >原文</a>
            <a
              v-else-if="row.source_file"
              :href="api.fileURL(row.source_file)"
              target="_blank"
              rel="noreferrer"
              @click.stop
            >下载</a>
            <span v-else>无</span>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-drawer v-model="drawer" size="760px" :title="current?.course || '考场明细'">
      <div v-if="current">
        <el-descriptions :column="2" size="small" border>
          <el-descriptions-item label="日期">{{ current.exam_date }}</el-descriptions-item>
          <el-descriptions-item label="时间">{{ current.exam_start }}-{{ current.exam_end }}</el-descriptions-item>
          <el-descriptions-item label="考场数">{{ current.rooms }}</el-descriptions-item>
          <el-descriptions-item label="座位数">{{ current.seats }}</el-descriptions-item>
          <el-descriptions-item label="地点" :span="2">{{ current.location }}</el-descriptions-item>
          <el-descriptions-item label="公告" :span="2">
            <a :href="current.notice_url" target="_blank" rel="noreferrer">{{ current.notice_title }}</a>
          </el-descriptions-item>
          <el-descriptions-item label="签到单原件" :span="2">
            <a v-if="current.source_url" :href="current.source_url" target="_blank" rel="noreferrer">
              在官网上打开
            </a>
            <span v-else>无</span>
          </el-descriptions-item>
        </el-descriptions>

        <el-tabs v-model="tab" style="margin-top: 16px">
          <el-tab-pane label="考场一览" name="rooms">
            <el-table :data="rooms" size="small" v-loading="roomLoading">
              <el-table-column prop="room_no" label="考场号" width="120" />
              <el-table-column prop="room" label="教室" width="140" />
              <el-table-column prop="teacher" label="任课教师" min-width="140" />
              <el-table-column prop="count" label="人数" width="90" />
              <el-table-column label="" width="90">
                <template #default="{ row }">
                  <el-button link type="primary" @click="lookRoom(row)">看名单</el-button>
                </template>
              </el-table-column>
            </el-table>
          </el-tab-pane>

          <el-tab-pane name="roster">
            <template #label>
              <span>逐人名单</span>
              <el-tag v-if="rosterAll" size="small" type="info" effect="plain" style="margin-left: 6px">
                {{ rosterAll }}
              </el-tag>
            </template>

            <div style="display: flex; gap: 10px; align-items: center; margin-bottom: 10px">
              <el-select
                v-model="room"
                placeholder="全部考场"
                clearable
                filterable
                size="small"
                style="width: 150px"
              >
                <el-option v-for="r in rooms" :key="r.room_no" :label="r.room_no" :value="r.room_no">
                  <span>{{ r.room_no }}</span>
                  <span style="color: var(--el-text-color-secondary); margin-left: 8px">{{ r.room }}</span>
                </el-option>
              </el-select>
              <el-input
                v-model="keyword"
                placeholder="学号或姓名"
                clearable
                size="small"
                style="width: 220px"
              />
              <div style="flex: 1"></div>
              <a :href="rosterHref()" target="_blank" rel="noreferrer">
                <el-button size="small" plain>
                  <el-icon><Download /></el-icon>
                  <span>导出 CSV</span>
                </el-button>
              </a>
            </div>

            <el-table :data="roster" size="small" v-loading="rosterLoading" height="420">
              <el-table-column prop="room_no" label="考场号" width="100" />
              <el-table-column prop="room" label="教室" width="100" />
              <el-table-column prop="teacher" label="任课教师" min-width="120" show-overflow-tooltip />
              <el-table-column prop="seat" label="座位" width="80" />
              <el-table-column prop="sid" label="学号" width="140" />
              <el-table-column prop="name" label="姓名" min-width="100" />
              <el-table-column prop="klass" label="班级" width="90" />
            </el-table>

            <div style="display: flex; align-items: center; margin-top: 10px">
              <span class="page-sub">筛选出 {{ rosterTotal }} 人，名单共 {{ rosterAll }} 人</span>
              <div style="flex: 1"></div>
              <el-pagination
                v-model:current-page="page"
                v-model:page-size="size"
                :total="rosterTotal"
                :page-sizes="[50, 100, 200, 500]"
                layout="sizes, prev, pager, next"
                size="small"
              />
            </div>
          </el-tab-pane>
        </el-tabs>

        <p class="page-sub" style="margin-top: 14px; line-height: 1.8">
          名单来自签到单解析结果，用于核对原件。导出 CSV 带当前筛选条件，含全部学号与姓名，
          仅管理凭据可取。
        </p>
      </div>
    </el-drawer>
  </div>
</template>
