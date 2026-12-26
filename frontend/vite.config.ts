import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

const target = 'http://127.0.0.1:8080'
const proxy = {
  '/api/': { target, rewrite: (path: string) => path.slice(4) },
  '/static/': { target },
}
export default defineConfig({
  plugins: [vue()],
  server: { proxy, host: '127.0.0.1', port: 5173, strictPort: true },
  preview: { proxy, host: '127.0.0.1' },
})
