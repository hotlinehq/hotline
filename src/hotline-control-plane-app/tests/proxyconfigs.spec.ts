import { expect, ownToSource, test, toSource } from './sut.ts';

test('an admin adds a proxy config, and sees what goes where before it does', async ({ hotline }) => {
  const token = await hotline.token('all');
  await hotline.proxyConnects(token, { env: 'prod' });
  await hotline.proxyConnects(token, { env: 'dev' });
  await hotline.as('admin');
  await hotline.follow('Proxy configs');
  await hotline.reads('No proxy configs yet.');
  await hotline.follow('Add a proxy config');
  const { page } = hotline;
  await page.getByLabel('Name', { exact: true }).fill('prod');
  await page.getByLabel('Tag name').fill('env');
  await page.getByLabel('Tag value').fill('prod');
  await hotline.press('Add a certificate');
  await page.getByLabel('Certificate', { exact: true }).last().fill('ours');
  await page.getByLabel('File of the certificate').fill('/etc/hotline/ca.pem');
  await page.getByLabel('File of its key').fill('/etc/hotline/ca-key.pem');
  await page.getByLabel('Calls with https').selectOption('ours');
  await page.getByLabel('Address of the collector').fill('http://127.0.0.1:4322');
  await hotline.press('Add a header, such as a login');
  await page.getByLabel('Header', { exact: true }).fill('Authorization');
  await page.getByLabel('Name of the variable or the file').fill('OTLP_AUTHORIZATION');

  await hotline.press('Review');

  await expect(hotline.row('listeners.apps.connect.cert')).toContainText('ours');
  await expect(hotline.row('exporters[1].otlp.headers.Authorization.env')).toContainText('OTLP_AUTHORIZATION');
  await expect(hotline.row('telemetry.otlp.endpoint')).toContainText('http://127.0.0.1:4322');
  await expect(hotline.row('telemetry.otlp.headers.Authorization.env')).toContainText('OTLP_AUTHORIZATION');
  await hotline.reads('It goes at once to 1 connected proxy.');
  await hotline.press('Send to proxies');
  await hotline.sees('prod');
  await expect(hotline.row('env=prod')).toContainText('Running', { timeout: 15_000 });
  await hotline.follow('Proxy configs');
  await expect(hotline.row('prod')).toContainText('1 of 1 run it');
});

test('a change says what it changes, reaches the proxies, and is undone by going back', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod', { env: 'prod' });
  await hotline.proxyConnects(await hotline.token('all'), { env: 'prod' });
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.page.getByLabel('Address', { exact: true }).fill('tcp://:9090');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText('listeners.apps.addresstcp://:8080tcp://:9090');
  await hotline.press('Edit');
  await expect(hotline.page.getByLabel('Address', { exact: true })).toHaveValue('tcp://:9090');
  await hotline.press('Review');
  await hotline.press('Send to proxies');

  await hotline.sees('prod');
  await hotline.reads(/^2, saved/);
  await expect(hotline.row('env=prod')).toContainText(/2Running/, { timeout: 15_000 });
  await hotline.page.getByRole('button', { name: /The first one/ }).click();
  await hotline.press('Go back to version 1');
  await hotline.sees('Go back to version 1');
  await expect(hotline.rows()).toHaveText('listeners.apps.addresstcp://:9090tcp://:8080');
  await hotline.press('Send to proxies');

  await hotline.reads(/^3, saved/);
  await expect(hotline.row('listeners.apps.address').first()).toContainText('tcp://:8080');
});

