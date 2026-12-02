<script setup lang="ts">
import { languages, t, useLanguage } from "../i18n";

const { current, setLanguage } = useLanguage();
</script>

<template>
  <div class="langs">
    <button
      v-for="lang in languages"
      :key="lang"
      type="button"
      :class="{ on: current === lang }"
      :title="t('ui.language')"
      @click="setLanguage(lang)"
    >
      {{ lang.toUpperCase() }}
    </button>
  </div>
</template>
<style scoped>
.langs { display: flex; gap: 4px; }
.langs button {
  padding: 3px 10px;
  border: 1px solid #e2e8f0;
  border-radius: 6px;
  background: #fff;
  color: #64748b;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.langs button.on { border-color: #bfdbfe; background: #eff6ff; color: #1d4ed8; }
</style>
