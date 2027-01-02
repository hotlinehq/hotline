import { expect, ownToSource, test, toSource } from './sut.ts';

test('an admin adds a secret store, with how proxies log in, and changes it on a page of its own', async ({
  hotline,
}) => {
  await hotline.as('admin');
  await hotline.follow('Secret stores');
  await hotline.reads(/No secret stores yet/);
  await hotline.follow('Add a secret store');
  const form = hotline.page.getByRole('form', { name: 'Secret store' });
  await form.getByLabel('Name', { exact: true }).fill('main');
  await form.getByLabel('Address', { exact: true }).fill('https://bao.acme.example:8200');
  await expect(form.getByRole('radio', { name: /^Kubernetes/ })).toBeChecked();
  await form.getByRole('radio', { name: /^AppRole/ }).check();
  await form.getByLabel('Role ID', { exact: true }).fill('hotline-proxy');
  await form.getByLabel('Secret ID: where it is').selectOption('Read from a variable');
  await form.getByLabel('Secret ID: name of the variable').fill('BAO_SECRET_ID');
  await hotline.press('Save');

  await hotline.sees('Secret stores');
  await expect(hotline.row('main')).toContainText('https://bao.acme.example:8200');
  await expect(hotline.row('main')).toContainText('AppRole');
  await expect(hotline.row('main')).toContainText('Nothing yet');
  await hotline.opens('main');
  await hotline.sees('Change main');
  await expect(form.getByLabel('Role ID', { exact: true })).toHaveValue('hotline-proxy');
  await expect(form.getByLabel('Secret ID: name of the variable')).toHaveValue('BAO_SECRET_ID');
  await form.getByRole('radio', { name: /^TLS client certificate/ }).check();
  await form.getByLabel('Role', { exact: true }).fill('proxies');
  await form.getByLabel('Certificate: path of the file').fill('/etc/hotline/bao.pem');
  await form.getByLabel('Its key: path of the file').fill('/etc/hotline/bao-key.pem');
  await form.getByText('More settings').click();
  await form.getByLabel('Namespace', { exact: true }).fill('payments');
  await form.getByLabel('Login path', { exact: true }).fill('cert-2');
  await hotline.press('Save');
  await expect(hotline.row('main')).toContainText('TLS client certificate');
  await hotline.opens('main');
  await expect(form.getByText('More settings, 2 set')).toBeVisible();
  await form.getByText('More settings, 2 set').click();
  await expect(form.getByLabel('Login path', { exact: true })).toHaveValue('cert-2');
});

test('each way to log in asks for what it takes, and comes back as it was saved', async ({ hotline }) => {
  await hotline.hasSecretStore('main');
  await hotline.as('admin');
  await hotline.follow('Secret stores');
  await hotline.opens('main');
  const form = hotline.page.getByRole('form', { name: 'Secret store' });
  await expect(form.getByLabel('Role', { exact: true })).toHaveValue('hotline-proxy');
  await form.getByRole('radio', { name: /^JWT/ }).check();
  await form.getByLabel('The JWT: path of the file').fill('/var/run/identity');
  await hotline.press('Save');
  await hotline.opens('main');
  await expect(form.getByLabel('The JWT: path of the file')).toHaveValue('/var/run/identity');
  await form.getByRole('radio', { name: /^A ready token/ }).check();
  await form.getByLabel('Token: path of the file').fill('/var/run/token');
  await hotline.press('Save');
  await expect(hotline.row('main')).toContainText('A ready token');
  await hotline.opens('main');

  await expect(form.getByLabel('Token: path of the file')).toHaveValue('/var/run/token');
});

test('a setting that each proxy reads on its machine stays when something else changes', async ({ hotline }) => {
  const settings = {
    openbao: {
      address: { env: 'BAO_ADDRESS' },
      namespace: { env: 'BAO_NAMESPACE' },
      caCert: { file: '/etc/hotline/ca-path' },
      login: { kubernetes: { role: { env: 'BAO_ROLE' }, mount: { env: 'BAO_MOUNT' } } },
    },
  };
  const id = await hotline.hasSecretStore('main', settings);
  await hotline.as('admin');
  await hotline.follow('Secret stores');
  await hotline.opens('main');
  const form = hotline.page.getByRole('form', { name: 'Secret store' });
  await form.getByLabel('Name', { exact: true }).fill('renamed');
  await hotline.press('Save');

  await expect(hotline.row('renamed')).toBeVisible();
  expect(await hotline.secretStoreSettings(id)).toEqual(settings);
});

