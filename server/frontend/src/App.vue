<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { api, setUnauthorizedHandler } from "./api";
import { t } from "./i18n";
import {
  devicePath,
  navigate,
  namespacePath,
  route,
  startRouter,
} from "./router";
import { namespaces, refresh, state } from "./store";
import BlobsView from "./views/BlobsView.vue";
import DeviceView from "./views/DeviceView.vue";
import LoginView from "./views/LoginView.vue";
import NamespaceView from "./views/NamespaceView.vue";
import OverviewView from "./views/OverviewView.vue";
import SystemView from "./views/SystemView.vue";

startRouter();
setUnauthorizedHandler(() => {
  if (route.value.name !== "login") navigate("/login", true);
});

const current = computed(() => route.value);
const isLogin = computed(() => current.value.name === "login");
const activeNamespace = computed(() => {
  const value = current.value;
  return value.name === "namespace" || value.name === "device"
    ? value.namespace
    : "";
});

// 侧栏是两层树：命名空间 → 设备。展开状态只存在本地。
const expanded = ref<Set<string>>(new Set());

function isExpanded(name: string): boolean {
  return expanded.value.has(name);
}

function toggleNamespace(name: string): void {
  const next = new Set(expanded.value);
  if (next.has(name)) next.delete(name);
  else next.add(name);
  expanded.value = next;
}

function isActiveDevice(namespace: string, deviceId: string): boolean {
  const value = current.value;
  return (
    value.name === "device" &&
    value.namespace === namespace &&
    value.deviceId === deviceId
  );
}

// 当前路由所在的命名空间始终展开。
watch(
  activeNamespace,
  (name) => {
    if (name !== "" && !expanded.value.has(name)) {
      expanded.value = new Set([...expanded.value, name]);
    }
  },
  { immediate: true },
);

onMounted(() => {
  if (!isLogin.value) void refresh();
});

// 登录成功或会话恢复后补一次数据。
watch(
  () => route.value.name,
  (name) => {
    if (name !== "login" && !state.loaded) void refresh();
  },
);

function go(path: string): void {
  if (isLogin.value) return;
  navigate(path);
}

async function logout(): Promise<void> {
  try {
    await api.logout();
  } catch {
    // 会话已失效时同样回登录页
  }
  navigate("/login", true);
}
</script>

<template>
  <LoginView v-if="isLogin" />
  <div v-else class="shell">
    <aside class="sidebar">
      <div class="brand">
        <span class="mark">sc</span>
        <span>sync-center</span>
      </div>

      <nav class="nav">
        <a
          href="/"
          class="nav-link"
          :class="{ active: current.name === 'overview' }"
          @click.prevent="go('/')"
        >
          {{ t("app.nav.overview") }}
        </a>
      </nav>

      <div class="nav-group">
        <span class="nav-label">{{ t("app.nav.namespaces") }}</span>
        <p v-if="namespaces.length === 0" class="nav-empty">
          {{ t("app.nav.empty") }}
        </p>
        <template v-for="item in namespaces" :key="item.name">
          <div
            class="tree-row"
            :class="{ active: activeNamespace === item.name }"
          >
            <button
              class="tree-toggle"
              type="button"
              :aria-expanded="isExpanded(item.name)"
              :title="
                isExpanded(item.name)
                  ? t('app.tree.collapse')
                  : t('app.tree.expand')
              "
              @click="toggleNamespace(item.name)"
            >
              {{ isExpanded(item.name) ? "▾" : "▸" }}
            </button>
            <a
              :href="namespacePath(item.name)"
              class="tree-name"
              @click.prevent="go(namespacePath(item.name))"
            >
              {{ item.name }}
            </a>
            <span class="count">{{ item.lanes.length }}</span>
          </div>
          <ul v-if="isExpanded(item.name)" class="tree-leaves">
            <li v-for="lane in item.lanes" :key="lane.deviceId">
              <a
                :href="devicePath(item.name, lane.deviceId)"
                class="tree-leaf"
                :class="{ active: isActiveDevice(item.name, lane.deviceId) }"
                @click.prevent="go(devicePath(item.name, lane.deviceId))"
              >
                <span class="mono">{{ lane.deviceId }}</span>
              </a>
            </li>
          </ul>
        </template>
      </div>

      <nav class="nav">
        <a
          href="/system"
          class="nav-link"
          :class="{
            active: current.name === 'system' || current.name === 'blobs',
          }"
          @click.prevent="go('/system')"
        >
          {{ t("app.nav.system") }}
        </a>
      </nav>

      <div class="sidebar-foot">
        <button class="link muted" type="button" @click="logout">
          {{ t("app.nav.logout") }}
        </button>
      </div>
    </aside>

    <main class="content">
      <p v-if="state.error" class="error" style="margin-bottom: 14px">
        {{ state.error }}
      </p>
      <OverviewView v-if="current.name === 'overview'" />
      <NamespaceView
        v-else-if="current.name === 'namespace'"
        :key="current.namespace"
        :namespace="current.namespace"
      />
      <DeviceView
        v-else-if="current.name === 'device'"
        :namespace="current.namespace"
        :device-id="current.deviceId"
      />
      <SystemView v-else-if="current.name === 'system'" />
      <BlobsView v-else-if="current.name === 'blobs'" />
      <section v-else class="page">
        <div class="empty-state panel">
          <strong>{{ t("app.not_found.title") }}</strong>
          <span>{{ t("app.not_found.body") }}</span>
          <button class="ghost" type="button" @click="go('/')">
            {{ t("app.not_found.back") }}
          </button>
        </div>
      </section>
    </main>
  </div>
