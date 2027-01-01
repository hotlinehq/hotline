import { expect, ownToSource, test, toSource } from './sut.ts';

test('an admin adds a proxy config, and sees what goes where before it does', async ({ hotline }) => {
  const token = await hotline.token('all');
  await hotline.proxyConnects(token, { env: 'prod' });
  await hotline.proxyConnects(token, { env: 'dev' });
  await hotline.hasCertificate('ours');
  await hotline.as('admin');
  await hotline.follow('Proxy configs');
  await hotline.reads('No proxy configs yet.');
  await hotline.follow('Add a proxy config');
  const { page } = hotline;
  await page.getByLabel('Name', { exact: true }).fill('prod');
  await page.getByLabel('Tag name').fill('env');
  await page.getByLabel('Tag value').fill('prod');
  await page.getByLabel('Certificate for signing', { exact: true }).selectOption({ label: 'ours' });
  await hotline.reads('Nowhere yet: add the collector of the observability source.');
  await hotline.addsCollector('http://127.0.0.1:4322');

  await hotline.press('Review');

  await expect(hotline.row('listeners › tunnels › connect › cert')).toContainText('ours');
  await expect(hotline.row('certificates › ours › cert')).toContainText('/etc/hotline/ca.pem');
  await expect(hotline.row('exporters › 127.0.0.1:4322 › otlp › endpoint')).toContainText('http://127.0.0.1:4322');
  await expect(hotline.row('telemetry › otlp › endpoint')).toContainText('http://127.0.0.1:4322');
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

test('the form says all that a proxy could not use', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod', { env: 'prod' });
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  await page.getByLabel('Address', { exact: true }).fill('8080');
  await page.getByRole('button', { name: 'Add an ingress' }).click();
  await page.getByRole('button', { name: /^Plain calls/ }).click();
  await page.getByLabel('Address', { exact: true }).last().fill('8081');
  await hotline.press('Review');
  await hotline.press('Send to proxies');
  await hotline.reads('A proxy could not use this');
  await expect(page.getByRole('alert').getByRole('listitem')).toHaveCount(2);

  await page.getByLabel('Address', { exact: true }).first().fill('tcp://:8080');
  await hotline.press('Remove: Plain calls at 8081');
  await hotline.press('Review');
  await hotline.reads('Nothing changes.');
  await hotline.press('Send again');
  await hotline.reads(/^2, saved/);
});

test('every kind of ingress has its own card, with the fields of its kind', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod');
  await hotline.hasCertificate('ours');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  await page.getByRole('button', { name: 'Add an ingress' }).click();
  await expect(page.locator('.menu.kinds button')).toHaveText([
    /^Plain calls/,
    /^Calls with https/,
    /^Tunnels/,
    /^Sent by a firewall/,
    /^The Mac capture app/,
    /^SOCKS5/,
  ]);
  await page.getByRole('button', { name: /^Sent by a firewall/ }).click();
  const card = page.getByRole('group', { name: 'Sent by a firewall at :15001' });
  await card.getByLabel('Certificate for signing', { exact: true }).selectOption({ label: 'ours' });
  await card.getByText('More settings').click();
  await card.getByLabel('Sites relayed untouched', { exact: true }).fill('*.bank.example');
  await card.getByLabel('Sites relayed untouched', { exact: true }).press('Enter');
  await expect(card.getByText('More settings, 1 set')).toBeVisible();
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText([
    'listeners › firewall › addressNonetcp://:15001',
    /^listeners › firewall › transparent › certNone/,
    'listeners › firewall › transparent › passthrough › *.bank.exampleNone*.bank.example',
    'certificates › ours › certNone/etc/hotline/ca.pem',
    'certificates › ours › keyNone/etc/hotline/ca-key.pem',
  ]);
  await hotline.press('Edit');
  await card.getByRole('checkbox', { name: 'Read nothing, only relay the bytes' }).check();
  await expect(card.getByLabel('Certificate for signing', { exact: true })).toHaveCount(0);
  await expect(card.getByLabel('Sites relayed untouched', { exact: true })).toHaveCount(0);
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText([
    'listeners › firewall › addressNonetcp://:15001',
    'listeners › firewall › protocolNonetcp',
    'listeners › firewall › transparentNoneon',
  ]);
});

test('no field of the form is a box for JSON', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Proxy configs');
  await hotline.follow('Add a proxy config');
  await hotline.addsCollector('http://127.0.0.1:4322');
  await hotline.page.locator('form details').evaluateAll((all) => {
    for (const each of all) if (each instanceof HTMLDetailsElement) each.open = true;
  });

  await expect(hotline.page.locator('form textarea')).toHaveCount(0);
  await expect(hotline.page.getByRole('main')).not.toContainText(/JSON|Other settings/);
});

