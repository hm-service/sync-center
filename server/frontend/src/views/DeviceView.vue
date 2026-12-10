<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";
import { api, errorText } from "../api";
import { formatBytes, formatCount, formatTime, shortHash } from "../format";
import { t, tn } from "../i18n";
import { navigate, namespacePath } from "../router";
import { refresh } from "../store";
import type { LaneDetail, LaneSummary, Snapshot, SnapshotMeta } from "../types";

const props = defineProps<{ namespace: string; deviceId: string }>();

const detail = ref<LaneDetail | null>(null);
const error = ref("");
const notice = ref("");
const loading = ref(false);
const actionBusy = ref(false);

const lane = computed<LaneSummary | null>(() => detail.value?.lane ?? null);
const recent = computed<SnapshotMeta[]>(() => detail.value?.recent ?? []);
const tags = computed<[string, number][]>(() =>
  Object.entries(lane.value?.tags ?? {}).sort((left, right) =>
    left[0].localeCompare(right[0]),
  ),
);

async function load(): Promise<void> {
  loading.value = true;
  error.value = "";
  try {
    detail.value = await api.lane(props.namespace, props.deviceId);
    error.value = "";
  } catch (cause) {
    error.value = errorText(cause);
  } finally {
    loading.value = false;
  }
}

async function perform(
  action: () => Promise<unknown>,
  message: string,
): Promise<void> {
  actionBusy.value = true;
  error.value = "";
  notice.value = "";
  try {
    await action();
    notice.value = message;
    await Promise.all([load(), refresh()]);
  } catch (cause) {
    error.value = errorText(cause);
  } finally {
    actionBusy.value = false;
  }
}

// ---- manifest 展开 ----

const openSeq = ref<number | null>(null);
const manifest = ref<Snapshot | null>(null);
const manifestError = ref("");
const manifestBusy = ref(false);
let manifestToken = 0;

async function toggleSnapshot(seq: number): Promise<void> {
  if (openSeq.value === seq) {
    openSeq.value = null;
    manifest.value = null;
    manifestError.value = "";
    manifestToken += 1;
    return;
  }
  openSeq.value = seq;
  manifest.value = null;
  manifestError.value = "";
  manifestBusy.value = true;
  const token = ++manifestToken;
  try {
    const snapshot = await api.snapshot(props.namespace, props.deviceId, seq);
    if (token === manifestToken) manifest.value = snapshot;
  } catch (cause) {
    if (token === manifestToken) manifestError.value = errorText(cause);
  } finally {
    if (token === manifestToken) manifestBusy.value = false;
  }
}

// ---- 操作 ----

const tagEditor = ref<number | null>(null);
const tagDraft = ref("");
const tagInput = ref<HTMLInputElement | null>(null);

// 单值标签：每条快照最多一个。
function tagOf(seq: number): string | null {
  return tags.value.find(([, value]) => value === seq)?.[0] ?? null;
}

function setTagInput(element: unknown): void {
  tagInput.value = element instanceof HTMLInputElement ? element : null;
}

async function openTagEditor(seq: number): Promise<void> {
  tagEditor.value = seq;
  tagDraft.value = tagOf(seq) ?? "";
  await nextTick();
  tagInput.value?.focus();
  tagInput.value?.select();
}

function closeTagEditor(): void {
  tagEditor.value = null;
  tagDraft.value = "";
}

async function commitTag(seq: number): Promise<void> {
  const name = tagDraft.value.trim();
  if (name === "") {
    error.value = t("app.device.tag_empty");
    return;
  }
  if (name === tagOf(seq)) {
    closeTagEditor();
    return;
  }
  await perform(
    () => api.tag(props.namespace, props.deviceId, name, seq),
    t("app.device.tag_set", name, seq),
  );
  if (tagEditor.value === seq) closeTagEditor();
}

async function removeTagOf(seq: number): Promise<void> {
  const name = tagOf(seq);
  if (name === null) return;
  await perform(
    () => api.untag(props.namespace, props.deviceId, name),
    t("app.device.tag_removed", name),
  );
}

// 切换设备时保留上一份内容直到新数据到达，避免整页塌陷再展开的闪动。
// 放在脚本末尾：immediate 回调会直接调用上面定义的状态与函数。
watch(
  () => [props.namespace, props.deviceId] as const,
  () => {
    openSeq.value = null;
    manifest.value = null;
    manifestError.value = "";
    manifestToken += 1;
    tagEditor.value = null;
    tagDraft.value = "";
    void load();
  },
  { immediate: true },
);
</script>

