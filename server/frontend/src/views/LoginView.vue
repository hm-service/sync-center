<script setup lang="ts">
import { ref } from "vue";
import { api, errorText } from "../api";
import { t } from "../i18n";
import { navigate } from "../router";

const password = ref("");
const error = ref("");
const busy = ref(false);

async function submit(): Promise<void> {
  if (busy.value) return;
  error.value = "";
  if (password.value === "") {
    error.value = t("app.login.empty");
    return;
  }
  busy.value = true;
  try {
    await api.login(password.value);
    password.value = "";
    navigate("/", true);
  } catch (cause) {
    error.value = errorText(cause);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <main class="login">
    <form class="panel login-panel" @submit.prevent="submit">
      <div class="login-brand">
        <span class="mark lg">sc</span>
        <h1>sync-center</h1>
      </div>
      <p class="muted small" style="margin: 0">{{ t("app.login.subtitle") }}</p>
      <label class="field">
        <span>{{ t("app.login.password") }}</span>
        <input
          v-model="password"
          type="password"
          autocomplete="current-password"
          autofocus
        />
      </label>
      <p v-if="error" class="error">{{ error }}</p>
      <button class="primary" type="submit" :disabled="busy">
        {{ busy ? t("app.login.busy") : t("app.login.submit") }}
      </button>
    </form>
  </main>
</template>

<style scoped>
/* ---- 登录 ---- */
.login {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
}
.login-panel {
  display: flex;
  flex-direction: column;
  gap: 14px;
  width: min(360px, calc(100vw - 32px));
  padding: 26px;
}
.login-brand {
  display: flex;
  align-items: center;
  gap: 9px;
}
.login-panel h1 {
  font-size: 18px;
}
.login-panel .primary {
  margin-top: 2px;
}
</style>
