import { defineConfig } from 'vite';

export default defineConfig({
  server: {
    proxy: {
      '/admin': 'http://127.0.0.1:18080',
      '/v1': 'http://127.0.0.1:18080',
      '/healthz': 'http://127.0.0.1:18080',
    },
  },
  build: { sourcemap: false },
});