test('a secret store that is in use says by what, and goes once nothing uses it', async ({ hotline }) => {
  const main = await hotline.hasSecretStore('main');
  await hotline.hasSecretStore('second');
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: 'tcp://:8443', tls: { cert: 'proxy' } } },
      certs: {
        proxy: {
          cert: { secretStore: main, path: 'secret/hotline/proxy', field: 'cert' },
          key: { secretStore: main, path: 'secret/hotline/proxy', field: 'key' },
        },
      },
      exporters: [toSource],
      telemetry: ownToSource,
      secretStoreIds: [main],
    },
  );
  await hotline.as('admin');
  await hotline.follow('Secret stores');
  await expect(hotline.row('main')).toContainText('prod: certificate proxy');
  await hotline.opens('main');

  await hotline.reads(/Cannot go while it is used\. Point these elsewhere first\. prod: certificate proxy/);
  await expect(hotline.page.getByRole('button', { name: 'Remove main' })).toHaveCount(0);
  await hotline.follow('Close');
  await hotline.opens('second');
  await hotline.press('Remove second');
  await hotline.press('Remove the secret store');
  await hotline.sees('Secret stores');
  await expect(hotline.rows()).toHaveCount(1);
});

test('a secret store is not saved over a version that another admin saved while it was open', async ({ hotline }) => {
  const id = await hotline.hasSecretStore('main');
  await hotline.page.clock.install();
  await hotline.as('admin');
  await hotline.follow('Secret stores');
  await hotline.opens('main');
  await hotline.sees('Change main');
  await hotline.changesSecretStore(id, 'theirs');
  const asked = hotline.page.waitForResponse((response) => response.url().endsWith(`/api/v1/secret-stores/${id}`));
  await hotline.page.clock.fastForward(3_601_000);
  await asked;
  await hotline.page.getByLabel('Name', { exact: true }).fill('mine');
  await hotline.press('Save');

  await expect(hotline.page.getByRole('alert')).toContainText(/newer|meantime|version/);
});

test('a viewer sees the secret stores without changing them', async ({ hotline }) => {
  await hotline.hasSecretStore('main');
  await hotline.as('viewer');
  await hotline.follow('Secret stores');

  await expect(hotline.row('main')).toContainText('Kubernetes');
  await expect(hotline.page.getByRole('link', { name: 'Add a secret store' })).toHaveCount(0);
  await expect(hotline.page.getByRole('link', { name: 'main' })).toHaveCount(0);
});

test('a header and an address are read from a secret store, told by its name', async ({ hotline }) => {
  await hotline.hasSecretStore('main');
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  await hotline.press('Add a header, such as a login');
  await page.getByLabel('Header', { exact: true }).fill('Authorization');
  await page.getByLabel(/^Where the value of/).selectOption('Read from a secret store');
  await hotline.reads('The whole header value, such as Bearer abc123.');
  const collector = hotline.card('127.0.0.1:4322');
  await collector.getByLabel(/: path of the secret$/).fill('secret/hotline/otlp');
  await collector.getByLabel(/: field in the secret$/).fill('token');
  await page.getByRole('button', { name: /^Value source for Address,/ }).click();
  await page.getByRole('menuitemradio', { name: 'Read from a secret store' }).click();
  await page.getByLabel('Address: path of the secret').fill('secret/hotline/apps');
  await page.getByLabel('Address: field in the secret').fill('address');
  await hotline.press('Review');

  await expect(hotline.row('listeners › apps › address')).toContainText(
    'secret store main, secret/hotline/apps, field address',
  );
  await expect(hotline.row('headers › Authorization').first()).toContainText(
    'secret store main, secret/hotline/otlp, field token',
  );
  await expect(hotline.row('secretStores › main › openbao › address')).toContainText('https://bao.acme.example:8200');
});

