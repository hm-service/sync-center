<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { api, errorText } from "../api";
import { formatBytes, formatCount } from "../format";
import { t } from "../i18n";
import { navigate } from "../router";
import type { BlobInfo } from "../types";

const blobs = ref<BlobInfo[]>([]);
const total = ref(0);
const offset = ref(0);
const limit = ref(100);
const error = ref("");
const loading = ref(false);

const page = computed(() => Math.floor(offset.value / limit.value) + 1);
const pageCount = computed(() =>
  Math.max(1, Math.ceil(total.value / limit.value)),
);
const hasPrev = computed(() => offset.value > 0);
const hasNext = computed(() => offset.value + limit.value < total.value);

async function load(): Promise<void> {
  loading.value = true;
  error.value = "";
  try {
    const result = await api.blobs(offset.value, limit.value);
    blobs.value = result.blobs ?? [];
    total.value = result.total;
    offset.value = result.offset;
    limit.value = result.limit;
  } catch (cause) {
    error.value = errorText(cause);
  } finally {
    loading.value = false;
  }
}

onMounted(load);

function step(delta: number): void {
  offset.value = Math.max(0, offset.value + delta * limit.value);
  void load();
}

function changeLimit(): void {
  offset.value = 0;
  void load();
}
</script>

<template>
  <section class="page">
    <nav class="crumbs">
      <a href="/system" @click.prevent="navigate('/system')">{{
        t("app.nav.system")
      }}</a>
      <span class="sep">/</span>
      <span class="mono">blob</span>
    </nav>

    <header class="page-head">
      <div>
        <h1>{{ t("app.blobs.title") }}</h1>
        <p class="page-sub">
          {{ t("app.blobs.subtitle", formatCount(total)) }}
        </p>
      </div>
      <div class="actions">
        <label class="inline-field">
          <span>{{ t("app.blobs.per_page") }}</span>
          <select v-model.number="limit" @change="changeLimit">
            <option :value="50">50</option>
            <option :value="100">100</option>
            <option :value="200">200</option>
            <option :value="500">500</option>
          </select>
        </label>
      </div>
    </header>

    <p v-if="error" class="error">{{ error }}</p>

    <section class="panel">
      <table class="table">
        <thead>
          <tr>
            <th class="index">#</th>
            <th>sha256</th>
            <th>{{ t("app.table.size") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(blob, index) in blobs" :key="blob.sha256">
            <td class="mono muted">{{ offset + index + 1 }}</td>
            <td class="mono hash">{{ blob.sha256 }}</td>
            <td class="mono">{{ formatBytes(blob.size) }}</td>
          </tr>
          <tr v-if="!loading && blobs.length === 0">
            <td colspan="3" class="muted empty">{{ t("app.blobs.empty") }}</td>
          </tr>
        </tbody>
      </table>
    </section>

    <div class="pager">
      <span>{{ t("app.blobs.page", page, pageCount) }}</span>
      <button
        class="ghost"
        type="button"
        :disabled="!hasPrev || loading"
        @click="step(-1)"
      >
        {{ t("app.blobs.prev") }}
      </button>
      <button
        class="ghost"
        type="button"
        :disabled="!hasNext || loading"
        @click="step(1)"
      >
        {{ t("app.blobs.next") }}
      </button>
    </div>
  </section>
</template>

<style scoped>
/* ---- 分页 ---- */
.pager {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  font-size: 12px;
  color: var(--muted);
}
</style>