test('a config saved with many settings opens with each in its field, and changes only what is changed', async ({
  hotline,
}) => {
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: {
        apps: { address: 'tcp://:8080', socks5: { cert: 'ours' } },
        web: { address: 'tcp://:8443', connect: { cert: 'ours', passthrough: ['a.example'] } },
      },
      certs: { ours: { cert: { file: '/ca.pem' }, key: { file: '/ca-key.pem' } } },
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
  const { page } = hotline;
  await expect(page.getByRole('group', { name: 'Tunnels at :8443' }).getByText('More settings, 1 set')).toBeVisible();
  await page.getByText('More settings, 1 set').first().click();
  await expect(page.getByText('a.example', { exact: true })).toBeVisible();
  await expect(page.getByLabel('Header', { exact: true })).toHaveValue('A');
  await expect(page.getByLabel('Health numbers every', { exact: true })).toHaveValue('30');
  await page
    .getByText(/^More settings, \d set/)
    .last()
    .click();
  await expect(page.getByText('1 not sent.')).toBeVisible();
  await page.getByLabel('Size of that folder', { exact: true }).fill('2');
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText('exporters › 127.0.0.1:4322 › otlp › queueDisk1GiB2GiB');
});

test('the proxy sends its own health numbers to the collector ticked, so often, and to one only', async ({
  hotline,
}) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  const ticks = page.getByRole('radio', { name: "Also gets the proxy's own health numbers" });
  await expect(ticks).toBeChecked();
  await page.getByLabel('Health numbers every: unit').selectOption('seconds');
  await page.getByLabel('Health numbers every', { exact: true }).fill('30');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText('telemetry › otlp › metricIntervalNone30s');

  await hotline.press('Edit');
  await hotline.press('Add a collector');
  await page.getByLabel('Address of the collector', { exact: true }).last().fill('http://127.0.0.1:4399');
  await ticks.last().check();
  await expect(ticks.first()).not.toBeChecked();
  await hotline.press('Review');
  await hotline.press('Send to proxies');
  await hotline.reads(
    /The telemetry section does not send the proxy's own health numbers to http:\/\/127\.0\.0\.1:4322/,
  );
});

