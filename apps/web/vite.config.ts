import react from '@vitejs/plugin-react';
import { existsSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vitest/config';

// Optional modules: compiled in when this checkout has them (the commercial
// edition), otherwise an empty list. Keep in step with "paths" in tsconfig.json.
const commercial = fileURLToPath(new URL('./src/commercial/index.ts', import.meta.url));
const appModules = existsSync(commercial) ? commercial : fileURLToPath(new URL('./src/ext/none.ts', import.meta.url));

// Override with DEV_API_TARGET when port 8080 is taken on the dev machine.
const target = process.env.DEV_API_TARGET ?? 'http://localhost:8080';

export default defineConfig({
  plugins: [react() as never],
  resolve: { alias: { '@app-modules': appModules } },
  server: {
    port: 5173,
    proxy: {
      '/api': { target, changeOrigin: false },
      '/ws': { target, ws: true, changeOrigin: false },
      '/hooks': { target, changeOrigin: false },
      '/files': { target, changeOrigin: false },
      // MCP service and its OAuth endpoints; /connect/authorize stays in the app
      '/mcp': { target, changeOrigin: false },
      '/oauth': { target, changeOrigin: false },
      '/.well-known/oauth-': { target, changeOrigin: false },
    },
  },
  build: { outDir: 'dist', sourcemap: false },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./test/setup.ts'],
    css: false,
  },
});
