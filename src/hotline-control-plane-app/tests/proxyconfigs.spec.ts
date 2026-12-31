import { expect, ownToSource, test, toSource } from './sut.ts';

test('an admin adds a proxy config, and sees what goes where before it does', async ({ hotline }) => {
  const token = await hotline.token('all');
  await hotline.proxyConnects(token, { env: 'prod' });
  await hotline.proxyConnects(token, { env: 'dev' });
  await hotline.hasOtelStorage('Control plane');
  await hotline.hasCertificate('ours');
  await hotline.as('admin');
  await hotline.follow('Proxy configs');
  await hotline.reads('No proxy configs yet.');
  await hotline.follow('Add a proxy config');
  const { page } = hotline;
  await page.getByLabel('Name', { exact: true }).fill('prod');
  await page.getByLabel('Tag name').fill('env');
  await page.getByLabel('Tag value').fill('prod');
  await page.getByLabel('Calls with https').selectOption({ label: 'Read with “ours”' });
  await page.getByRole('checkbox', { name: /Control plane/ }).check();
  await page.getByLabel("The proxy's own health numbers go to").selectOption({ label: 'Control plane' });

  await hotline.press('Review');

  await expect(hotline.row('listeners › apps › connect › cert')).toContainText('ours');
  await expect(hotline.row('certificates › ours › cert')).toContainText('/etc/hotline/ca.pem');
  await expect(hotline.row('otelStorages › Control plane › endpoint')).toContainText('http://127.0.0.1:4322');
  await expect(hotline.row('telemetry › OTel storage')).toContainText('Control plane');
  await hotline.reads('It goes at once to 1 connected proxy.');
  await hotline.press('Send to proxies');
  await hotline.sees('prod');
  await expect(hotline.rollout()).toContainText('1On version 1', { timeout: 15_000 });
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
  await expect(hotline.rows()).toHaveText('listeners › apps › addresstcp://:8080tcp://:9090');
  await hotline.press('Edit');
  await expect(hotline.page.getByLabel('Address', { exact: true })).toHaveValue('tcp://:9090');
  await hotline.press('Review');
  await hotline.press('Send to proxies');

  await hotline.sees('prod');
  await hotline.reads(/^2, saved/);
  await expect(hotline.rollout()).toContainText('1On version 2', { timeout: 15_000 });
  await hotline.page.getByRole('button', { name: /The first one/ }).click();
  await hotline.press('Go back to version 1');
  await hotline.sees('Go back to version 1');
  await expect(hotline.rows()).toHaveText('listeners › apps › addresstcp://:9090tcp://:8080');
  await hotline.press('Send to proxies');

  await hotline.reads(/^3, saved/);
  await hotline.page.getByRole('button', { name: /1. Ingresses/ }).click();
  await expect(hotline.page.getByLabel('1. Ingresses')).toContainText('tcp://:8080');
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

  await expect(hotline.rows()).toHaveText('exporters › 127.0.0.1:4322 › otlp › queueDisk1GiB2GiB');
});

