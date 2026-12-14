import { defineConfig } from 'vite';

const backend = 'http://127.0.0.1:18080';

export default defineConfig({
  server: {
    proxy: {
      '/auth': backend,
      '/admin': backend,
      '/v1': backend,
      '/healthz': backend,
    },
  },
  build: { sourcemap: false },
});
