import { expect, test } from './sut.ts';

test('every table says what its columns are, and where there is little room what still fits', async ({
  hotline,
  isMobile,
}) => {
  await hotline.proxyConnects(await hotline.token('prod', { env: 'prod' }), { env: 'prod' });
  await hotline.as('admin');
  await hotline.follow('Proxies');
  expect(await hotline.columns()).toEqual(
    isMobile ? ['Tags', 'State'] : ['Tags', 'ID', 'Version', 'Requests a second', 'State'],
  );

  await hotline.hasProxyConfig('prod', { env: 'prod' });
  await hotline.follow('Proxy configs');
  await hotline.sees('Proxy configs');
  expect(await hotline.columns()).toEqual(
    isMobile ? ['Name', 'Version', 'Proxies'] : ['Name', 'For proxies with', 'Version', 'Proxies'],
  );

  await hotline.follow('Tokens');
  await hotline.sees('Proxy tokens');
  expect(await hotline.columns()).toEqual(isMobile ? ['Name'] : ['Name', 'Tags it asks for', 'Made', 'Connected']);
  await expect(hotline.rows()).toContainText(/prod.*env=prod.*1/);

  await hotline.hasSpec('stripe', 'openapi: 3.2.0');
  expect(await hotline.columns()).toEqual(isMobile ? ['Version', 'State'] : ['Version', 'State', 'From', 'Made']);
  await hotline.follow('Specs');
  await hotline.sees('Specs');
  expect(await hotline.columns()).toEqual(isMobile ? ['Name', 'State'] : ['Name', 'Version', 'State', 'From', 'Made']);

  await hotline.hasApi('stripe', 'stripe', 'api.stripe.com');
  await hotline.hasIntegration('Local Hobby Inc', 'stripe');
  expect(await hotline.columns()).toEqual(['Api', 'Hosts']);
  await hotline.follow('Integrations');
  await hotline.sees('Integrations');
  expect(await hotline.columns()).toEqual(isMobile ? ['Name', 'Apis'] : ['Name', 'Apis', 'Tags', 'Integration ID']);
  await hotline.follow('Apis');
  await hotline.sees('Apis');
  expect(await hotline.columns()).toEqual(
    isMobile ? ['Name', 'Integrations'] : ['Name', 'Hosts', 'Spec', 'Integrations'],
  );

  await hotline.follow('Users');
  await hotline.sees('Users');
  expect(await hotline.columns()).toEqual(['Email', 'Role']);

  await hotline.follow('Invitations');
  await hotline.page.getByLabel('Email of the user').fill('zoe@acme.example');
  await hotline.press('Make the invitation');
  expect(await hotline.columns()).toEqual(isMobile ? ['Email', 'Role'] : ['Email', 'Role', 'Works until']);

  await hotline.follow('API keys');
  await hotline.follow('Add an API key');
  expect(await hotline.columns()).toEqual(['In this organization', 'Read', 'Write', 'Delete']);
  await hotline.hasApiKey('Shop', 'Read specs');
  await hotline.follow('I saved it');
  await hotline.sees('API keys');
  expect(await hotline.columns()).toEqual(
    isMobile ? ['Name'] : ['Name', 'What it may do', 'Ends', 'Last used', 'Made'],
  );

  await hotline.follow('Proxies');
  await hotline.follow('Add a proxy');
  await hotline.page.getByLabel('Use a token you have').check();
  expect(await hotline.columns()).toEqual(['Name', 'Tags it asks for']);
});

test('the table of organizations says what its column is', async ({ hotline }) => {
  await hotline.asServerAdmin();
  await hotline.follow('Organizations');

  expect(await hotline.columns()).toEqual(['Name']);
});
