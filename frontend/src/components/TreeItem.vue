<script setup lang="ts">
import { computed, ref } from "vue";
import type { Entry } from "../api";
import { formatSize, formatStamp } from "../format";
import type { TreeNode } from "../tree";

const props = defineProps<{ node: TreeNode; depth: number; active: string }>();
const emit = defineEmits<{ pick: [file: Entry] }>();

// 目录默认展开第一层，更深的折叠起来，126 个文件不至于一上来就铺满
const open = ref(props.depth < 1);

// 每层缩进 14px；目录行左留 6px，文件行再让出三角位置，对齐到目录名下方
const dirStyle = computed(() => ({ paddingLeft: `${6 + props.depth * 14}px` }));
const fileStyle = computed(() => ({ paddingLeft: `${22 + props.depth * 14}px` }));
</script>

<template>
  <div
    v-if="node.file"
    class="file-row"
    :class="{ active: active === node.file.path }"
    :style="fileStyle"
    @click="emit('pick', node.file)"
  >
    <span class="name">{{ node.name }}</span>
    <span class="meta">{{ formatSize(node.file.size) }} · {{ formatStamp(node.file.mtime) }}</span>
  </div>
  <template v-else>
    <div class="dir" :class="{ open }" :style="dirStyle" @click="open = !open">{{ node.name }}</div>
    <div v-show="open">
      <TreeItem
        v-for="child in node.children"
        :key="child.path"
        :node="child"
        :depth="depth + 1"
        :active="active"
        @pick="emit('pick', $event)"
      />
    </div>
  </template>
</template>
<style scoped>
.dir {
  padding: 4px 6px;
  font-size: 12px;
  color: #334155;
  cursor: pointer;
  user-select: none;
  border-radius: 5px;
}
.dir:hover { background: #f8fafc; }
.dir::before {
  content: "";
  display: inline-block;
  width: 0;
  height: 0;
  margin-right: 6px;
  border-left: 5px solid #94a3b8;
  border-top: 4px solid transparent;
  border-bottom: 4px solid transparent;
  vertical-align: middle;
  transition: transform .1s;
}
.dir.open::before { transform: rotate(90deg); }

.file-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 10px;
  padding: 4px 6px;
  border-radius: 5px;
  font-size: 12px;
  cursor: pointer;
}
.file-row:hover { background: #f8fafc; }
.file-row.active { background: #eff6ff; }
.file-row .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.file-row .meta { flex: none; color: #94a3b8; font-size: 11px; white-space: nowrap; }
</style>
