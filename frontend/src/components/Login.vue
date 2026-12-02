<script setup lang="ts">
import { ref } from "vue";
import { t } from "../i18n";
import LanguageSwitch from "./LanguageSwitch.vue";

const token = ref("");
const note = ref("");
const busy = ref(false);

async function submit() {
  if (busy.value) return;
  busy.value = true;
  note.value = "";
  try {
    const response = await fetch("/api/auth", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ token: token.value }),
    });
    if (response.status === 401) {
      note.value = t("ui.login-invalid");
      return;
    }
    if (!response.ok) {
      note.value = t("ui.login-failed", { status: response.status });
      return;
    }
    window.dispatchEvent(new CustomEvent("app:navigate", { detail: "/admin" }));
  } catch {
    note.value = t("ui.login-offline");
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div class="login-page">
    <form class="login-card" @submit.prevent="submit">
      <div class="bar" style="padding: 0; border: 0; margin-bottom: 6px">
        <h1>sync-center</h1>
        <div class="spacer"></div>
        <LanguageSwitch />
      </div>
      <p class="meta">{{ t("ui.login-title") }}</p>
      <input v-model="token" type="password" autocomplete="current-password" required autofocus />
      <button class="submit" type="submit" :disabled="busy">{{ t("ui.login-submit") }}</button>
      <p class="error">{{ note }}</p>
    </form>
  </div>
</template>
<style scoped>
.login-page { display: grid; place-items: center; height: 100vh; }
.login-card {
  width: 320px;
  padding: 24px;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  background: #fff;
  box-shadow: 0 18px 40px -28px rgba(15, 23, 42, .5);
}
.login-card h1 { margin: 0 0 4px; font-size: 18px; }
.login-card .meta { margin-bottom: 14px; color: #64748b; font-size: 12px; }
.login-card input {
  width: 100%;
  padding: 8px 10px;
  border: 1px solid #cbd5e1;
  border-radius: 7px;
  font: inherit;
}
.login-card button.submit {
  width: 100%;
  margin-top: 10px;
  padding: 8px 10px;
  border: 1px solid #bfdbfe;
  border-radius: 7px;
  background: #eff6ff;
  color: #1d4ed8;
  font: inherit;
  cursor: pointer;
}
.login-card button.submit:hover { background: #dbeafe; }
.login-card .error { margin: 10px 0 0; min-height: 16px; color: #b91c1c; font-size: 12px; }
</style>
