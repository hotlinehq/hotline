import { expect, test } from './sut.ts';

test('an admin adds a proxy with a new token', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Proxies');
  await hotline.follow('Add a proxy');
  await hotline.page.getByLabel('Name of the token').fill('staging sidecars');
  await hotline.page.getByLabel('Tag name').fill('env');
  await hotline.page.getByLabel('Tag value').fill('staging');
  await hotline.press('Make the token');

  const secret = await hotline.page.getByLabel('the token', { exact: true }).textContent();
  expect(secret).toMatch(/^hotline_proxy_/);
  await expect(hotline.page.getByLabel('Where proxies connect')).toHaveCount(0);
  await expect(hotline.page.getByLabel('the command', { exact: true })).toHaveText(
    /--opamp-server ws:\/\/127\.0\.0\.1:4321\/v1\/opamp \\\s+--opamp-token-file token \\\s+--opamp-tag env=staging$/,
  );
  await hotline.press('I started it');
  await hotline.reads('Waiting for your proxy');
  await hotline.proxyConnects(secret ?? '', { env: 'staging' });

  await hotline.reads('Your proxy is connected');
  await hotline.follow('See all proxies');
  await expect(hotline.rows()).toContainText(['env=staging']);
});

test('an admin adds one more proxy with a token they have, and sees that its tags are wrong', async ({ hotline }) => {
  const token = await hotline.token('prod', { env: 'prod' });
  await hotline.proxyConnects(token, { env: 'prod' });
  await hotline.as('admin');
  await hotline.follow('Proxies');
  await hotline.follow('Add a proxy');

  await hotline.page.getByLabel('Use a token you have').check();
  await hotline.page.getByRole('radio', { name: /^prod/ }).check();
  await hotline.press('Next');
  await expect(hotline.page.getByLabel('the token', { exact: true })).toHaveCount(0);
  await hotline.press('I started it');
  await hotline.reads('Waiting for your proxy');
  await hotline.proxyConnects(token, { env: 'dev' });

  await hotline.reads('Its tags are not those its token asks for');
});

test('a proxy that connected and stopped at once is not told as connected', async ({ hotline }) => {
  const token = await hotline.token('prod');
  await hotline.as('admin');
  await hotline.follow('Proxies');
  await hotline.follow('Add a proxy');
  await hotline.page.getByLabel('Use a token you have').check();
  await hotline.page.getByRole('radio', { name: /^prod/ }).check();
  await hotline.press('Next');
  await hotline.press('I started it');
  await hotline.reads('Waiting for your proxy');
  await hotline.page.route(/\/api\/v1\/proxies\?/, async (route) => {
    const answer = await (await route.fetch()).text();
    await route.fulfill({
      contentType: 'application/json',
      body: answer.replaceAll('"connected":true', '"connected":false'),
    });
  });
  await hotline.proxyConnects(token);

  await hotline.reads(/It stopped, or lost the connection/);
  await expect(hotline.page.getByText('Your proxy is connected')).toHaveCount(0);
});

test('a tag named twice is told before the token is made', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Proxies');
  await hotline.follow('Add a proxy');
  await hotline.page.getByLabel('Tag name').fill('env');
  await hotline.press('Add a tag');
  await hotline.page.getByLabel('Tag name').last().fill('env');

  await hotline.reads('The name env is there twice.');
  await expect(hotline.page.getByRole('button', { name: 'Make the token' })).toBeDisabled();
});

test('a control plane that was not told where proxies connect asks, once', async ({ hotline }) => {
  await hotline.page.route('**/api/v1/opamp-server', (route) => route.fulfill({ json: { url: '' } }));
  await hotline.token('prod');
  await hotline.as('admin');
  await hotline.follow('Proxies');
  await hotline.follow('Add a proxy');
  await hotline.page.getByLabel('Use a token you have').check();
  await hotline.page.getByRole('radio', { name: /^prod/ }).check();
  await hotline.press('Next');

  await expect(hotline.page.getByLabel('Where proxies connect')).toHaveValue('ws://127.0.0.1:4320/v1/opamp');
  await hotline.page.getByLabel('Where proxies connect').fill('wss://hotline.acme.example/v1/opamp');
  await expect(hotline.page.getByLabel('the command', { exact: true })).toContainText(
    '--opamp-server wss://hotline.acme.example/v1/opamp',
  );
  await hotline.press('I started it');
  await hotline.press('Back');

  await expect(hotline.page.getByLabel('Where proxies connect')).toHaveValue('wss://hotline.acme.example/v1/opamp');
});