test('a form without secret stores does not offer any', async ({ hotline }) => {
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.page.getByRole('button', { name: /^Value source for Address,/ }).click();

  await expect(hotline.page.getByRole('menuitemradio')).toHaveCount(3);
});

test('a secret store signs for sites and vouches for the signing of records, with a backup', async ({ hotline }) => {
  await hotline.hasSecretStore('main');
  await hotline.as('admin');
  await hotline.follow('Proxy configs');
  await hotline.follow('Add a proxy config');
  const { page } = hotline;
  await page.getByLabel('Name', { exact: true }).first().fill('prod');
  await hotline.addsCollector('http://127.0.0.1:4322');
  const tunnels = page.getByRole('group', { name: /^Tunnels at/ });
  await tunnels
    .getByLabel('Certificate for signing', { exact: true })
    .selectOption('Add one issued by a secret store…');
  const issued = hotline.card('issued');
  await expect(issued.getByLabel('Name')).toBeFocused();
  await issued.getByLabel('Name').fill('sites');
  const sites = hotline.card('sites');
  await sites.getByLabel('Role in the store', { exact: true }).fill('vendor-hosts');
  await expect(tunnels).toContainText('There is no backup for when main is down.');

  await hotline.press('Add a certificate');
  await page.getByRole('button', { name: /^A certificate and its key/ }).click();
  await hotline.fillsCertificate('certificate');
  await sites.getByLabel('When the store is down, sign with').selectOption('certificate, from files');
  await expect(tunnels).toContainText('While main is down, certificate does it.');
  await sites.getByRole('button', { name: 'Back to Tunnels' }).click();
  await expect(tunnels).toBeFocused();

  const signing = hotline.card('Signing of records');
  await signing
    .getByLabel('Certificate that vouches for the key', { exact: true })
    .selectOption('sites, issued by main');
  await expect(signing).toContainText('main vouches for each new key.');
  await hotline.press('Review');

  await expect(hotline.row('certs › sites › issued › secretStore')).toContainText('main');
  await expect(hotline.row('certs › sites › issued › pkiMount')).toContainText('pki');
  await expect(hotline.row('certs › sites › fallback')).toContainText('certificate');
  await expect(hotline.row('ledger › signing › cert')).toContainText('sites');
  await hotline.press('Send to proxies');
  await hotline.sees('prod');
  await expect(page.getByRole('region', { name: 'Certificates' })).toContainText('Issued by main.');
});

test('a new role keeps the settings of an issued certificate that each proxy reads itself', async ({ hotline }) => {
  const main = await hotline.hasSecretStore('main');
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: 'tcp://:8080' } },
      exporters: [toSource],
      telemetry: ownToSource,
      secretStoreIds: [main],
      certs: { sites: { issued: { secretStore: main, pkiMount: { env: 'PKI_MOUNT' }, pkiRole: 'vendor-hosts' } } },
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const sites = hotline.card('sites');
  await sites.getByLabel('Role in the store', { exact: true }).fill('all-hosts');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText('certs › sites › issued › pkiRolevendor-hostsall-hosts');
});

test('a config keeps its stores when each proxy reads which one issues a certificate', async ({ hotline }) => {
  const main = await hotline.hasSecretStore('main');
  await hotline.hasSecretStore('names');
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: 'tcp://:8080', connect: { cert: 'sites' } } },
      exporters: [toSource],
      telemetry: ownToSource,
      secretStoreIds: [main],
      certs: { sites: { issued: { secretStore: { env: 'STORE' }, pkiMount: 'pki', pkiRole: 'vendor-hosts' } } },
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const tunnels = hotline.page.getByRole('group', { name: /^Tunnels at/ });
  await expect(tunnels).toContainText('There is no backup for when the secret store is down.');
  await hotline.card('sites').getByLabel('Role in the store', { exact: true }).fill('all-hosts');
  await hotline.press('Review');
  await expect(hotline.rows()).toHaveText('certs › sites › issued › pkiRolevendor-hostsall-hosts');

  await hotline.press('Edit');
  const sites = hotline.card('sites');
  await sites.getByRole('button', { name: /^Value source for Issued by/ }).click();
  await sites.getByRole('menuitemradio', { name: 'Read from a secret store' }).click();
  await sites.getByLabel('Issued by: secret store').selectOption('names');
  await sites.getByLabel('Issued by: path of the secret').fill('secret/hotline/issuer');
  await sites.getByLabel('Issued by: field in the secret').fill('id');
  await hotline.press('Review');
  await expect(hotline.row('secretStores › names › openbao › address')).toBeVisible();
  await expect(hotline.row('secretStores › main › openbao › address')).toHaveCount(0);

  await hotline.press('Edit');
  await sites.getByRole('button', { name: /^Value source for Issued by/ }).click();
  await sites.getByRole('menuitemradio', { name: 'Type the value here' }).click();
  await hotline.press('Review');
  await expect(hotline.row('certs › sites › issued › secretStore')).toContainText('main');
});