test('the proxy sends its own health numbers to the OTel storage ticked, so often, and to one only', async ({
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
  await expect(hotline.rows()).toHaveText('telemetry › otlp › metricIntervalNone30s');

  await hotline.press('Edit');
  await hotline.press('Add one here');
  await page.getByLabel('Address of the OTel storage').last().fill('http://127.0.0.1:4399');
  await ticks.last().check();
  await expect(ticks.first()).not.toBeChecked();
  await ticks.last().uncheck();
  await hotline.press('Review');
  await hotline.press('Send to proxies');
  await hotline.reads(
    /The telemetry section does not send the proxy's own health numbers to http:\/\/127\.0\.0\.1:4322/,
  );
});

test('a tick sends to the OTel storage as it is, with none of the headers and how often from before', async ({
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

  await expect(hotline.rows()).toHaveText([
    'telemetry › otlp › headers › A › envANone',
    'telemetry › otlp › metricInterval5mNone',
  ]);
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
  await expect(hotline.rollout()).toContainText('1On version 1', { timeout: 15_000 });
  await hotline.press('Change');
  await hotline.page.getByLabel('Tag value').fill('live');
  await hotline.press('Review');
  await hotline.reads(/1 connected proxy will not get it any more/);
  await hotline.press('Send to proxies');

  await expect(hotline.rollout()).toContainText('0On version 2', { timeout: 15_000 });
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

  await expect(hotline.rollout()).toContainText('1 proxy could not use version 1, for 1 reason.');
  await expect(hotline.page.getByLabel('Why they could not use it')).toContainText(
    '1 proxy: listen tcp :8080: bind: address already in use',
  );
  await expect(hotline.page.getByRole('button', { name: 'Change' })).toHaveCount(0);
});

test('a change to a shared OTel storage goes at once into each proxy config that uses it', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('OTel storage');
  await hotline.sees('OTel storage');
  await hotline.reads('No OTel storage yet.');
  const { page } = hotline;
  await expect(page.getByRole('link', { name: 'Add a certificate' })).toHaveCount(0);
  await hotline.follow('Add an OTel storage');
  await hotline.sees('Add an OTel storage');
  await page.getByLabel('Name', { exact: true }).fill('Control plane');
  await page.getByLabel('Address of the OTel storage').fill('http://127.0.0.1:4322');
  await hotline.press('Save');
  await expect(hotline.row('Control plane')).toContainText('http://127.0.0.1:4322');
  await hotline.follow('Proxy configs');
  await hotline.follow('Add a proxy config');
  await hotline.reads(/OTel storages, such as OpenTelemetry collectors\./);
  await page.getByLabel('Name', { exact: true }).fill('prod');
  await page.getByRole('checkbox', { name: /Control plane/ }).check();
  await page.getByLabel("The proxy's own health numbers go to").selectOption({ label: 'Control plane' });
  await hotline.press('Review');
  await hotline.press('Send to proxies');
  await hotline.sees('prod');

  await hotline.follow('OTel storage');
  await hotline.opens('Control plane');
  await hotline.sees('Change Control plane');
  await page.getByLabel('Address of the OTel storage').fill('http://127.0.0.1:4323');
  await hotline.press('Save');
  await expect(page.getByRole('alert')).toContainText('Proxy config “prod”: no otlp exporter sends');
  await page.getByLabel('Address of the OTel storage').fill('http://127.0.0.1:4322');
  await page.getByLabel('Size of that folder').fill('2GiB');
  await hotline.press('Save');
  await hotline.sees('OTel storage');
  await expect(hotline.row('Control plane')).toContainText('http://127.0.0.1:4322');
  await hotline.opensProxyConfig('prod');

  await hotline.reads(/^2, saved/);
  await page.getByText('As the config file').click();
  await expect(page.locator('.file')).toContainText('2GiB');
});

test('a clone is for other tags, never the same as one there is', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod', { env: 'prod' });
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Clone');
  const { page } = hotline;
  const clone = page.getByRole('button', { name: 'Clone', exact: true }).last();
  await expect(clone).toBeDisabled();
  await page.getByLabel('Name', { exact: true }).fill('staging');
  await page.getByLabel('Tag value').fill('staging');
  await clone.click();

  await hotline.sees('staging');
  await expect(page.getByText('env=staging')).toBeVisible();
});

test('fits the screen, with its form', async ({ hotline }) => {
  const long = `a${'long'.repeat(20)}name`;
  await hotline.hasProxyConfig(long, { [long]: 'value'.repeat(30) });
  await hotline.as('admin');
  const tooWide = (): Promise<number> =>
    hotline.page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  await hotline.opensProxyConfig(long);
  expect(await tooWide()).toBeLessThanOrEqual(0);

  await hotline.page.getByRole('button', { name: /4. Records go to/ }).click();
  await hotline.page.getByText('As the config file').click();
  expect(await tooWide()).toBeLessThanOrEqual(0);

  await hotline.press('Change');
  await hotline.press('Add a header, such as a login');

  expect(await tooWide()).toBeLessThanOrEqual(0);
});