</template>

<style scoped>
/* ---- 骨架 ---- */

.shell {
  display: grid;
  grid-template-columns: 232px minmax(0, 1fr);
  min-height: 100vh;
}

.sidebar {
  position: sticky;
  top: 0;
  display: flex;
  flex-direction: column;
  gap: 18px;
  height: 100vh;
  padding: 18px 14px;
  overflow-y: auto;
  background: var(--panel);
  border-right: 1px solid var(--border);
}

.brand {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 0 6px;
  font-weight: 600;
}

.mark {
  display: grid;
  place-items: center;
  width: 24px;
  height: 24px;
  border-radius: 7px;
  background: var(--text);
  color: #fff;
  font-family: var(--mono);
  font-size: 11px;
  letter-spacing: 0.02em;
}

.mark.lg {
  width: 27px;
  height: 27px;
  border-radius: 8px;
}

.brand .sub {
  font-size: 11px;
  font-weight: 400;
  color: var(--muted);
}

.nav {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.nav-link {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 10px;
  border-radius: 7px;
  color: var(--text);
  font-size: 13px;
}

.nav-link:hover {
  background: var(--hover);
  color: var(--text);
}

.nav-link.active {
  background: var(--accent-soft);
  color: var(--accent-strong);
  font-weight: 500;
}

.nav-link .count {
  margin-left: auto;
  font-family: var(--mono);
  font-size: 11px;
  color: var(--muted);
}

.nav-link.active .count {
  color: var(--accent-strong);
}

.nav-group {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin-top: 14px;
}

.nav-label {
  padding: 0 10px 5px;
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.07em;
  text-transform: uppercase;
  color: var(--muted);
}

.nav-empty {
  padding: 0 10px;
  font-size: 12px;
  color: var(--muted);
}

.sidebar-foot {
  margin-top: auto;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}

.content {
  min-width: 0;
  padding: 26px 30px 48px;
}

.tree-row {
  display: flex;
  align-items: center;
  gap: 2px;
  padding: 4px 10px 4px 2px;
  border-radius: 7px;
  font-size: 13px;
}

.tree-row:hover {
  background: var(--hover);
}

.tree-row.active {
  background: var(--accent-soft);
}

.tree-toggle {
  display: grid;
  place-items: center;
  width: 18px;
  height: 18px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--muted);
  font-size: 10px;
  line-height: 1;
}

.tree-toggle:hover {
  color: var(--text);
}

.tree-row.active .tree-toggle {
  color: var(--accent-strong);
}

.tree-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text);
  font-family: var(--mono);
}

.tree-name:hover {
  color: var(--text);
  text-decoration: none;
}

.tree-row.active .tree-name {
  color: var(--accent-strong);
  font-weight: 500;
}

.tree-row .count {
  font-family: var(--mono);
  font-size: 11px;
  color: var(--muted);
}

.tree-row.active .count {
  color: var(--accent-strong);
}

.tree-leaves {
  list-style: none;
  margin: 0 0 4px;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.tree-leaf {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px 4px 24px;
  border-radius: 7px;
  color: var(--muted);
  font-size: 12px;
}

.tree-leaf:hover {
  background: var(--hover);
  color: var(--text);
  text-decoration: none;
}

.tree-leaf.active {
  background: var(--accent-soft);
  color: var(--accent-strong);
}

.tree-leaf .mono {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.leaf-mark {
  margin-left: auto;
  font-size: 10px;
  color: var(--muted);
}

@media (max-width: 760px) {
  .shell {
    grid-template-columns: 1fr;
  }
  .sidebar {
    position: static;
    height: auto;
    flex-direction: row;
    flex-wrap: nowrap;
    align-items: center;
    gap: 8px;
    padding: 10px 12px;
    overflow-x: auto;
    border-right: 0;
    border-bottom: 1px solid var(--border);
  }
  .brand,
  .nav-link,
  .sidebar-foot {
    flex: none;
    white-space: nowrap;
  }
  .brand {
    padding: 0 4px;
  }
  .nav-link {
    padding: 6px 8px;
  }
  .nav-link .count {
    display: none;
  }
  .tree-row {
    flex: none;
    padding: 6px 8px;
  }
  .tree-toggle,
  .tree-leaves,
  .tree-row .count {
    display: none;
  }
  .nav {
    flex-direction: row;
    align-items: center;
  }
  .nav-group {
    flex-direction: row;
    margin-top: 0;
  }
  .nav-label {
    display: none;
  }
  .sidebar-foot {
    margin-top: 0;
    margin-left: auto;
    padding-top: 0;
    border-top: 0;
  }
  .content {
    padding: 18px 16px 40px;
  }
}
</style>
