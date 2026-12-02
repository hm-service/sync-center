import { ref } from "vue";
import enUs from "./en-us.lang?raw";
import zhCn from "./zh-cn.lang?raw";

export const languages = ["zh-cn", "en-us"] as const;
export type Language = (typeof languages)[number];

const dictionaries: Record<Language, Record<string, string>> = {
  "zh-cn": JSON.parse(zhCn) as Record<string, string>,
  "en-us": JSON.parse(enUs) as Record<string, string>,
};

const storageKey = "lang";
const current = ref<Language>(detect());

function detect(): Language {
  const saved = localStorage.getItem(storageKey);
  if (saved === "zh-cn" || saved === "en-us") return saved;
  return (navigator.language || "en").toLowerCase().startsWith("zh") ? "zh-cn" : "en-us";
}

export function t(key: string, params?: Record<string, string | number>): string {
  let text = dictionaries[current.value][key] ?? key;
  if (params) {
    for (const [name, value] of Object.entries(params)) {
      text = text.replaceAll("{" + name + "}", String(value));
    }
  }
  return text;
}

export function setLanguage(next: Language): void {
  current.value = next;
  localStorage.setItem(storageKey, next);
  document.documentElement.lang = next;
}

export function useLanguage() {
  return { current, setLanguage, t };
}

document.documentElement.lang = current.value;