test('a shared certificate is added once, and stays while a proxy config uses it', async ({ hotline }) => {
  await hotline.hasOtelStorage('Control plane');
  await hotline.as('admin');
  await hotline.follow('Certificates');
  await hotline.sees('Certificates');
  const { page } = hotline;
  await expect(page.getByRole('link', { name: 'Add an OTel storage' })).toHaveCount(0);
  await hotline.follow('Add a certificate');
  await hotline.sees('Add a certificate');
  const form = page.getByRole('form', { name: 'Certificate' });
  await form.getByLabel('Name', { exact: true }).fill('ours');
  await form.getByLabel('File of the certificate').fill('/etc/hotline/ca.pem');
  await form.getByLabel('File of its key').fill('/etc/hotline/ca-key.pem');
  await hotline.press('Save');
  await hotline.reads('/etc/hotline/ca.pem');
  await hotline.follow('Proxy configs');
  await hotline.follow('Add a proxy config');
  await page.getByLabel('Name', { exact: true }).fill('prod');
  await page.getByLabel('Calls with https').selectOption({ label: 'Read with “ours”' });
  await page.getByRole('checkbox', { name: /Control plane/ }).check();
  await page.getByLabel("The proxy's own health numbers go to").selectOption({ label: 'Control plane' });
  await hotline.press('Review');
  await hotline.press('Send to proxies');
  await hotline.sees('prod');
  await expect(page.getByLabel('Certificates')).toContainText('ours');

  await page.getByLabel('Pages').getByRole('link', { name: 'Certificates' }).click();
  await hotline.opens('ours');
  await hotline.press('Remove ours');
  await hotline.press('Remove the certificate');

  await expect(page.getByRole('alert')).toContainText('A proxy config uses it');
  await page.getByLabel('Pages').getByRole('link', { name: 'Certificates' }).click();
  await expect(hotline.row('ours')).toContainText('/etc/hotline/ca.pem');
});

test('a draft stays in the browser over a reload, until it is sent or thrown away', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  await page.getByLabel('Address', { exact: true }).fill('tcp://:9090');
  await page.reload();
  await hotline.press('Change');

  await hotline.reads(/Your draft from .* is back/);
  await expect(page.getByLabel('Address', { exact: true })).toHaveValue('tcp://:9090');
  await page.getByLabel('Address', { exact: true }).fill('tcp://:9099');
  await page.getByLabel('Address', { exact: true }).fill('tcp://:9090');
  await page.reload();
  await hotline.press('Change');
  await expect(page.getByLabel('Address', { exact: true })).toHaveValue('tcp://:9090');
  await hotline.press('Throw the draft away');
  await expect(page.getByLabel('Address', { exact: true })).toHaveValue('tcp://:8080');
  await page.getByLabel('Address', { exact: true }).fill('tcp://:9091');
  await hotline.press('Review');
  await hotline.press('Send to proxies');
  await hotline.reads(/^2, saved/);
  await hotline.press('Change');

  await expect(page.getByLabel('Address', { exact: true })).toHaveValue('tcp://:9091');
  await expect(page.getByText(/Your draft from/)).toHaveCount(0);
});

test('a draft says when a newer version was saved since it was started', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.page.getByLabel('Address', { exact: true }).fill('tcp://:9090');
  await hotline.changesProxyConfig('prod', 'production');
  await hotline.page.reload();
  await hotline.press('Change');

  await hotline.reads(/It was started on version 1, and version 2 was saved since/);
  await hotline.page.reload();
  await hotline.press('Change');
  await hotline.reads(/It was started on version 1, and version 2 was saved since/);
});

test('a draft of an older build of the app is not used, and going back to a version keeps a draft', async ({
  hotline,
}) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  await page.getByLabel('Address', { exact: true }).fill('tcp://:9090');
  await page.evaluate(() => {
    for (const key of Object.keys(window.localStorage).filter((each) =>
      each.startsWith('hotline.proxy-config-draft.'),
    )) {
      const draft = window.localStorage.getItem(key) ?? '{}';
      window.localStorage.setItem(key, draft.replace('"shape":2', '"shape":1'));
    }
  });
  await page.reload();
  await hotline.press('Change');
  await expect(page.getByLabel('Address', { exact: true })).toHaveValue('tcp://:8080');
  await expect(page.getByText(/Your draft from/)).toHaveCount(0);

  await page.getByLabel('Address', { exact: true }).fill('tcp://:9092');
  await hotline.press('Review');
  await hotline.press('Send to proxies');
  await hotline.reads(/^2, saved/);
  await hotline.press('Change');
  await page.getByLabel('Address', { exact: true }).fill('tcp://:9093');
  await hotline.press('Close');
  await hotline.page.getByRole('button', { name: /The first one/ }).click();
  await hotline.press('Go back to version 1');
  await hotline.press('Send to proxies');
  await hotline.reads(/^3, saved/);
  await hotline.press('Change');
  await hotline.reads(/Your draft from .* is back/);
  await expect(page.getByLabel('Address', { exact: true })).toHaveValue('tcp://:9093');
});

