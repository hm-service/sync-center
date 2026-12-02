<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { api, fetchOrLogin, type Entry, type Namespace, type Snapshot, type SnapshotMeta } from "../api";
import { formatSize, formatTime, isText, previewLimit } from "../format";
import { t, useLanguage } from "../i18n";
import { buildTree, type TreeNode } from "../tree";
import LanguageSwitch from "./LanguageSwitch.vue";
import TreeItem from "./TreeItem.vue";

type Preview =
  | { kind: "text"; text: string }
  | { kind: "link"; url: string; path: string; note: string };

const { current } = useLanguage();

const namespaces = ref<Namespace[]>([]);
const snapshots = ref<SnapshotMeta[]>([]);
const files = ref<Entry[]>([]);
const activeNamespace = ref("");
const activeSeq = ref<number | null>(null);
const activeFile = ref("");
const preview = ref<Preview | null>(null);
const failed = ref(false);

const tree = computed<TreeNode[]>(() => buildTree(files.value));

function timeOf(seconds: number): string {
  return formatTime(seconds, current.value);
}

async function loadNamespaces() {
  try {
    namespaces.value = await api<Namespace[]>("/admin/api/namespaces");
  } catch {
    failed.value = true;
    return;
  }
  if (namespaces.value.length) await selectNamespace(namespaces.value[0].name);
}

async function selectNamespace(name: string) {
  activeNamespace.value = name;
  activeSeq.value = null;
  activeFile.value = "";
  files.value = [];
  preview.value = null;
  try {
    // 服务端只保留最近若干快照，这里取全部并在界面上区分新旧
    const data = await api<{ namespace: string; snapshots: SnapshotMeta[] }>(
      "/admin/api/namespaces/" + encodeURIComponent(name) + "/snapshots?limit=100",
    );
    snapshots.value = data.snapshots;
  } catch {
    failed.value = true;
    return;
  }
  if (snapshots.value.length) await selectSnapshot(snapshots.value[0].seq);
}

async function selectSnapshot(seq: number) {
  activeSeq.value = seq;
  activeFile.value = "";
  preview.value = null;
  try {
    const data = await api<Snapshot>(
      "/admin/api/namespaces/" + encodeURIComponent(activeNamespace.value) + "/snapshots/" + seq,
    );
    files.value = data.manifest.files;
  } catch {
    failed.value = true;
  }
}

async function previewFile(file: Entry) {
  activeFile.value = file.path;
  const url = "/admin/api/blob/" + file.hash + "?name=" + encodeURIComponent(file.path);

  if (file.size > previewLimit) {
    preview.value = {
      kind: "link",
      url,
      path: file.path,
      note: t("ui.preview-too-large", { size: formatSize(file.size) }),
    };
    return;
  }
  if (!isText(file.path)) {
    preview.value = {
      kind: "link",
      url,
      path: file.path,
      note: t("ui.binary-file", { size: formatSize(file.size) }),
    };
    return;
  }
  try {
    const response = await fetchOrLogin(url);
    if (!response.ok) throw new Error("preview failed");
    preview.value = { kind: "text", text: await response.text() };
  } catch {
    failed.value = true;
  }
}

async function boot() {
  const params = new URLSearchParams(location.search);
  await loadNamespaces();
  const namespace = params.get("ns");
  if (namespace) await selectNamespace(namespace);
  const seq = params.get("seq");
  if (seq) {
    const value = Number(seq);
    if (Number.isInteger(value) && value > 0) await selectSnapshot(value);
  }
  const file = params.get("file");
  if (file) {
    const entry = files.value.find((item) => item.path === file);
    if (entry) await previewFile(entry);
  }
}

onMounted(boot);
</script>

<template>
  <div class="app">
    <header class="bar">
      <h1>sync-center</h1>
      <span class="muted">{{ t("ui.readonly") }}</span>
      <div class="spacer"></div>
      <LanguageSwitch />
    </header>

    <div class="grid">
      <section class="col">
        <h2>{{ t("ui.namespaces") }}</h2>
        <button
          v-for="namespace in namespaces"
          :key="namespace.name"
          class="item"
          :class="{ active: namespace.name === activeNamespace }"
          @click="selectNamespace(namespace.name)"
        >
          {{ namespace.name }}
          <small>{{ t("ui.updated-at", { time: timeOf(namespace.updatedAt) }) }}</small>
        </button>
        <p v-if="!namespaces.length" class="empty">{{ t("ui.no-namespaces") }}</p>
      </section>

      <section class="col">
        <h2>{{ t("ui.snapshots") }} · {{ snapshots.length }}</h2>
        <button
          v-for="(snapshot, index) in snapshots"
          :key="snapshot.seq"
          class="item snapshot"
          :class="{ active: snapshot.seq === activeSeq, latest: index === 0, stale: index > 0 }"
          @click="selectSnapshot(snapshot.seq)"
        >
          seq {{ snapshot.seq }}
          <small>{{ formatSize(snapshot.totalBytes) }} · {{ timeOf(snapshot.createdAt) }}</small>
        </button>
        <p v-if="!snapshots.length" class="empty">{{ t("ui.no-snapshots") }}</p>
      </section>

      <section class="col">
        <h2>{{ t("ui.files") }} · {{ files.length }}</h2>
        <TreeItem
          v-for="node in tree"
          :key="node.path"
          :node="node"
          :depth="0"
          :active="activeFile"
          @pick="previewFile"
        />
        <p v-if="!files.length" class="empty">{{ t("ui.empty-snapshot") }}</p>
      </section>

      <section class="col">
        <h2>{{ t("ui.preview") }}</h2>
        <pre v-if="preview?.kind === 'text'">{{ preview.text }}</pre>
        <div v-else-if="preview?.kind === 'link'">
          <p class="meta">{{ preview.note }}</p>
          <a :href="preview.url">{{ t("ui.download", { path: preview.path }) }}</a>
        </div>
        <p v-else class="empty">{{ failed ? t("ui.load-failed") : t("ui.click-file") }}</p>
      </section>
    </div>
  </div>
</template>
<style scoped>
.app { height: 100vh; display: flex; flex-direction: column; }

.grid {
  flex: 1;
  display: grid;
  grid-template-columns: 200px 240px minmax(320px, 1fr) minmax(360px, 1.4fr);
  gap: 1px;
  background: #e2e8f0;
  min-height: 0;
}

.col { background: #fff; padding: 12px; overflow: auto; min-height: 0; }
.col h2 {
  margin: 0 0 10px;
  font-size: 11px;
  font-weight: 600;
  color: #64748b;
  text-transform: uppercase;
  letter-spacing: .04em;
}

.item {
  display: block;
  width: 100%;
  margin: 0 0 4px;
  padding: 7px 9px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.item:hover { background: #f1f5f9; }
.item.active { background: #eff6ff; border-color: #bfdbfe; color: #1d4ed8; }
.item small { display: block; color: #94a3b8; font-size: 11px; }

.snapshot { color: #64748b; }
.snapshot.latest { color: #0f172a; }
.snapshot.latest small { color: #1d4ed8; }
.snapshot.stale { opacity: .72; }

pre {
  margin: 0;
  padding: 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
  font: 12px/1.65 ui-monospace, SFMono-Regular, Menlo, monospace;
  white-space: pre-wrap;
  word-break: break-all;
}

.empty { color: #94a3b8; font-size: 12px; }
.meta { color: #64748b; font-size: 12px; margin: 0 0 8px; }
</style>