<template>
  <section class="page" :class="{ switching: loading && lane !== null }">
    <nav class="crumbs">
      <a href="/" @click.prevent="navigate('/')">{{ t("app.nav.overview") }}</a>
      <span class="sep">/</span>
      <a
        :href="namespacePath(namespace)"
        class="mono"
        @click.prevent="navigate(namespacePath(namespace))"
      >
        {{ namespace }}
      </a>
      <span class="sep">/</span>
      <span class="mono">{{ deviceId }}</span>
    </nav>

    <p v-if="error" class="error">{{ error }}</p>
    <p v-if="notice" class="notice">{{ notice }}</p>
    <p v-if="loading && !lane" class="muted">{{ t("app.action.loading") }}</p>

    <template v-if="lane">
      <header class="device-head">
        <div>
          <div class="device-title">
            <h1>{{ lane.deviceId }}</h1>
          </div>
          <p class="meta-line">
            {{ t("app.device.meta.namespace") }}
            <a
              :href="namespacePath(lane.namespace)"
              class="mono"
              @click.prevent="navigate(namespacePath(lane.namespace))"
              >{{ lane.namespace }}</a
            >
            · {{ t("app.device.meta.pubkey") }}
            <span class="mono" :title="lane.pubkey">{{
              shortHash(lane.pubkey)
            }}</span>
            · {{ t("app.device.meta.created", formatTime(lane.createdAt)) }} ·
            {{ t("app.device.meta.updated", formatTime(lane.updatedAt)) }}
          </p>
        </div>
        <div class="actions">
          <button
            class="ghost"
            type="button"
            :disabled="loading"
            @click="load()"
          >
            {{ loading ? t("app.action.refreshing") : t("app.action.refresh") }}
          </button>
        </div>
      </header>

      <div class="stats">
        <div class="stat">
          <span class="stat-label">{{ t("app.device.stat.head") }}</span>
          <span class="stat-value">#{{ lane.head }}</span>
        </div>
        <div class="stat">
          <span class="stat-label">{{ t("app.device.stat.snapshots") }}</span>
          <span class="stat-value">{{ formatCount(lane.snapshots) }}</span>
        </div>
        <div class="stat">
          <span class="stat-label">{{ t("app.device.stat.bytes") }}</span>
          <span class="stat-value">{{ formatBytes(lane.bytes) }}</span>
        </div>
        <div class="stat">
          <span class="stat-label">{{ t("app.device.stat.tags") }}</span>
          <span class="stat-value">{{ formatCount(tags.length) }}</span>
        </div>
      </div>

      <section class="panel">
        <div class="panel-head">
          <h2>{{ t("app.device.timeline") }}</h2>
          <span class="muted small">{{
            tn(
              "app.device.timeline_count",
              recent.length,
              formatCount(recent.length),
            )
          }}</span>
        </div>
        <p v-if="recent.length === 0" class="empty-state">
          {{ t("app.device.empty") }}
        </p>
        <ol v-else class="timeline">
          <li
            v-for="snapshot in recent"
            :key="snapshot.seq"
            class="timeline-item"
          >
            <div
              class="timeline-row"
              :class="{ open: openSeq === snapshot.seq }"
            >
              <div
                class="timeline-head"
                :class="{ open: openSeq === snapshot.seq }"
                role="button"
                tabindex="0"
                @click="toggleSnapshot(snapshot.seq)"
                @keydown.enter.prevent="toggleSnapshot(snapshot.seq)"
                @keydown.space.prevent="toggleSnapshot(snapshot.seq)"
              >
                <span class="mono seq">#{{ snapshot.seq }}</span>
                <span class="mono time">{{
                  formatTime(snapshot.createdAt)
                }}</span>
                <span class="tag-slot" @click.stop @keydown.stop>
                  <input
                    v-if="tagEditor === snapshot.seq"
                    :ref="setTagInput"
                    v-model="tagDraft"
                    class="tag-input"
                    :placeholder="t('app.device.tag.placeholder')"
                    autocomplete="off"
                    @keydown.enter.prevent="commitTag(snapshot.seq)"
                    @keydown.esc.prevent="closeTagEditor()"
                    @blur="closeTagEditor()"
                  />
                  <span v-else-if="tagOf(snapshot.seq)" class="tag-chip">
                    <span
                      class="mono tag-name"
                      role="button"
                      tabindex="0"
                      @click.stop="openTagEditor(snapshot.seq)"
                      @keydown.enter.prevent="openTagEditor(snapshot.seq)"
                    >
                      {{ tagOf(snapshot.seq) }}
                    </span>
                    <button
                      class="chip-x"
                      type="button"
                      :disabled="actionBusy"
                      :title="
                        t('app.device.tag.remove', tagOf(snapshot.seq) ?? '')
                      "
                      @click.stop="removeTagOf(snapshot.seq)"
                    >
                      ×
                    </button>
                  </span>
                  <button
                    v-else
                    class="link tag-add"
                    type="button"
                    @click.stop="openTagEditor(snapshot.seq)"
                  >
                    {{ t("app.device.tag.add") }}
                  </button>
                </span>
                <span class="mono dim">{{
                  t("app.device.parent", snapshot.parent)
                }}</span>
                <span class="mono dim">{{
                  formatBytes(snapshot.totalBytes)
                }}</span>
                <span class="mono dim">{{
                  tn(
                    "app.device.files",
                    snapshot.fileCount ?? 0,
                    formatCount(snapshot.fileCount ?? 0),
                  )
                }}</span>
                <span class="chevron">{{
                  openSeq === snapshot.seq
                    ? t("app.device.collapse")
                    : t("app.device.expand")
                }}</span>
              </div>
            </div>
            <div v-if="openSeq === snapshot.seq" class="manifest">
              <p v-if="manifestBusy" class="muted" style="padding: 12px 18px">
                {{ t("app.device.manifest_loading") }}
              </p>
              <p
                v-else-if="manifestError"
                class="error"
                style="padding: 12px 18px"
              >
                {{ manifestError }}
              </p>
              <template v-else-if="manifest">
                <p
                  v-if="(manifest.files ?? []).length === 0"
                  class="muted"
                  style="padding: 12px 18px"
                >
                  {{ t("app.device.manifest_empty") }}
                </p>
                <table v-else class="table manifest-table">
                  <thead>
                    <tr>
                      <th>{{ t("app.table.path") }}</th>
                      <th>{{ t("app.table.size") }}</th>
                      <th>sha256</th>
                      <th>{{ t("app.table.mtime") }}</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="file in manifest.files ?? []" :key="file.path">
                      <td class="mono path">{{ file.path }}</td>
                      <td class="mono">{{ formatBytes(file.size) }}</td>
                      <td class="mono hash" :title="file.sha256">
                        {{ shortHash(file.sha256) }}
                      </td>
                      <td class="mono">{{ formatTime(file.mtime / 1000) }}</td>
                    </tr>
                  </tbody>
                </table>
              </template>
            </div>
          </li>
        </ol>
      </section>
    </template>
  </section>