test('the form says all that a proxy could not use, and what it cannot read itself', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod', { env: 'prod' });
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  await page.getByText('Other settings', { exact: true }).first().click();
  const other = page.getByLabel('Other settings, as JSON').first();
  await other.fill('{ "sock5": {}');
  await hotline.press('Review');
  await hotline.reads(/The other settings of the listener “apps” are not JSON/);
  await other.fill('{ "sock5": {} }');
  await hotline.press('Review');
  await hotline.press('Send to proxies');
  await expect(page.getByRole('alert')).toContainText('sock5');
  await other.fill('');
  await page.getByLabel('Address', { exact: true }).fill('8080');
  await hotline.press('Add a listener');
  await page.getByLabel('Listener', { exact: true }).last().fill('web');
  await page.getByLabel('Address', { exact: true }).last().fill('8081');
  await hotline.press('Review');
  await hotline.press('Send to proxies');
  await hotline.reads('A proxy could not use this');
  await expect(page.getByRole('alert').getByRole('listitem')).toHaveCount(2);

  await page.getByLabel('Address', { exact: true }).first().fill('tcp://:8080');
  await page.getByLabel('Listener', { exact: true }).last().fill('apps');
  await hotline.press('Review');
  await hotline.reads('Two listeners have the name “apps”.');
  await hotline.press('Remove: Listener apps', 1);
  await hotline.press('Review');
  await hotline.reads('Nothing changes.');
  await hotline.press('Send again');
  await hotline.reads(/^2, saved/);
});

test('settings without a field stay when another one changes', async ({ hotline }) => {
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: {
        apps: { address: 'tcp://:8080', socks5: { cert: 'ours' } },
        web: { address: 'tcp://:8443', connect: { cert: 'ours', passthrough: ['a.example'] } },
      },
      certs: { ours: { cert: '/ca.pem', key: '/ca-key.pem' } },
      exporters: [
        {
          otlp: {
            endpoint: 'http://127.0.0.1:4322',
            compression: 'gzip',
            queueFolder: '/queue',
            queueDisk: '1GiB',
            headers: { A: { file: '/a' } },
          },
        },
      ],
      telemetry: {
        otlp: {
          endpoint: 'http://127.0.0.1:4322',
          headers: { A: { file: '/a' } },
          metricInterval: '30s',
          compression: 'gzip',
        },
        disable: ['go.memory.gc.goal'],
      },
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.page.getByLabel('Size of that folder').fill('2GiB');
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText('exporters[1].otlp.queueDisk1GiB2GiB');
});

test('the proxy sends its own health numbers to the collector ticked, so often, and to one only', async ({
  hotline,
}) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  const ticks = page.getByRole('checkbox', { name: "Also send the proxy's own health numbers here" });
  await expect(ticks).toBeChecked();
  await page.getByLabel('How often').fill('30s');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText('telemetry.otlp.metricIntervalNone30s');

  await hotline.press('Edit');
  await hotline.press('Add a collector');
  await page.getByLabel('Address of the collector').last().fill('http://127.0.0.1:4399');
  await ticks.last().check();
  await expect(ticks.first()).not.toBeChecked();
  await ticks.last().uncheck();
  await hotline.press('Review');
  await hotline.press('Send to proxies');
  await hotline.reads(
    /The telemetry section does not send the proxy's own health numbers to http:\/\/127\.0\.0\.1:4322/,
  );
});

test('a tick sends to the collector as it is, with none of the headers and how often from before', async ({
  hotline,
}) => {
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: 'tcp://:8080' } },
      exporters: [toSource],
      telemetry: { otlp: { ...ownToSource.otlp, headers: { A: { env: 'A' } }, metricInterval: '5m' } },
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const tick = hotline.page.getByRole('checkbox', { name: "Also send the proxy's own health numbers here" });
  await expect(tick).not.toBeChecked();
  await tick.check();
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText(['telemetry.otlp.headers.A.envANone', 'telemetry.otlp.metricInterval5mNone']);
});

test('a config whose header names are the same but for spaces opens, and says so on review', async ({ hotline }) => {
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: 'tcp://:8080' } },
      exporters: [{ otlp: { ...toSource.otlp, headers: { A: { env: 'A' }, 'A ': { env: 'B' } } } }],
      telemetry: ownToSource,
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.press('Review');

  await expect(hotline.page.getByRole('alert')).toContainText('Two headers have the name “A”.');
});

