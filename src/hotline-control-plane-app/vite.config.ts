import { defineConfig } from 'vite';

export default defineConfig({
  build: {
    outDir: '../hotline-control-plane/internal/browserapp/dist',
    emptyOutDir: true,
    // The page's policy lets it load files of its own, and none written into
    // the styles.
    assetsInlineLimit: 0,
    rolldownOptions: { input: ['index.html', 'login.html', 'documentation.html'] },
  },
  // The control plane's program answers these addresses with the login's page.
  plugins: [
    {
      name: 'login-page',
      configureServer: (server) => {
        server.middlewares.use((request, _reply, next) => {
          if (/^\/(?:login(?:\/[^?]*)?|invitation|password)(?:\?|$)/.test(request.url ?? ''))
            request.url = '/login.html';
          next();
        });
      },
    },
  ],
  // "npm run dev" shows changes at once, with the API of a control plane that
  // runs beside it, such as the one of "make app-demo".
  server: { proxy: { '/api': 'http://127.0.0.1:8090' } },
});
