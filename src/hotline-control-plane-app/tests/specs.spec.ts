import { expect, test } from './sut.ts';

const good = (version: string): string => `openapi: ${version}
info: { title: Shop, version: '1' }
servers: [{ url: 'https://api.shop.example' }]
paths:
  /orders:
    get:
      description: Every order.
      responses: { '200': { description: The orders. } }
`;

const broken = good('3.2.0').replace('description: The orders.', "$ref: '#/components/responses/Orders'");

test('an admin uploads a spec, and gets the original and the converted file back', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', good('3.0.3'));

  await expect(hotline.rows()).toHaveCount(1);
  await expect(hotline.rows()).toContainText('Ready');
  await hotline.reads('What Hotline changed for the proxies');
  expect(await hotline.downloads('Download the original')).toEqual({ name: 'shop-1.yaml', content: good('3.0.3') });
  const converted = await hotline.downloads('Download the converted one');
  expect(converted.name).toBe('shop-1-converted.yaml');
  expect(converted.content).toContain('openapi: 3.2.0');
  expect(converted.content).not.toContain('Every order.');
});

test('a spec that failed says why, is tried again, and then gets a next version', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', broken);
  await expect(hotline.rows()).toContainText('Failed');
  await expect(hotline.page.getByRole('alert')).toContainText('#/components/responses/Orders');

  await hotline.press('Try again');
  await hotline.gives(good('3.2.0'));
  await hotline.press('Add the version');
  await expect(hotline.rows()).toHaveCount(1);
  await expect(hotline.rows()).toContainText('Ready');

  await hotline.press('New version');
  await hotline.reads('Version 2');
  await hotline.gives(good('3.1.0'));
  await hotline.press('Add the version');
  await expect(hotline.rows()).toHaveCount(2);
  await expect(hotline.rows().first()).toContainText(/^2Ready/);
});

test('a spec is imported from a web address, and a new try starts from the same one', async ({ hotline }) => {
  const address = 'https://localhost/openapi.yaml';
  await hotline.as('admin');
  await hotline.follow('Specs');
  await hotline.follow('Add a spec');
  await hotline.page.getByLabel('Name').fill('shop');
  await hotline.page.getByLabel('Web address', { exact: true }).fill(address);
  await hotline.press('Add the spec');

  await hotline.sees('shop');
  await expect(hotline.rows()).toContainText('Failed');
  await expect(hotline.page.getByRole('alert')).toContainText('public address');
  await hotline.press('Try again');
  await expect(hotline.page.getByLabel('Web address', { exact: true })).toHaveValue(address);
});

test('the form says at the field what is wrong with a name and an address', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', good('3.2.0'));
  await hotline.follow('Specs');
  await hotline.follow('Add a spec');
  const name = hotline.page.getByLabel('Name');
  const address = hotline.page.getByLabel('Web address', { exact: true });
  await name.fill('shop');
  await address.fill('https://api.shop.example/openapi.yaml');
  await hotline.press('Add the spec');
  await expect(name).toHaveAccessibleDescription(/Another spec of the organization has this name/);

  await name.fill('Shop');
  await hotline.press('Add the spec');
  await expect(name).toHaveAttribute('aria-invalid', 'true');

  await name.fill('shop2');
  await address.fill('http://api.shop.example/openapi.yaml');
  await hotline.press('Add the spec');
  await expect(address).toHaveAttribute('aria-invalid', 'true');
});

test('an upload that breaks off is tried again for the same spec', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Specs');
  await hotline.follow('Add a spec');
  await hotline.page.getByLabel('Name').fill('shop');
  await hotline.gives(good('3.2.0'));
  await hotline.page.route('**/api/v1/spec-uploads/*', (route) => route.abort());
  await hotline.press('Add the spec');
  await hotline.reads('The control plane does not answer');

  await hotline.page.unroute('**/api/v1/spec-uploads/*');
  await hotline.press('Add the spec');

  await hotline.sees('shop');
  await expect(hotline.rows()).toContainText(/^1Ready/);
});

test('a file that is too large is not sent', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Specs');
  await hotline.follow('Add a spec');
  await hotline.page.getByLabel('Name').fill('shop');
  await hotline.gives('#'.repeat(10 * 1024 * 1024 + 1));
  await hotline.press('Add the spec');

  await hotline.reads('This file is larger than 10 MiB.');
  await hotline.follow('Close');
  await hotline.reads('No specs yet.');
});

test('a viewer sees the specs and changes nothing', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', good('3.0.3'));
  await hotline.leaves();
  await hotline.as('viewer');
  await hotline.follow('Specs');
  await hotline.row('shop').getByRole('link').click();

  await hotline.sees('shop');
  await expect(hotline.page.getByRole('button', { name: 'Download the original' })).toBeVisible();
  await expect(hotline.page.getByRole('button', { name: 'New version' })).toHaveCount(0);
  await hotline.follow('Specs');
  await expect(hotline.page.getByRole('link', { name: 'Add a spec' })).toHaveCount(0);
  await hotline.open(`${new URL(hotline.page.url()).pathname}/00000000-0000-7000-8000-000000000000`);
  await hotline.sees('No such page');
});
