import { expect, test } from './sut.ts';

const spec = 'openapi: 3.2.0\ninfo: { title: Pay, version: "1" }\npaths: {}\n';

test('an admin adds an api and a customer that uses it, changes both, and deletes both', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Add an integration');
  await hotline.reads('An integration needs an api first');
  await hotline.follow('Add an api');
  await hotline.reads('An api needs a spec first');
  await hotline.hasSpec('adyen', spec);
  await hotline.hasApi('adyen-live', 'adyen', 'checkout.adyen.example\npal.adyen.example');
  const id = await hotline.hasIntegration('Local Hobby Inc, Adyen', 'adyen-live', ['env', 'prod']);
  expect(id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-7/);
  await expect(hotline.page.getByLabel('the proxy setting', { exact: true })).toHaveText(
    `HTTPS_PROXY=http://${id}:x@localhost:8080`,
  );
  await expect(hotline.rows()).toContainText('checkout.adyen.example, pal.adyen.example');
  await hotline.reads('env=prod');

  await hotline.press('Change');
  await hotline.page.getByLabel('Name', { exact: true }).fill('Local Hobby, Adyen');
  await hotline.press('Remove the tag');
  await hotline.press('Save');
  await hotline.sees('Local Hobby, Adyen');
  await hotline.reads('Every proxy');

  await hotline.page.getByRole('link', { name: /^adyen-live/ }).click();
  await hotline.sees('adyen-live');
  await expect(hotline.page.getByRole('button', { name: 'Delete', exact: true })).toHaveCount(0);
  await hotline.press('Change');
  await hotline.reads('It changes for all integrations that use it: 1.');
  await hotline.page.getByLabel('Host names').fill('live.adyen.example');
  await hotline.press('Save');
  await hotline.reads('live.adyen.example');

  await hotline.follow('Integrations');
  await hotline.page.getByRole('link', { name: /^Local Hobby, Adyen/ }).click();
  await hotline.press('Delete');
  await hotline.press('Delete the integration');
  await hotline.reads('No integrations yet.');
  await hotline.follow('Apis');
  await hotline.page.getByRole('link', { name: /^adyen-live/ }).click();
  await hotline.press('Delete');
  await hotline.press('Delete the api');
  await hotline.reads('No apis yet.');
});

test('an api keeps its version of a spec until an admin chooses another', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('adyen', spec);
  await hotline.hasApi('adyen-live', 'adyen', 'live.adyen.example');
  await hotline.reads('adyen, version 1');
  await hotline.follow('Specs');
  await hotline.page.getByRole('link', { name: /^adyen/ }).click();
  await hotline.hasNextVersion(spec, 2);
  await hotline.follow('Apis');
  await expect(hotline.rows()).toContainText('adyen, version 1');

  await hotline.page.getByRole('link', { name: /^adyen-live/ }).click();
  await hotline.press('Change');
  await expect(hotline.page.getByRole('combobox', { name: 'Version' }).locator('option:checked')).toHaveText(/^1, /);
  await hotline.page.getByRole('combobox', { name: 'Version' }).selectOption({ index: 0 });
  await hotline.press('Save');

  await hotline.reads('adyen, version 2');
});

test('a form says what is wrong with it, at its place', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('adyen', spec);
  await hotline.hasApi('adyen-live', 'adyen', 'live.adyen.example');
  await hotline.follow('Apis');
  await hotline.follow('Add an api');
  await hotline.page.getByLabel('Name', { exact: true }).fill('adyen-test');
  await hotline.page.getByLabel('Host names').fill('https://test.adyen.example/v1');
  await hotline.page.getByLabel('Spec').selectOption('adyen');
  await hotline.press('Add the api');
  await expect(hotline.page.getByLabel('Host names')).toHaveAttribute('aria-invalid', 'true');
  await hotline.page.getByLabel('Host names').fill('a.example\n' + 'a'.repeat(254));
  await hotline.press('Add the api');
  await hotline.reads('must be at most 253 characters long');
  await expect(hotline.page.getByLabel('Host names')).toHaveAttribute('aria-invalid', 'true');

  await hotline.hasIntegration('Local Hobby', 'adyen-live');
  await hotline.follow('Integrations');
  await hotline.follow('Add an integration');
  await hotline.page.getByLabel('Name', { exact: true }).fill('Local Hobby');
  await expect(hotline.page.getByRole('button', { name: 'Add the integration' })).toBeDisabled();
  await hotline.page.getByRole('checkbox').check();
  await hotline.press('Add the integration');
  await expect(hotline.page.getByLabel('Name', { exact: true })).toHaveAttribute('aria-invalid', 'true');
});

test('integrations are found by name, by ID and by api, and more of them show when asked', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('adyen', spec);
  await hotline.hasApi('adyen-live', 'adyen', 'live.adyen.example');
  await hotline.hasApi('adyen-test', 'adyen', 'test.adyen.example');
  const id = await hotline.hasIntegration('Zoo, Adyen', 'adyen-test');
  await hotline.hasIntegrations(100, 'adyen-live');
  await hotline.follow('Integrations');

  await expect(hotline.rows()).toHaveCount(100);
  await hotline.press('Show more');
  await expect(hotline.rows()).toHaveCount(101);
  const search = hotline.page.getByRole('searchbox');
  await search.fill('customer 42');
  await expect(hotline.rows()).toContainText(['Customer 42']);
  await search.fill(id);
  await expect(hotline.rows()).toContainText(['Zoo, Adyen']);
  await search.fill('nobody');
  await hotline.reads('No integration fits.');
  await search.fill('');
  await hotline.page.getByRole('combobox', { name: 'Api' }).selectOption('adyen-test');
  await expect(hotline.rows()).toContainText(['Zoo, Adyen']);
});

