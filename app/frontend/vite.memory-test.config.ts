import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.dirname(fileURLToPath(import.meta.url))

export default defineConfig({
  root,
  plugins: [vue()],
  resolve: {
    alias: [
      {
        find: '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/musicservice.js',
        replacement: path.resolve(root, 'src/__memory_test__/musicservice.ts'),
      },
      {
        find: '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/musiclyricswindowservice.js',
        replacement: path.resolve(root, 'src/__memory_test__/musiclyricswindowservice.ts'),
      },
      {
        find: '../services/htmlAudio',
        replacement: path.resolve(root, 'src/__memory_test__/htmlAudio.ts'),
      },
    ],
  },
  server: {
    host: '127.0.0.1',
    port: 8780,
    strictPort: true,
  },
})