test('existing tokens are listed only for an admin who wants to use one', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Proxies');
  await hotline.follow('Add a proxy');
  await hotline.page.getByLabel('Name of the token').waitFor();
  await expect(hotline.page.getByRole('radio')).toHaveCount(0);
  await hotline.token('prod', { env: 'prod' });

  await hotline.page.reload();
  await expect(hotline.page.getByRole('radio')).toHaveCount(2);
  await hotline.page.getByLabel('Use a token you have').check();
  await expect(hotline.page.getByRole('group', { name: 'Your tokens' })).toContainText('prodenv=prod');
  await expect(hotline.page.getByLabel('Name of the token')).toHaveCount(0);
  await hotline.press('Next');

  await expect(hotline.page.getByRole('button', { name: 'Next' })).toBeVisible();
});

test('a name that is taken is told beside the name', async ({ hotline }) => {
  await hotline.token('prod');
  await hotline.as('admin');
  await hotline.follow('Proxies');
  await hotline.follow('Add a proxy');

  await hotline.page.getByLabel('Name of the token').fill('prod');
  await hotline.press('Make the token');

  await expect(hotline.page.getByLabel('Name of the token')).toHaveAccessibleDescription(/has this name/);
});

test('a tag that another admin wrote runs nothing in the shell', async ({ hotline }) => {
  await hotline.token('odd', { env: "$(reboot)' ; x" });
  await hotline.as('admin');
  await hotline.follow('Proxies');
  await hotline.follow('Add a proxy');

  await hotline.page.getByLabel('Use a token you have').check();
  await hotline.page.getByRole('radio', { name: /^odd/ }).check();
  await hotline.press('Next');

  await expect(hotline.page.getByLabel('the command', { exact: true })).toContainText(
    String.raw`--opamp-tag 'env=$(reboot)'\'' ; x'`,
  );
});

test('an admin deletes a token after a second thought, and a viewer cannot', async ({ hotline }) => {
  await hotline.token('old');
  await hotline.token('new');
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.follow('Tokens');
  await expect(hotline.rows()).toHaveCount(2);
  await expect(hotline.page.getByRole('button', { name: /Delete/ })).toHaveCount(0);
  await expect(hotline.page.getByRole('link', { name: 'Add a proxy' })).toHaveCount(0);
  await hotline.press('Log out');
  await hotline.logIn(await hotline.member('admin'));
  await hotline.follow('Tokens');

  await hotline.press('Delete old');
  await hotline.press('Cancel');
  await expect(hotline.rows()).toHaveCount(2);
  await hotline.press('Delete old');
  await hotline.press('Delete the token');

  await expect(hotline.rows()).toHaveCount(1);
  await expect(hotline.rows()).toContainText(['new']);
});

test('a token counts its proxies on every page of the list, or none when a page fails', async ({ hotline }) => {
  const token = await hotline.token('prod');
  await Promise.all([hotline.proxyConnects(token), hotline.proxyConnects(token), hotline.proxyConnects(token)]);
  // One proxy a page, so that the count has to follow the pages.
  await hotline.page.route(/\/api\/v1\/proxies\?/, (route) =>
    route.continue({ url: route.request().url().replace('limit=500', 'limit=1') }),
  );
  await hotline.as('viewer');
  await hotline.follow('Tokens');
  const connected = hotline.rows().locator('[data-name="Connected"]');
  await expect(connected).toHaveText('3');

  await hotline.page.unrouteAll();
  await hotline.page.route(/\/api\/v1\/proxies\?/, (route) =>
    route.request().url().includes('after=')
      ? route.fulfill({ status: 503 })
      : route.continue({ url: route.request().url().replace('limit=500', 'limit=1') }),
  );
  await hotline.page.reload();
  await expect(hotline.rows()).toContainText('prod');
  await expect(connected, 'no count from the first page alone').toHaveText('');
});
