<script setup>
import { onMounted, ref } from "vue";
import { ElMessage } from "element-plus";
import { api } from "../api.js";

const rules = ref([]);
const fallback = ref("其他通知");
const source = ref("");
const exists = ref(false);
const path = ref("");
const loading = ref(false);
const saving = ref(false);
const error = ref("");

async function load() {
  loading.value = true;
  error.value = "";
  try {
    const r = await api.rules();
    rules.value = r.rules || [];
    fallback.value = r.fallback || "其他通知";
    source.value = r.source;
    exists.value = r.exists;
    path.value = r.path;
  } catch (e) {
    error.value = e.message;
  } finally {
    loading.value = false;
  }
}

function add() {
  rules.value.push({ name: "", pattern: "" });
}

function remove(i) {
  rules.value.splice(i, 1);
}

function move(i, delta) {
  const j = i + delta;
  if (j < 0 || j >= rules.value.length) return;
  const [x] = rules.value.splice(i, 1);
  rules.value.splice(j, 0, x);
}

async function save() {
  saving.value = true;
  try {
    await api.saveRules({ fallback: fallback.value, rules: rules.value });
    ElMessage.success("已保存，下一次抓取按新规则分类");
    await load();
  } catch (e) {
    ElMessage.error(e.message);
  } finally {
    saving.value = false;
  }
}

onMounted(load);
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">分类规则</h2>
        <div class="page-sub">
          按标题正则逐条匹配，命中第一条即停止；顺序有意义，越具体的规则越靠前
        </div>
      </div>
      <div style="display: flex; gap: 10px">
        <el-button @click="load">重新载入</el-button>
        <el-button @click="add">新增规则</el-button>
        <el-button type="primary" :loading="saving" @click="save">保存并生效</el-button>
      </div>
    </div>

    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" style="margin-bottom: 14px" />

    <el-alert
      v-if="!exists"
      type="info"
      show-icon
      :closable="false"
      title="当前使用内置规则，保存后会在项目根目录生成 rules.json"
      style="margin-bottom: 14px"
    />

    <div class="card">
      <div class="card-title">
        <span>规则来源：{{ source }}</span>
        <span class="mono muted">{{ exists ? path : "" }}</span>
      </div>

      <el-table :data="rules" size="small" v-loading="loading">
        <el-table-column label="#" width="50">
          <template #default="{ $index }">{{ $index + 1 }}</template>
        </el-table-column>
        <el-table-column label="分类名" width="180">
          <template #default="{ row }">
            <el-input v-model="row.name" size="small" placeholder="例如 考试安排" />
          </template>
        </el-table-column>
        <el-table-column label="正则" min-width="320">
          <template #default="{ row }">
            <el-input v-model="row.pattern" size="small" class="mono" placeholder="考试安排|考场安排" />
          </template>
        </el-table-column>
        <el-table-column label="顺序" width="120">
          <template #default="{ $index }">
            <el-button link @click="move($index, -1)">上移</el-button>
            <el-button link @click="move($index, 1)">下移</el-button>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="80">
          <template #default="{ $index }">
            <el-button link type="danger" @click="remove($index)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>

      <div class="fallback">
        <span class="muted">未命中任何规则时归入</span>
        <el-input v-model="fallback" size="small" style="width: 160px" />
      </div>
    </div>

    <div class="card">
      <div class="card-title">说明</div>
      <p class="page-sub" style="line-height: 1.9; margin: 0">
        保存时会先校验每条正则能否编译，写错会直接报错且不落盘。
        规则只影响分类字段，不影响抓取与座位解析。已抓到的数据要保持新分类，需要再抓一次。
      </p>
    </div>
  </div>
</template>

<style scoped>
.fallback {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 14px;
}
</style>