test('the key of a certificate that signs others is not read from a secret store', async ({ hotline }) => {
  await hotline.hasSecretStore('main');
  await hotline.hasProxyConfig('prod');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  const { page } = hotline;
  const signing = hotline.card('Signing of records');
  const vouches = signing.getByLabel('Certificate that vouches for the key', { exact: true });
  await vouches.selectOption('Add one from files or variables…');
  const card = hotline.card('certificate');
  await card.getByLabel('Read from').selectOption('Secret store main');
  await expect(card.getByLabel('Field with the certificate')).toHaveValue('cert');
  await expect(card.getByRole('alert')).toContainText('its key must never leave the store');
  await expect(signing).toContainText('Its key must never leave the store.');
  await vouches.selectOption('None: nobody vouches for the key');

  await expect(card.getByRole('alert')).toHaveCount(0);
  await expect(vouches.getByRole('option', { name: /^certificate/ })).toHaveCount(0);
  await expect(
    page
      .getByLabel('Certificate shown to the collector', { exact: true })
      .getByRole('option', { name: 'certificate, from main' }),
  ).toHaveCount(1);
});

test('a certificate keeps what uses it under a new name, and stays while it is used', async ({ hotline }) => {
  const collector = 'https://collector.acme.example:4318';
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: 'tcp://:8443', connect: { cert: 'ours' } } },
      certs: {
        ours: { cert: { file: '/ca.pem' }, key: { file: '/ca-key.pem' } },
        client: { cert: { file: '/client.pem' }, key: { file: '/client-key.pem' } },
      },
      exporters: [
        toSource,
        { otlp: { endpoint: collector, queueFolder: '/queue', queueDisk: '1GiB', tls: { cert: 'client' } } },
      ],
      telemetry: ownToSource,
    },
  );
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.press('Change');
  await hotline.card('ours').getByLabel('Name').fill('client');
  await hotline.reads('Another certificate has this name.');
  await hotline.card('ours').getByLabel('Name').fill('authority');
  const authority = hotline.card('authority');
  await expect(authority.getByRole('button', { name: 'sites the apps call' })).toBeVisible();
  await hotline.press('Remove: authority');
  await hotline.reads('Cannot go while it is used for sites the apps call. Pick another one there first.');
  await hotline.press('Review');

  await expect(hotline.row('listeners › apps › connect › cert')).toContainText('oursauthority');
  await expect(hotline.row('exporters')).toHaveCount(0);
  await hotline.press('Edit');
  await hotline.page.getByLabel('Certificate for signing', { exact: true }).selectOption('None');
  await hotline.press('Remove: authority');
  await expect(authority).toHaveCount(0);
});

test('a new name of a secret store is no change of the settings that name it', async ({ hotline }) => {
  const id = await hotline.hasSecretStore('main');
  await hotline.hasProxyConfig(
    'prod',
    {},
    {
      listeners: { apps: { address: { secretStore: id, path: 'secret/hotline/apps', field: 'address' } } },
      exporters: [toSource],
      telemetry: ownToSource,
      secretStoreIds: [id],
    },
  );
  await hotline.changesSecretStore(id, 'vault');
  await hotline.as('admin');
  await hotline.opensProxyConfig('prod');
  await hotline.reads(/^2, saved/);
  await expect(hotline.page.getByRole('region', { name: 'Certificates' })).toContainText('read from vault');
  await hotline.press('Change');
  await hotline.press('Review');
  await hotline.reads('Nothing changes.');
});
