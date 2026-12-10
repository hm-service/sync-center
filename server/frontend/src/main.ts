import { createApp } from "vue";
import App from "./App.vue";
import { language, t } from "./i18n";
import "./styles.css";

document.documentElement.lang = language === "zh-cn" ? "zh-CN" : "en-US";
document.title = t("app.title");
createApp(App).mount("#app");