test('an OTel storage is not saved over a version that another admin saved while it was open', async ({ hotline }) => {
  const id = await hotline.hasOtelStorage('Control plane');
  await hotline.page.clock.install();
  await hotline.as('admin');
  await hotline.follow('OTel storage');
  await hotline.opens('Control plane');
  await hotline.sees('Change Control plane');
  await hotline.changesOtelStorage(id, 'Source');
  // The page asks again and gets the newer version; the form keeps the one it opened on.
  const asked = hotline.page.waitForResponse((response) => response.url().endsWith(`/api/v1/otel-storages/${id}`));
  await hotline.page.clock.fastForward(3_601_000);
  await asked;
  await hotline.page.getByLabel('Name', { exact: true }).fill('Ours');
  await hotline.press('Save');

  await expect(hotline.page.getByRole('alert')).toContainText(/newer|meantime|version/);
});

test('a certificate is not saved over a version that another admin saved while it was open', async ({ hotline }) => {
  const id = await hotline.hasCertificate('ours');
  await hotline.page.clock.install();
  await hotline.as('admin');
  await hotline.follow('Certificates');
  await hotline.opens('ours');
  await hotline.sees('Change ours');
  await hotline.changesCertificate(id, 'theirs');
  const asked = hotline.page.waitForResponse((response) => response.url().endsWith(`/api/v1/certificates/${id}`));
  await hotline.page.clock.fastForward(3_601_000);
  await asked;
  await hotline.page.getByLabel('Name', { exact: true }).fill('mine');
  await hotline.press('Save');

  await expect(hotline.page.getByRole('alert')).toContainText(/newer|meantime|version/);
});

test('a new address of an exporter is one change, told by the new address', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.page.getByLabel('Address of the OTel storage').fill('http://127.0.0.1:4399');
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText([
    'exporters › 127.0.0.1:4399 › otlp › endpointhttp://127.0.0.1:4322http://127.0.0.1:4399',
    'telemetry › otlp › endpointhttp://127.0.0.1:4322http://127.0.0.1:4399',
  ]);
});

test('each new OTel storage gets a folder for its records of its own', async ({ hotline }) => {
  await hotline.hasOtelStorage('Control plane');
  await hotline.as('admin');
  await hotline.follow('OTel storage');
  await hotline.follow('Add an OTel storage');

  await expect(hotline.page.getByLabel('Folder for records that wait')).toHaveValue(
    '/var/lib/hotline/queue/otel-storage-2',
  );
});

test('a certificate is changed on a page of its own, and a viewer sees the shared ones without changing them', async ({
  hotline,
}) => {
  await hotline.hasCertificate('ours');
  await hotline.hasOtelStorage('Control plane');
  await hotline.as('admin');
  await hotline.follow('Certificates');
  await hotline.opens('ours');
  await hotline.sees('Change ours');
  await hotline.page.getByLabel('File of the certificate').fill('/etc/hotline/new.pem');
  await hotline.press('Save');
  await hotline.sees('Certificates');
  await expect(hotline.row('ours')).toContainText('/etc/hotline/new.pem');
  await hotline.leaves();

  await hotline.as('viewer');
  await hotline.follow('Certificates');
  await expect(hotline.row('ours')).toContainText('/etc/hotline/ca-key.pem');
  await expect(hotline.page.getByRole('link', { name: 'Add a certificate' })).toHaveCount(0);
  await expect(hotline.page.getByRole('link', { name: 'ours' })).toHaveCount(0);
  await hotline.follow('OTel storage');
  await expect(hotline.row('Control plane')).toContainText('http://127.0.0.1:4322');
  await expect(hotline.page.getByRole('button', { name: 'Remove Control plane' })).toHaveCount(0);
});

test('the config page names the places of settings without numbers, and its file keeps one line for each', async ({
  hotline,
}) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');

  await expect(hotline.page.getByRole('button', { name: /4. Records go to/ })).toContainText(
    '127.0.0.1:4322, written here',
  );
  await hotline.page.getByRole('button', { name: /4. Records go to/ }).click();
  await expect(hotline.row(`exporters › 127.0.0.1:4322 › otlp › endpoint`)).toContainText('http://127.0.0.1:4322');
  await expect(hotline.page.getByRole('main')).not.toContainText(/\[\d+\]/);

  await hotline.page.getByText('As the config file').click();
  const file = hotline.page.locator('.file');
  await expect(file).toContainText(/# 1\. Ingresses[\s\S]*# 2\. Checks[\s\S]*# 4\. Records go to/);
  // Each name in the file has room for its text, so it never lies over its value.
  const squeezed = await file
    .locator('.key')
    .evaluateAll((all) => all.filter((key) => key.scrollWidth > key.getBoundingClientRect().width + 1).length);
  expect(squeezed).toBe(0);
});
