<script setup lang="ts">
import { computed, ref } from "vue";
import { api, errorText } from "../api";
import { formatBytes, formatCount, shortHash } from "../format";
import { t, tn } from "../i18n";
import { navigate } from "../router";
import { refresh, state } from "../store";

const notice = ref("");
const error = ref("");
const gcBusy = ref(false);

const overview = computed(() => state.overview);

async function collectGarbage(): Promise<void> {
  gcBusy.value = true;
  error.value = "";
  notice.value = "";
  try {
    const result = await api.gc();
    notice.value = tn(
      "app.system.gc.done",
      result.removed,
      formatCount(result.removed),
      result.durationMs,
    );
    await refresh();
  } catch (cause) {
    error.value = errorText(cause);
  } finally {
    gcBusy.value = false;
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>{{ t("app.system.title") }}</h1>
        <p class="page-sub">{{ t("app.system.subtitle") }}</p>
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

    <p v-if="error" class="error">{{ error }}</p>
    <p v-if="notice" class="notice">{{ notice }}</p>

    <section class="panel">
      <div class="panel-head">
        <h2>{{ t("app.system.devices") }}</h2>
        <span class="muted small">{{
          tn(
            "app.unit.devices",
            state.devices.length,
            formatCount(state.devices.length),
          )
        }}</span>
      </div>
      <p v-if="state.devices.length === 0" class="empty-state">
        {{ t("app.system.devices_empty") }}
      </p>
      <table v-else class="table">
        <thead>
          <tr>
            <th>{{ t("app.table.device") }}</th>
            <th>{{ t("app.table.pubkey") }}</th>
            <th>{{ t("app.table.lanes") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="device in state.devices" :key="device.deviceId">
            <td class="mono">{{ device.deviceId }}</td>
            <td class="mono hash" :title="device.pubkey">
              {{ shortHash(device.pubkey) }}
            </td>
            <td class="mono">{{ formatCount(device.lanes) }}</td>
          </tr>
        </tbody>
      </table>
    </section>

    <section class="panel">
      <div class="panel-head">
        <h2>{{ t("app.system.storage") }}</h2>
        <div class="actions">
          <button
            class="ghost"
            type="button"
            @click="navigate('/system/blobs')"
          >
            {{ t("app.system.view_blobs") }}
          </button>
          <button
            class="ghost"
            type="button"
            :disabled="gcBusy || overview?.activeGc"
            @click="collectGarbage"
          >
            {{
              gcBusy
                ? t("app.system.gc.busy")
                : overview?.activeGc
                  ? t("app.system.gc.active")
                  : t("app.system.gc.run")
            }}
          </button>
        </div>
      </div>
      <div class="panel-body stats stats-3">
        <div class="stat">
          <span class="stat-label">{{ t("app.system.stat.blobs") }}</span>
          <span class="stat-value">{{
            overview ? formatCount(overview.blobs) : "—"
          }}</span>
        </div>
        <div class="stat">
          <span class="stat-label">{{ t("app.system.stat.bytes") }}</span>
          <span class="stat-value">{{
            overview ? formatBytes(overview.blobBytes) : "—"
          }}</span>
        </div>
        <div class="stat">
          <span class="stat-label">{{ t("app.system.stat.snapshots") }}</span>
          <span class="stat-value">{{
            overview ? formatCount(overview.snapshots) : "—"
          }}</span>
        </div>
      </div>
    </section>
  </section>
</template>
