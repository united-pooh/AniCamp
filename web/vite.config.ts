import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// 开发期前端跑在 5173，API 代理到 Go 服务端（默认 8099；换端口直接改这里）。
const API_TARGET = 'http://localhost:8099'

export default defineConfig({
  plugins: [react()],
  // jassub 的 Worker 里有动态 import，要按 ES 模块打包；它按自己文件的位置找 wasm，开发时不能预打包
  worker: { format: 'es' },
  optimizeDeps: { exclude: ['jassub'] },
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
