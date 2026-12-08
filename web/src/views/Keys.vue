<script setup>
import { onMounted, reactive, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { api } from "../api.js";

const rows = ref([]);
const loading = ref(false);
const error = ref("");
const unknown = ref(0);

const createOpen = ref(false);
const created = ref(null);
const form = reactive({
  id: "",
  note: "",
  admin: false,
  rate_per_min: 120,
  burst: 30,
  max_sids_per_min: 60,
});

const editOpen = ref(false);
const editForm = reactive({ id: "", note: "", rate_per_min: 0, burst: 0, max_sids_per_min: 0 });

async function load() {
  loading.value = true;
  error.value = "";
  try {
    const r = await api.keys();
    rows.value = r.items || [];
    unknown.value = r.unknown_calls || 0;
  } catch (e) {
    error.value = e.message;
  } finally {
    loading.value = false;
  }
}

function openCreate() {
  created.value = null;
  Object.assign(form, { id: "", note: "", admin: false, rate_per_min: 120, burst: 30, max_sids_per_min: 60 });
  createOpen.value = true;
}

async function submitCreate() {
  try {
    const r = await api.createKey({ ...form });
    created.value = r.secret;
    ElMessage.success("凭据已创建，密钥只显示这一次");
    load();
  } catch (e) {
    ElMessage.error(e.message);
  }
}

function openEdit(row) {
  Object.assign(editForm, {
    id: row.id,
    note: row.note || "",
    rate_per_min: row.rate_per_min,
    burst: row.burst,
    max_sids_per_min: row.max_sids_per_min,
  });
  editOpen.value = true;
}

async function submitEdit() {
  try {
    await api.updateKey(editForm.id, {
      note: editForm.note,
      rate_per_min: Number(editForm.rate_per_min),
      burst: Number(editForm.burst),
      max_sids_per_min: Number(editForm.max_sids_per_min),
    });
    ElMessage.success("已保存");
    editOpen.value = false;
    load();
  } catch (e) {
    ElMessage.error(e.message);
  }
}

async function remove(row) {
  try {
    await ElMessageBox.confirm(
      `吊销凭据 ${row.id} 后，它的请求签名与后台会话立即失效，无法恢复。`,
      "确认吊销",
      { type: "warning", confirmButtonText: "吊销", cancelButtonText: "取消" }
    );
  } catch {
    return;
  }
  try {
    await api.deleteKey(row.id);
    ElMessage.success("已吊销");
    load();
  } catch (e) {
    ElMessage.error(e.message);
  }
}

async function copy(text) {
  try {
    await navigator.clipboard.writeText(text);
    ElMessage.success("已复制");
  } catch {
    ElMessage.warning("浏览器拒绝访问剪贴板，请手动选择复制");
  }
}

onMounted(load);
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">凭据</h2>
        <div class="page-sub">存放在 data/keys.json，新增与吊销立即生效，不需要重启</div>
      </div>
      <div style="display: flex; gap: 10px">
        <el-button @click="load">刷新</el-button>
        <el-button type="primary" @click="openCreate">新增凭据</el-button>
      </div>
    </div>

    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" style="margin-bottom: 14px" />

    <div class="card">
      <el-table :data="rows" size="small" v-loading="loading">
        <el-table-column prop="id" label="名称" width="130" />
        <el-table-column label="管理" width="80">
          <template #default="{ row }">
            <el-tag v-if="row.admin" size="small" type="warning" effect="plain">管理</el-tag>
            <span v-else class="muted">-</span>
          </template>
        </el-table-column>
        <el-table-column label="密钥" width="140">
          <template #default="{ row }">
            <span class="mono muted">{{ row.secret_hint }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="rate_per_min" label="每分钟调用" width="110" />
        <el-table-column prop="max_sids_per_min" label="学号/分钟" width="100" />
        <el-table-column prop="note" label="备注" min-width="180" show-overflow-tooltip />
        <el-table-column label="调用" width="90">
          <template #default="{ row }">{{ row.usage?.requests || 0 }}</template>
        </el-table-column>
        <el-table-column label="最近使用" width="170">
          <template #default="{ row }">
            <span class="mono muted">{{ row.usage?.last_seen_at || "-" }}</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="140">
          <template #default="{ row }">
            <el-button link type="primary" @click="openEdit(row)">改限额</el-button>
            <el-button link type="danger" @click="remove(row)">吊销</el-button>
          </template>
        </el-table-column>
      </el-table>
      <p class="page-sub" style="margin: 12px 0 0">
        凭据名不存在的调用共 {{ unknown }} 次，这部分没有归属，只做整体计数。
      </p>
    </div>

    <el-dialog v-model="createOpen" title="新增凭据" width="480px">
      <el-form label-width="110px">
        <el-form-item label="名称">
          <el-input v-model="form.id" placeholder="字母、数字、下划线或短横线，2 到 32 位" />
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="form.note" placeholder="调用方名称与用途" />
        </el-form-item>
        <el-form-item label="管理权限">
          <el-switch v-model="form.admin" />
        </el-form-item>
        <el-form-item label="每分钟调用">
          <el-input-number v-model="form.rate_per_min" :min="1" :max="100000" />
        </el-form-item>
        <el-form-item label="突发容量">
          <el-input-number v-model="form.burst" :min="1" :max="100000" />
        </el-form-item>
        <el-form-item label="学号/分钟">
          <el-input-number v-model="form.max_sids_per_min" :min="1" :max="100000" />
        </el-form-item>
      </el-form>

      <el-alert v-if="created" type="success" :closable="false" show-icon title="密钥只在此时可见，请立即保存">
        <div class="secret">{{ created }}</div>
        <el-button size="small" style="margin-top: 8px" @click="copy(created)">复制密钥</el-button>
      </el-alert>

      <template #footer>
        <el-button @click="createOpen = false">关闭</el-button>
        <el-button v-if="!created" type="primary" @click="submitCreate">创建</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="editOpen" title="修改限额" width="420px">
      <el-form label-width="110px">
        <el-form-item label="名称">
          <el-input :model-value="editForm.id" disabled />
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="editForm.note" />
        </el-form-item>
        <el-form-item label="每分钟调用">
          <el-input-number v-model="editForm.rate_per_min" :min="1" :max="100000" />
        </el-form-item>
        <el-form-item label="突发容量">
          <el-input-number v-model="editForm.burst" :min="1" :max="100000" />
        </el-form-item>
        <el-form-item label="学号/分钟">
          <el-input-number v-model="editForm.max_sids_per_min" :min="1" :max="100000" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editOpen = false">取消</el-button>
        <el-button type="primary" @click="submitEdit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.secret {
  font-family: ui-monospace, Consolas, monospace;
  font-size: 12px;
  word-break: break-all;
  background: #f4f7f4;
  border-radius: 6px;
  padding: 8px;
  margin-top: 6px;
}
</style>