test('a tick sends to the collector as it is, with none of the headers from before', async ({ hotline }) => {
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
  const tick = hotline.page.getByRole('radio', { name: "Also gets the proxy's own health numbers" });
  await expect(tick).not.toBeChecked();
  await hotline.reads(/go to 127\.0\.0\.1:4322 with other connection settings than its collector here/);
  await tick.check();
  await expect(hotline.page.getByLabel('Health numbers every', { exact: true })).toHaveValue('5');
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText('telemetry › otlp › headers › Avariable ANone');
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

test('what a proxy reads on its machine shows as such, and can be typed here again', async ({ hotline }) => {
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
  const { page } = hotline;
  await expect(page.getByRole('group', { name: 'Tunnels at the address in the variable ADDRESS' })).toBeVisible();
  await expect(page.getByLabel('Address: name of the variable')).toHaveValue('ADDRESS');
  await expect(page.getByLabel('Address of the collector: name of the variable')).toHaveValue('COLLECTOR');
  await page.getByText('Certificates written in this config (1)').click();
  await expect(page.getByLabel('File of the certificate: name of the variable')).toHaveValue('CA_FILE');
  await page.getByLabel('Name', { exact: true }).first().fill('main');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText('nameprodmain');

  await hotline.press('Edit');
  await page.getByRole('button', { name: /^Value source for Address, now: Read from a variable/ }).click();
  await page.getByRole('menuitemradio', { name: 'Type the value here' }).click();
  await page.getByLabel('Address', { exact: true }).fill('tcp://:8080');
  await page.getByRole('button', { name: /^Value source for File of its key, now: Type/ }).click();
  await page.getByRole('menuitemradio', { name: /Read from a file/ }).click();
  await page.getByLabel('File of its key: path of the file').fill('/etc/hotline/key-path');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText([
    'nameprodmain',
    'listeners › apps › addressvariable ADDRESStcp://:8080',
    'certs › ours › key/ca-key.pemfile /etc/hotline/key-path',
  ]);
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

test('a shared certificate is added once, and stays while a proxy config uses it', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Certificates');
  await hotline.sees('Certificates');
  const { page } = hotline;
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
  await page.getByLabel('Certificate for signing', { exact: true }).selectOption({ label: 'ours' });
  await hotline.addsCollector('http://127.0.0.1:4322');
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
      window.localStorage.setItem(key, draft.replace('"shape":3', '"shape":2'));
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

test('removing the first of two collectors shows that one removed', async ({ hotline }) => {
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: 'tcp://:8080' } },
      exporters: [
        { otlp: { endpoint: 'http://127.0.0.1:4399', queueFolder: '/var/lib/hotline/a', queueDisk: '1GiB' } },
        toSource,
      ],
      telemetry: ownToSource,
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.press('Remove: 127.0.0.1:4399');
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText([
    'exporters › 127.0.0.1:4399 › otlp › endpointhttp://127.0.0.1:4399None',
    'exporters › 127.0.0.1:4399 › otlp › queueDisk1GiBNone',
    'exporters › 127.0.0.1:4399 › otlp › queueFolder/var/lib/hotline/aNone',
  ]);
});

test('a new address of a collector is one change, told by the new address', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.page.getByLabel('Address of the collector', { exact: true }).fill('http://127.0.0.1:4399');
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText([
    'exporters › 127.0.0.1:4399 › otlp › endpointhttp://127.0.0.1:4322http://127.0.0.1:4399',
    'telemetry › otlp › endpointhttp://127.0.0.1:4322http://127.0.0.1:4399',
  ]);
});

test('a certificate is changed on a page of its own, and a viewer sees the shared ones without changing them', async ({
  hotline,
}) => {
  await hotline.hasCertificate('ours');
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
});

test('the config page names the places of settings without numbers, and its file keeps one line for each', async ({
  hotline,
}) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');

  await expect(hotline.page.getByRole('button', { name: /4. Records go to/ })).toContainText('127.0.0.1:4322');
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

test('the rare settings of each stage have fields of their kind, under More settings', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  await page.getByRole('group', { name: '2. Checks' }).getByText('More settings').click();
  await page.getByLabel('Memory for calls waiting to be checked', { exact: true }).fill('128');
  await hotline.press('Add a label');
  await page.getByLabel('Label', { exact: true }).fill('service.name');
  await page.getByLabel('Its value', { exact: true }).fill('invoices-proxy');
  await page.getByLabel('A batch closes every: unit').selectOption('minutes');
  await page.getByLabel('A batch closes every', { exact: true }).fill('2');
  const collector = page.getByRole('group', { name: '127.0.0.1:4322' });
  await collector.getByText('More settings').click();
  await collector.getByRole('checkbox', { name: 'Traces' }).uncheck();
  await collector.getByLabel('Compression', { exact: true }).selectOption('None');
  await collector.getByLabel('Records waiting in memory', { exact: true }).fill('500');
  await collector.getByLabel('Metrics count', { exact: true }).selectOption('Since the last send');
  await collector.getByText('All are sent.').click();
  await collector.getByRole('checkbox', { name: 'go.goroutine.count' }).check();
  await expect(collector.getByText('More settings, 5 set')).toBeVisible();
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText([
    'records › transform › labels › labels › service.nameNoneinvoices-proxy',
    'ledger › batch › everyNone2m',
    'exporters › 127.0.0.1:4322 › otlp › compressionNonenone',
    'exporters › 127.0.0.1:4322 › otlp › queueSizeNone500',
    'exporters › 127.0.0.1:4322 › otlp › signals › logsNonelogs',
    'exporters › 127.0.0.1:4322 › otlp › signals › metricsNonemetrics',
    'exporters › 127.0.0.1:4322 › otlp › temporalityNonedelta',
    'telemetry › disable › go.goroutine.countNonego.goroutine.count',
    'telemetry › otlp › compressionNonenone',
    'specChecks › queueMemoryNone128MiB',
  ]);
});

test('a saved config opens and reviews with nothing changed, whatever way it was written', async ({ hotline }) => {
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: 'tcp://:8443', cert: 'ours', connect: {}, tls: { mode: 'sign' } } },
      certs: { ours: { cert: { file: '/ca.pem' }, key: { file: '/ca-key.pem' } } },
      exporters: [{ otlp: { ...toSource.otlp, h2c: true, headers: {} } }],
      telemetry: { otlp: { endpoint: 'http://127.0.0.1:4322', h2c: true, compression: 'none' } },
      records: { transform: [{ labels: { a: '1' } }, { labels: { b: '2' } }] },
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  await expect(page.getByLabel('Certificate for every part', { exact: true })).toHaveValue('ours');
  await expect(page.getByRole('radio', { name: "Also gets the proxy's own health numbers" })).not.toBeChecked();
  await page
    .getByText(/^More settings, \d set/)
    .last()
    .click();
  await expect(page.getByRole('checkbox', { name: 'HTTP/2 without TLS' })).toBeChecked();
  await hotline.press('Review');

  await hotline.reads('Nothing changes.');
});

