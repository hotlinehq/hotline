import { defineConfig, devices } from '@playwright/test';

const address = '127.0.0.1:8091';

// The tests use the built app in a real browser, over the control plane with
// everything in memory. "npm run build" goes first.
export default defineConfig({
  testDir: 'tests',
  fullyParallel: true,
  forbidOnly: true,
  // The pretend login service has a certificate of its own making.
  use: { baseURL: `http://${address}`, ignoreHTTPSErrors: true },
  projects: [
    { name: 'computer', use: { ...devices['Desktop Chrome'] } },
    {
      name: 'phone',
      use: { ...devices['Pixel 7'] },
      testMatch: [
        'apikeys.spec.ts',
        'integrations.spec.ts',
        'loginservice.spec.ts',
        'observabilitysource.spec.ts',
        'proxies.spec.ts',
        'specs.spec.ts',
        'specchanges.spec.ts',
        'specdocs.spec.ts',
        'tables.spec.ts',
        'users.spec.ts',
      ],
    },
  ],
  webServer: {
    command: `go run ../hotline-control-plane/testdata/demo --address ${address} --opamp-address 127.0.0.1:4321 --otlp-address 127.0.0.1:4322 --pretend-google`,
    url: `http://${address}/livez`,
    timeout: 180_000,
  },
});
