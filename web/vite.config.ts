import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// 开发期前端跑在 5173，API 代理到 Go 服务端（默认 8099；换端口直接改这里）。
const API_TARGET = 'http://localhost:8099'

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: API_TARGET,
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
})