test('a value typed before comes back after it was read on the machine, also after a review', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  const source = page.getByRole('button', { name: /^Value source for Address,/ });
  await source.click();
  await page.getByRole('menuitemradio', { name: /Read from a variable/ }).click();
  await expect(source).toBeFocused();
  await page.getByLabel('Address: name of the variable').fill('ADDRESS');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText('listeners › apps › addresstcp://:8080variable ADDRESS');
  await hotline.press('Edit');
  await source.click();
  await page.getByRole('menuitemradio', { name: 'Type the value here' }).click();
  await expect(page.getByLabel('Address', { exact: true })).toHaveValue('tcp://:8080');
  await source.click();
  await page.keyboard.press('Escape');
  await expect(source).toBeFocused();
  await expect(page.getByRole('menu')).toHaveCount(0);
});

test('the last kind of record sent cannot be unticked, and read nothing keeps the integration', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('pay', 'openapi: 3.2.0\ninfo: { title: Pay, version: "1" }\npaths: {}\n');
  await hotline.hasApi('pay-live', 'pay', 'pay.example');
  const shop = await hotline.hasIntegration('Shop', 'pay-live');
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: {
        apps: { address: 'tcp://:8080' },
        firewall: {
          address: 'tcp://:15001',
          transparent: { cert: 'ours', integration: shop, passthrough: ['a.example'] },
        },
      },
      certs: { ours: { cert: { file: '/ca.pem' }, key: { file: '/ca-key.pem' } } },
      exporters: [toSource],
      telemetry: ownToSource,
    },
  );
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  const collector = page.getByRole('group', { name: '127.0.0.1:4322' });
  await collector.getByText('More settings').click();
  await collector.getByRole('checkbox', { name: 'Records' }).uncheck();
  await collector.getByRole('checkbox', { name: 'Traces' }).uncheck();
  await expect(collector.getByRole('checkbox', { name: 'Metrics' })).toBeDisabled();
  const firewall = page.getByRole('group', { name: 'Sent by a firewall at :15001' });
  await firewall.getByText(/^More settings/).click();
  await firewall.getByRole('checkbox', { name: 'Read nothing, only relay the bytes' }).check();
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText([
    'listeners › firewall › protocolNonetcp',
    'listeners › firewall › transparent › certoursNone',
    'listeners › firewall › transparent › passthrough › a.examplea.exampleNone',
    'exporters › 127.0.0.1:4322 › otlp › signals › metricsNonemetrics',
  ]);
});

test('a tag named env is a tag, and a collector with other connection settings is named as such', async ({
  hotline,
}) => {
  await hotline.hasProxyConfig(
    'prod',
    { env: 'prod' },
    {
      listeners: { apps: { address: 'tcp://:8080' } },
      exporters: [{ otlp: { ...toSource.otlp, compression: 'none', headers: {} } }],
      telemetry: ownToSource,
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.reads(/go to 127\.0\.0\.1:4322 with other connection settings than its collector here/);
  await hotline.press('Review');
  await hotline.reads('Nothing changes.');
  await hotline.press('Edit');
  await hotline.page.getByLabel('Tag value').fill('staging');
  await hotline.press('Review');

  await expect(hotline.rows()).toHaveText('tags › envprodstaging');
});

test('a label typed before comes back after it was read on the machine, and ports written as none say so', async ({
  hotline,
}) => {
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: {
        apps: { address: 'tcp://:8080' },
        socks: { address: 'tcp://:1080', socks5: { cert: 'ours', ports: [] } },
      },
      certs: { ours: { cert: { file: '/ca.pem' }, key: { file: '/ca-key.pem' } } },
      exporters: [toSource],
      telemetry: ownToSource,
      records: { transform: [{ labels: { 'service.name': 'shop' } }] },
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  const source = page.getByRole('button', { name: /^Value source for service\.name/ });
  await source.click();
  await page.getByRole('menuitemradio', { name: /Read from a variable/ }).click();
  await source.click();
  await page.getByRole('menuitemradio', { name: 'Type the value here' }).click();
  await expect(page.getByLabel('Its value', { exact: true }).first()).toHaveValue('shop');
  const socks = page.getByRole('group', { name: /:1080/ });
  await socks.getByText(/^More settings/).click();
  const ports = socks.getByLabel('Ports read as calls', { exact: true });
  await expect(ports).toHaveAttribute('placeholder', 'None. Add a port');
  await ports.fill('8080');
  await ports.press('Enter');
  await socks.getByRole('button', { name: 'Remove 8080 from Ports read as calls' }).click();
  await hotline.press('Review');
  await hotline.reads('Nothing changes.');
  await hotline.press('Edit');
  await socks.getByRole('button', { name: 'Use 80, 443' }).click();
  await expect(ports).toHaveAttribute('placeholder', '80, 443');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText('listeners › socks › socks5 › portsan empty listNone');
});
