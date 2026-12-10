import vue from "@vitejs/plugin-vue";
import { defineConfig } from "vite";

// 产物固定为 frontend/dist，由根目录 web.go 整体嵌入；管理面与数据面同源，不需要代理。
export default defineConfig({
  plugins: [vue()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
});
