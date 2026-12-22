import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// H5 构建产物直接输出到服务端内嵌目录，由 Go 的 embed.FS 提供静态资源。
export default defineConfig({
  plugins: [vue()],
  base: '/',
  build: {
    outDir: '../server/internal/webui/dist',
    emptyOutDir: true,
  },
  server: {
    host: '127.0.0.1',
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
      '/ws': {
        target: 'ws://127.0.0.1:8080',
        ws: true,
      },
      '/avatars': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
    },
  },
})