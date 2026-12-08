import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

// 产物直接输出到 Go 的嵌入目录，省掉一步拷贝。
// base 用相对路径，配合 hash 路由，服务挂在任意子路径下都能用。
export default defineConfig({
  base: "./",
  plugins: [vue()],
  build: {
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
    chunkSizeWarningLimit: 1200,
  },
  server: {
    port: 5173,
    proxy: {
      "/api": "http://127.0.0.1:8081",
      "/healthz": "http://127.0.0.1:8081",
    },
  },
});