test('a form opened right after a save has what was saved', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('adyen', spec);
  await hotline.hasApi('adyen-live', 'adyen', 'live.adyen.example');
  await hotline.hasIntegration('Old', 'adyen-live');
  await hotline.page.route(/\/(apis|integrations)\/[^/]+$/, async (route) =>
    route.request().method() === 'GET' ? route.abort() : route.fallback(),
  );

  await hotline.press('Change');
  await hotline.page.getByLabel('Name', { exact: true }).fill('New');
  await hotline.press('Save');
  await hotline.sees('New');
  await hotline.press('Change');

  await expect(hotline.page.getByLabel('Name', { exact: true })).toHaveValue('New');
});

test('a change of the name leaves the tags as a program saved them', async ({ hotline }) => {
  const tags = { env: ' prod ', ' ': '' };
  await hotline.as('admin');
  await hotline.hasSpec('adyen', spec);
  await hotline.hasApi('adyen-live', 'adyen', 'live.adyen.example');
  await hotline.hasIntegrations(1, 'adyen-live', tags);
  await hotline.follow('Integrations');
  await hotline.page.getByRole('link', { name: /^Customer 1/ }).click();
  const id = (await hotline.page.getByLabel('the integration ID', { exact: true }).textContent()) ?? '';

  await hotline.press('Change');
  await hotline.page.getByLabel('Name', { exact: true }).fill('Hobby');
  await hotline.press('Save');
  await hotline.sees('Hobby');

  expect(await hotline.tagsOf(id)).toEqual(tags);
});

test('a form tells that somebody else changed the same, and leaves out an api that is gone', async ({
  hotline,
  context,
}) => {
  await hotline.as('admin');
  await hotline.hasSpec('adyen', spec);
  await hotline.hasApi('adyen-live', 'adyen', 'live.adyen.example');
  await hotline.hasApi('adyen-test', 'adyen', 'test.adyen.example');
  await hotline.hasIntegration('Hobby', 'adyen-live');
  await hotline.page.clock.install();
  await hotline.page.reload();
  await hotline.press('Change');
  await hotline.page.getByRole('checkbox', { name: /^adyen-test/ }).check();

  const other = await context.newPage();
  await other.goto(hotline.page.url());
  await other.getByRole('button', { name: 'Change' }).click();
  await other.getByRole('textbox', { name: 'Name', exact: true }).fill('Hobby Inc');
  await other.getByRole('button', { name: 'Save' }).click();
  await expect(other.getByRole('heading', { level: 1 })).toHaveText('Hobby Inc');
  await other.getByRole('link', { name: 'Apis' }).click();
  await other.getByRole('link', { name: /^adyen-test/ }).click();
  await other.getByRole('button', { name: 'Delete' }).click();
  await other.getByRole('button', { name: 'Delete the api' }).click();
  await expect(other.getByRole('heading', { level: 1 })).toHaveText('Apis');
  await hotline.page.clock.runFor(31_000);

  await hotline.reads(/Somebody changed this while the form was open/);
  await expect(hotline.page.getByRole('checkbox')).toHaveCount(1);
  await hotline.press('Save');
  await hotline.sees('Hobby');
});

test('a viewer sees integrations and apis, and changes none', async ({ hotline }) => {
  await hotline.as('viewer');

  await hotline.reads('No integrations yet.');
  await expect(hotline.page.getByRole('link', { name: 'Add an integration' })).toHaveCount(0);
  await hotline.open(`${new URL(hotline.page.url()).pathname}/add`);
  await hotline.sees('No such page');
  await hotline.open(new URL(hotline.page.url()).pathname.replace('integrations/add', 'apis'));
  await hotline.reads('No apis yet.');
  await expect(hotline.page.getByRole('link', { name: 'Add an api' })).toHaveCount(0);
});

test('integrations and apis fit the screen', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('adyen', spec);
  await hotline.hasApi('a'.repeat(100), 'adyen', `${'a'.repeat(60)}.${'b'.repeat(60)}.example`);
  const tooWide = (): Promise<number> =>
    hotline.page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  expect(await tooWide()).toBeLessThanOrEqual(0);
  await hotline.hasIntegration('n'.repeat(100), 'a'.repeat(100), ['long'.repeat(10), 'value'.repeat(20)]);
  expect(await tooWide()).toBeLessThanOrEqual(0);
  await hotline.follow('Integrations');
  await expect(hotline.rows()).toHaveCount(1);
  expect(await tooWide()).toBeLessThanOrEqual(0);
  await hotline.follow('Apis');
  await expect(hotline.rows()).toContainText(['example']);
  expect(await tooWide()).toBeLessThanOrEqual(0);
});