test('what a proxy reads from a variable stays, and nothing is there twice', async ({ hotline }) => {
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: { env: 'ADDRESS' }, connect: { cert: 'ours' } } },
      certs: { ours: { cert: { env: 'CA_FILE' }, key: '/ca-key.pem' } },
      exporters: [{ otlp: { endpoint: { env: 'COLLECTOR' }, queueFolder: '/queue', queueDisk: '1GiB' } }, toSource],
      telemetry: ownToSource,
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.page.getByLabel('Name', { exact: true }).fill('main');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText('nameprodmain');

  await hotline.press('Edit');
  await hotline.page.getByLabel('Address', { exact: true }).fill('tcp://:8080');
  await hotline.press('Review');
  await hotline.reads(/The setting “address” of the listener “apps” is there twice/);
});

test('a proxy that a proxy config is not for any more is not among its proxies', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod', { env: 'prod' });
  await hotline.proxyConnects(await hotline.token('all'), { env: 'prod' });
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await expect(hotline.row('env=prod')).toContainText('Running', { timeout: 15_000 });
  await hotline.press('Change');
  await hotline.page.getByLabel('Tag value').fill('live');
  await hotline.press('Review');
  await hotline.reads(/1 connected proxy will not get it any more/);
  await hotline.press('Send to proxies');

  await expect(hotline.page.locator('.followers')).toContainText('None now.', { timeout: 15_000 });
});

test('nobody saves over a version they have not seen', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.changesProxyConfig('prod', 'production');
  await hotline.page.getByLabel('Name', { exact: true }).fill('main');
  await hotline.press('Review');
  await hotline.press('Send to proxies');

  await hotline.reads(/Somebody saved a newer version of this proxy config/);
  await expect(hotline.page.getByLabel('Name', { exact: true })).toHaveValue('main');
});

test('a proxy that cannot use its config is first, and says why', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod');
  const token = await hotline.token('all');
  await hotline.proxyConnects(token, { app: 'checkout' });
  await hotline.proxyConnects(token, { app: 'billing' }, 'listen tcp :8080: bind: address already in use');
  await hotline.as('viewer');
  await hotline.follow('Proxy configs');
  await expect(hotline.rows()).toContainText('1 of 2 run it, 1 failed');

  await hotline.opensProxyConfig('prod');

  await expect(hotline.page.locator('.followers .list > li').first()).toContainText(
    /app=billing.*Config failed.*already in use/,
  );
  await expect(hotline.page.getByRole('button', { name: 'Change' })).toHaveCount(0);
});

test('keeps a name for each collector, and what the form has no fields for yet', async ({ hotline }) => {
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: 'tcp://:8080' } },
      exporters: [
        {
          name: 'Hotline control plane',
          otlp: { endpoint: 'http://127.0.0.1:4322', queueFolder: '/queue', queueDisk: '1GiB' },
        },
      ],
      telemetry: { otlp: { endpoint: 'http://127.0.0.1:4322' } },
      records: { transform: [{ labels: { 'service.name': 'invoices-proxy' } }] },
      ledger: { batch: { every: '10s' } },
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await expect(hotline.page.getByLabel('Name, for people')).toHaveValue('Hotline control plane');
  await hotline.page.getByLabel('Name, for people').fill('Control plane');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText('exporters[1].nameHotline control planeControl plane');
  await hotline.press('Send to proxies');
  await hotline.reads(/^2, saved/);
  await hotline.reads('invoices-proxy');
  await hotline.press('Change');
  await hotline.press('Review');
  await hotline.reads('Nothing changes.');
});

test('fits the screen, with its form', async ({ hotline }) => {
  const long = `a${'long'.repeat(20)}name`;
  await hotline.hasProxyConfig(long, { [long]: 'value'.repeat(30) });
  await hotline.as('admin');
  const tooWide = (): Promise<number> =>
    hotline.page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  await hotline.opensProxyConfig(long);
  expect(await tooWide()).toBeLessThanOrEqual(0);

  await hotline.press('Change');
  await hotline.press('Add a certificate');
  await hotline.press('Add a header, such as a login');

  expect(await tooWide()).toBeLessThanOrEqual(0);
});