</template>

<style scoped>
/* ---- 设备详情 ---- */
.switching {
  opacity: 0.55;
  transition: opacity 0.12s ease;
}
.device-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}
.device-title {
  display: flex;
  align-items: center;
  gap: 10px;
}
.device-title h1 {
  font-family: var(--mono);
  font-size: 20px;
}
.meta-line {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--muted);
}

.timeline {
  list-style: none;
  margin: 0;
  padding: 0;
}
.timeline-item + .timeline-item {
  border-top: 1px solid var(--border);
}
.timeline-row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding-right: 18px;
}
.timeline-row:hover,
.timeline-row.open {
  background: var(--hover);
}
.timeline-row .timeline-head {
  flex: 1;
  min-width: 0;
  padding-right: 0;
}
.timeline-head {
  display: flex;
  gap: 14px;
  align-items: baseline;
  width: 100%;
  padding: 9px 18px;
  background: transparent;
  text-align: left;
  font-size: 12.5px;
  cursor: pointer;
}
.timeline-head:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: -2px;
}
.timeline-head .seq {
  color: var(--accent);
  min-width: 46px;
  font-weight: 500;
}
.timeline-head .time {
  color: var(--text);
}
.timeline-head .dim {
  color: var(--muted);
  font-size: 11.5px;
}
.timeline-head .chevron {
  margin-left: auto;
  color: var(--muted);
  font-size: 11.5px;
}

.tag-slot {
  align-self: center;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-height: 17px;
}
.tag-chip {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 1px 3px 1px 7px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent-strong);
  font-size: 11px;
}
.tag-chip .chip-x {
  padding: 0 3px;
  border: 0;
  background: none;
  color: inherit;
  font-size: 12px;
  line-height: 1;
  cursor: pointer;
  opacity: 0.6;
}
.tag-chip .chip-x:hover {
  opacity: 1;
  color: var(--danger);
}
.tag-chip .tag-name {
  cursor: pointer;
}
.tag-add {
  font-size: 11.5px;
  color: var(--muted);
}
.tag-add:hover {
  color: var(--accent);
}
.tag-input {
  width: 118px;
  padding: 2px 7px;
  font-size: 11.5px;
}

.manifest {
  padding: 2px 0 14px;
  background: var(--panel-soft);
  border-top: 1px solid var(--border);
}
.manifest-table th,
.manifest-table td {
  padding: 6px 12px;
}
.manifest-table {
  background: var(--panel);
}
.manifest-table .path {
  word-break: break-all;
}
</style>
