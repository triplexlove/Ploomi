import { defineConfig } from "vite";

// 产物用相对路径：Wails 的资源服务器和直接用 file:// 打开预览都能加载
export default defineConfig({
  base: "./",
  server: { host: "127.0.0.1", port: Number(process.env.WAILS_VITE_PORT) || 9245, strictPort: true },
  build: { target: "safari16", outDir: "dist" },
});
