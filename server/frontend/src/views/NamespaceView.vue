<script setup lang="ts">
import { computed } from "vue";
import { formatBytes, formatCount, formatTime, shortHash } from "../format";
import { t, tn } from "../i18n";
import { devicePath, navigate } from "../router";
import { namespaceOf, refresh, state } from "../store";
import type { LaneSummary } from "../types";

const props = defineProps<{ namespace: string }>();

const group = computed(() => namespaceOf(props.namespace));
const lanes = computed<LaneSummary[]>(() => group.value?.lanes ?? []);

function openDevice(lane: LaneSummary): void {
  navigate(devicePath(lane.namespace, lane.deviceId));
}
</script>

<template>
  <section class="page">
    <nav class="crumbs">
      <a href="/" @click.prevent="navigate('/')">{{ t("app.nav.overview") }}</a>
      <span class="sep">/</span>
      <span class="mono">{{ namespace }}</span>
    </nav>

    <header class="page-head">
      <div>
        <h1 class="mono">{{ namespace }}</h1>
        <p class="page-sub">
          {{ t("app.namespace.subtitle") }}
        </p>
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
      <div class="stat">
        <span class="stat-label">{{ t("app.namespace.stat.devices") }}</span>
        <span class="stat-value">{{ formatCount(lanes.length) }}</span>
      </div>
      <div class="stat">
        <span class="stat-label">{{ t("app.namespace.stat.snapshots") }}</span>
        <span class="stat-value">{{ formatCount(group?.snapshots ?? 0) }}</span>
      </div>
      <div class="stat">
        <span class="stat-label">{{ t("app.namespace.stat.bytes") }}</span>
        <span class="stat-value">{{ formatBytes(group?.bytes ?? 0) }}</span>
      </div>
      <div class="stat">
        <span class="stat-label">{{ t("app.namespace.stat.updated") }}</span>
        <span class="stat-value" style="font-size: 14px">{{
          formatTime(group?.updatedAt ?? 0)
        }}</span>
      </div>
    </div>

    <div v-if="!state.loaded && state.loading" class="empty-state panel">
      {{ t("app.action.loading") }}
    </div>

    <div v-else-if="group === null" class="empty-state panel">
      <strong>{{ t("app.namespace.missing_title", namespace) }}</strong>
      <span>{{ t("app.namespace.missing_body") }}</span>
    </div>

    <section v-else class="panel">
      <div class="panel-head">
        <h2>{{ t("app.namespace.devices") }}</h2>
        <span class="muted small">{{
          tn("app.unit.devices", lanes.length, formatCount(lanes.length))
        }}</span>
      </div>
      <table class="table">
        <thead>
          <tr>
            <th>{{ t("app.table.device") }}</th>
            <th>{{ t("app.table.head") }}</th>
            <th>{{ t("app.table.snapshots") }}</th>
            <th>{{ t("app.table.bytes") }}</th>
            <th>{{ t("app.table.pubkey") }}</th>
            <th>{{ t("app.table.updated") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="lane in lanes"
            :key="lane.deviceId"
            class="clickable"
            tabindex="0"
            @click="openDevice(lane)"
            @keydown.enter="openDevice(lane)"
          >
            <td class="mono">{{ lane.deviceId }}</td>
            <td class="mono subtle">#{{ lane.head }}</td>
            <td class="mono">{{ formatCount(lane.snapshots) }}</td>
            <td class="mono">{{ formatBytes(lane.bytes) }}</td>
            <td class="mono hash" :title="lane.pubkey">
              {{ shortHash(lane.pubkey) }}
            </td>
            <td class="mono">{{ formatTime(lane.updatedAt) }}</td>
          </tr>
        </tbody>
      </table>
    </section>
  </section>
</template>
