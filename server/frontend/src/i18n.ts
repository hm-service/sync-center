import enRaw from "../i18n/en-us.lang?raw";
import zhRaw from "../i18n/zh-cn.lang?raw";

type Messages = Record<string, string>;

const catalog: Record<string, Messages> = {
  "en-us": JSON.parse(enRaw) as Messages,
  "zh-cn": JSON.parse(zhRaw) as Messages,
};

// 浏览器语言逐个匹配，命中中文或英文就用对应的语言文件，否则用简体中文。
function pick(): string {
  const tags =
    navigator.languages.length > 0 ? navigator.languages : [navigator.language];
  for (const tag of tags) {
    const lower = tag.toLowerCase();
    if (lower === "zh" || lower.startsWith("zh-")) return "zh-cn";
    if (lower === "en" || lower.startsWith("en-")) return "en-us";
  }
  return "zh-cn";
}

export const language = pick();
export const languageTag = language === "zh-cn" ? "zh-CN" : "en-US";

// 文案按 key 查表；缺条目时返回 key 本身，与语言文件一一对应。
export function t(key: string, ...args: (string | number)[]): string {
  const text = catalog[language]?.[key] ?? key;
  return text.replace(/\{(\d+)\}/g, (_match, index: string) =>
    String(args[Number(index)] ?? ""),
  );
}

const plural = new Intl.PluralRules(languageTag);

// 复数文案按语言的复数规则选 key，例如 app.device.files.one / .other。
export function tn(
  key: string,
  count: number,
  ...args: (string | number)[]
): string {
  return t(`${key}.${plural.select(count)}`, ...args);
}
