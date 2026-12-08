<script setup>
import { ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage } from "element-plus";
import { api } from "../api.js";
import { markLoggedIn } from "../router.js";

const route = useRoute();
const router = useRouter();
const form = ref({ id: "local", secret: "" });
const loading = ref(false);
const error = ref("");

async function submit() {
  error.value = "";
  if (!form.value.id || !form.value.secret) {
    error.value = "请填写凭据名与密钥";
    return;
  }
  loading.value = true;
  try {
    await api.login(form.value.id.trim(), form.value.secret.trim());
    markLoggedIn(true);
    ElMessage.success("已登录");
    router.push(route.query.next || "/");
  } catch (e) {
    error.value = e.message || "登录失败";
  } finally {
    loading.value = false;
  }
}
</script>

<template>
  <div class="login">
    <div class="box">
      <div class="head">
        <div class="mark">NE</div>
        <div>
          <h1>exam-notice 管理后台</h1>
          <p>研究生院考试与座位数据</p>
        </div>
      </div>

      <el-form label-position="top" @submit.prevent="submit">
        <el-form-item label="凭据名">
          <el-input v-model="form.id" placeholder="例如 local" autocomplete="username" />
        </el-form-item>
        <el-form-item label="密钥">
          <el-input
            v-model="form.secret"
            type="password"
            show-password
            placeholder="config.json 或 data/keys.json 里的 secret"
            autocomplete="current-password"
            @keyup.enter="submit"
          />
        </el-form-item>
      </el-form>

      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="err" />

      <el-button type="primary" :loading="loading" class="btn" @click="submit">登录</el-button>
      <p class="hint">
        登录使用带管理标记的调用凭据，密钥不会保存在浏览器里，服务端只下发一个 8 小时有效的会话令牌。
        凭据被吊销后会话立即失效。
      </p>
    </div>
  </div>
</template>

<style scoped>
.login {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  background: radial-gradient(1200px 600px at 20% 0%, #1d2a4a 0%, #0f131b 60%);
  padding: 24px;
}

.box {
  width: 100%;
  max-width: 400px;
  background: #fff;
  border-radius: 14px;
  padding: 28px 28px 22px;
  box-shadow: 0 20px 60px rgba(8, 12, 20, 0.35);
}

.head {
  display: flex;
  gap: 12px;
  align-items: center;
  margin-bottom: 22px;
}

.mark {
  width: 40px;
  height: 40px;
  border-radius: 10px;
  background: #3b5bdb;
  color: #fff;
  font-weight: 700;
  display: flex;
  align-items: center;
  justify-content: center;
}

h1 {
  font-size: 17px;
  margin: 0;
}

p {
  margin: 4px 0 0;
  color: var(--ink-soft);
  font-size: 12px;
}

.btn {
  width: 100%;
  margin-top: 6px;
}

.err {
  margin-bottom: 12px;
}

.hint {
  margin-top: 16px;
  font-size: 11px;
  line-height: 1.7;
  color: var(--ink-soft);
}
</style>
