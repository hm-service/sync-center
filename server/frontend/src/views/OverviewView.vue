<script setup lang="ts">
import { computed } from "vue";
import { formatBytes, formatCount, formatTime } from "../format";
import { t, tn } from "../i18n";
import { devicePath, navigate, namespacePath } from "../router";
import { namespaces, refresh, state } from "../store";
import type { NamespaceSummary } from "../store";
import type { LaneSummary } from "../types";

const summary = computed(() => [
  {
    label: t("app.overview.stat.namespaces"),
    value: formatCount(namespaces.value.length),
  },
  {
    label: t("app.overview.stat.devices"),
    value: formatCount(state.lanes.length),
  },
  {
    label: t("app.overview.stat.snapshots"),
    value: formatCount(state.overview?.snapshots ?? 0),
  },
  {
    label: t("app.overview.stat.bytes"),
    value: formatBytes(state.overview?.blobBytes ?? 0),
    sub: t("app.overview.stat.bytes_sub"),
  },
]);

function openNamespace(item: NamespaceSummary): void {
  navigate(namespacePath(item.name));
}

function openDevice(lane: LaneSummary): void {
  navigate(devicePath(lane.namespace, lane.deviceId));
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>{{ t("app.overview.title") }}</h1>
        <p class="page-sub">{{ t("app.overview.subtitle") }}</p>
      </div>
      <div class="actions">
        <button
          class="ghost"
          type="button"
          :disabled="state.loading"
          @click="refresh()"
        >
          {{
            state.loading ? t("app.action.refreshing") : t("app.action.refresh")
          }}
        </button>
      </div>
    </header>

    <div class="stats">
      <div v-for="item in summary" :key="item.label" class="stat">
        <span class="stat-label">{{ item.label }}</span>
        <span class="stat-value">{{ item.value }}</span>
        <span v-if="item.sub" class="stat-sub">{{ item.sub }}</span>
      </div>
    </div>

    <div v-if="namespaces.length === 0" class="empty-state panel">
      <strong>{{ t("app.overview.empty_title") }}</strong>
      <span>{{ t("app.overview.empty_body") }}</span>
    </div>

    <div v-else class="ns-grid">
      <article
        v-for="item in namespaces"
        :key="item.name"
        class="ns-card panel"
      >
        <header class="ns-card-head">
          <a
            :href="namespacePath(item.name)"
            class="ns-name"
            @click.prevent="openNamespace(item)"
          >
            {{ item.name }}
          </a>
          <span class="ns-count">{{
            tn(
              "app.overview.device_count",
              item.lanes.length,
              formatCount(item.lanes.length),
            )
          }}</span>
        </header>

        <ul class="dev-list">
          <li v-for="lane in item.lanes" :key="lane.deviceId">
            <button class="dev-row" type="button" @click="openDevice(lane)">
              <span class="dot"></span>
              <span class="name">{{ lane.deviceId }}</span>
              <span class="meta"
                >#{{ lane.head }} · {{ formatTime(lane.updatedAt) }}</span
              >
            </button>
          </li>
        </ul>

        <footer class="ns-card-foot">
          <span
            >{{ t("app.table.snapshots") }}
            <span class="mono">{{ formatCount(item.snapshots) }}</span></span
          >
          <span
            >{{ t("app.table.bytes") }}
            <span class="mono">{{ formatBytes(item.bytes) }}</span></span
          >
          <span class="mono" style="margin-left: auto">{{
            formatTime(item.updatedAt)
          }}</span>
        </footer>
      </article>
    </div>
  </section>
</template>

<style scoped>
/* ---- 命名空间卡片 ---- */
.ns-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: 14px;
}
.ns-card {
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
.ns-card-head {
  display: flex;
  align-items: baseline;
  gap: 8px;
  padding: 15px 18px 11px;
}
.ns-name {
  font-family: var(--mono);
  font-size: 16px;
  font-weight: 600;
}
.ns-count {
  margin-left: auto;
  font-size: 12px;
  color: var(--muted);
}
.ns-card .dev-list {
  list-style: none;
  margin: 0;
  padding: 0 8px 8px;
  display: flex;
  flex-direction: column;
  gap: 1px;
}
.dev-row {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 7px 10px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  text-align: left;
}
.dev-row:hover {
  background: var(--hover);
}
.dev-row .name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--mono);
  font-size: 12.5px;
}
.dev-row .meta {
  flex: none;
  margin-left: auto;
  font-family: var(--mono);
  font-size: 11.5px;
  color: var(--muted);
  white-space: nowrap;
}
.dev-row .dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--ok);
  flex: none;
}
.dev-row .dot.off {
  background: var(--muted);
}
.ns-card-foot {
  display: flex;
  gap: 14px;
  padding: 10px 18px;
  border-top: 1px solid var(--border);
  background: var(--panel-soft);
  font-size: 11.5px;
  color: var(--muted);
}
.ns-card-foot .mono {
  color: var(--text);
}
</style>
