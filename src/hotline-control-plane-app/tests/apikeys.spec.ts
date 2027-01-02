import { expect, test } from './sut.ts';

test('an admin makes an API key, and a program calls with it', async ({ hotline, request }) => {
  await hotline.as('admin');
  await hotline.follow('API keys');
  await hotline.reads('No API keys yet.');
  await hotline.follow('Add an API key');
  await hotline.page.getByLabel('Name').fill('Shop platform');
  await expect(hotline.page.getByRole('button', { name: 'Make the API key' })).toBeDisabled();
  await hotline.page.getByLabel('Read integrations').check();
  await hotline.page.getByLabel('Write integrations').check();
  await hotline.page.getByLabel('Read proxies').check();
  await hotline.page.getByLabel('Read proxies').uncheck();
  await hotline.page.getByLabel('Last day it works').fill('2099-12-31');
  await hotline.press('Make the API key');

  const key = (await hotline.page.getByLabel('the key', { exact: true }).textContent()) ?? '';
  expect(key).toMatch(/^hotline_api_/);
  const address = (await hotline.page.getByLabel('the address', { exact: true }).textContent()) ?? '';
  await expect(hotline.page.getByLabel('the command', { exact: true })).toContainText(
    `curl -H @- ${address}integrations`,
  );
  const headers = { Authorization: `Bearer ${key}` };
  expect((await request.get(`${address}integrations`, { headers })).status()).toBe(200);
  expect((await request.get(`${address}proxies`, { headers })).status()).toBe(403);

  await hotline.follow('I saved it');
  await expect(hotline.row('Shop platform')).toContainText(/integrations:read\s*integrations:write.*2099/);
  await expect(hotline.row('Shop platform')).toContainText(/\d:\d\d/);
  await expect(hotline.row('Shop platform')).not.toContainText('Never');
  await expect(hotline.page.getByText(key)).toHaveCount(0);
});

test('a key for secret stores is listed with what it may do', async ({ hotline, request }) => {
  await hotline.as('admin');
  const { key, address } = await hotline.hasApiKey('Records', 'Write secret-stores', 'Read secret-stores');
  await expect(hotline.page.getByLabel('the command', { exact: true })).toContainText(`${address}secret-stores`);
  expect((await request.get(`${address}secret-stores`, { headers: { Authorization: `Bearer ${key}` } })).status()).toBe(
    200,
  );
  await hotline.follow('I saved it');

  await expect(hotline.row('Records')).toContainText(/secret-stores:read\s*secret-stores:write/);
  await expect(hotline.page.getByRole('main')).not.toContainText('otel-storages');
});

test('an admin deletes an API key, and it works no more', async ({ hotline, request }) => {
  await hotline.as('admin');
  const { key, address } = await hotline.hasApiKey('Old program', 'Write specs');
  await expect(hotline.page.getByLabel('the command', { exact: true })).toHaveCount(0);
  await hotline.follow('I saved it');
  await expect(hotline.row('Old program')).toContainText(/Never.*Never/);

  await hotline.page.getByRole('button', { name: 'Delete Old program' }).click();
  await hotline.press('Delete the API key');

  await hotline.reads('No API keys yet.');
  const answer = await request.post(`${address}specs`, { headers: { Authorization: `Bearer ${key}` }, data: {} });
  expect(answer.status()).toBe(401);
});

test('a key to read metrics asks the observability source', async ({ hotline, request }) => {
  await hotline.as('admin');
  const { key, address } = await hotline.hasApiKey('Charts', 'Read metrics');
  await expect(hotline.page.getByLabel('the command', { exact: true })).toHaveCount(0);

  const now = new Date();
  now.setUTCSeconds(0, 0);
  const query = {
    measure: 'requestsPerSecond',
    serviceInstanceIds: ['run-1'],
    from: new Date(now.getTime() - 3_600_000).toISOString(),
    until: now.toISOString(),
    stepSeconds: 60,
  };
  const answer = await request.post(`${address}queries`, { headers: { Authorization: `Bearer ${key}` }, data: query });
  expect(answer.status()).toBe(200);
  expect(await answer.json()).toEqual({ series: [] });
});

test('a name that is taken and a day that is over are told beside their fields', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasApiKey('Shop', 'Read specs');
  await hotline.follow('I saved it');
  await hotline.follow('Add an API key');
  await hotline.page.getByLabel('Name').fill('Shop');
  await hotline.page.getByLabel('Read specs').check();
  await hotline.press('Make the API key');
  await expect(hotline.page.getByLabel('Name')).toHaveAccessibleDescription(/has this name/);

  await hotline.page.getByLabel('Name').fill('Another');
  await hotline.page.getByLabel('Last day it works').fill('20277-01-31');
  await hotline.press('Make the API key');
  await expect(hotline.page.getByLabel('Last day it works')).toBeFocused();
  await expect(hotline.page.getByRole('alert')).toHaveCount(0);
  await hotline.page.getByLabel('Last day it works').fill('2001-01-01');
  await hotline.press('Make the API key');

  await expect(hotline.page.getByLabel('Last day it works')).toHaveAccessibleDescription(/ends in the future/);
});

test('a key that has ended says so', async ({ hotline }) => {
  await hotline.page.route('**/api-keys', async (route) => {
    const answer = await (await route.fetch()).text();
    await route.fulfill({
      contentType: 'application/json',
      body: answer.replace('"createdAt"', '"endsAt":"2001-01-02T12:00:00Z","createdAt"'),
    });
  });
  await hotline.as('admin');
  await hotline.hasApiKey('Shop', 'Read specs');
  await hotline.follow('I saved it');

  await expect(hotline.row('Shop')).toContainText(/Ended.*2001/);
});

test('a viewer sees the API keys, and cannot change them', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasApiKey('Shop', 'Read specs');
  await hotline.leaves();
  await hotline.as('viewer');
  await hotline.follow('API keys');

  await expect(hotline.row('Shop')).toContainText('specs:read');
  await expect(hotline.page.getByRole('link', { name: 'Add an API key' })).toHaveCount(0);
  await expect(hotline.page.getByRole('button', { name: /^Delete/ })).toHaveCount(0);
  await hotline.open(`${new URL(hotline.page.url()).pathname}/add`);
  await hotline.sees('No such page');
});
