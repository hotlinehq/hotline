import { expect, test } from './sut.ts';
import type { Hotline } from './sut.ts';

const shop = `openapi: 3.2.0
info: { title: Shop, version: '1', description: 'See <img src=x onerror="alert(1)"> [the shop](https://shop.example/help) [and here](/help).' }
servers: [{ url: 'https://api.shop.example' }]
paths:
  /orders:
    get:
      summary: List the orders
      responses: { '200': { description: The orders. } }
`;

const waits = (hotline: Hotline, words: string): Promise<void> =>
  expect(hotline.page.getByRole('status').filter({ hasText: words })).toBeVisible();

test('the documentation of a version is made in the browser, and the page says so meanwhile', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', shop);
  const file = Promise.withResolvers<undefined>();
  await hotline.page.route('**/api/v1/spec-downloads/*', async (route) => {
    await file.promise;
    await route.continue();
  });
  await hotline.follow('See the documentation');

  await hotline.sees('shop, version 1');
  await waits(hotline, 'Getting the file…');
  file.resolve(undefined);
  await expect(hotline.documentation().getByRole('heading', { name: /^Shop/ })).toBeVisible();
  await expect(hotline.documentation().getByText('/orders').first()).toBeVisible();
  await expect(hotline.page.getByText(/Getting the file|Generating the preview/)).toHaveCount(0);
  await hotline.follow('All versions');
  await hotline.sees('shop');
});

test('the documentation has no way to the app, and its links open beside it', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', shop);
  await hotline.follow('See the documentation');
  const link = hotline.documentation().getByRole('link', { name: 'the shop' });
  await expect(link).toBeVisible();

  const reached = await link.evaluate(async () => {
    const reach: string[] = [];
    try {
      reach.push(`cookie ${document.cookie}`);
    } catch {
      // It has none.
    }
    try {
      reach.push(window.parent.document.title);
    } catch {
      // It cannot look at the app.
    }
    return [...reach, window.origin];
  });
  expect(reached).toEqual(['null']);

  await hotline.page.context().route('https://shop.example/**', (route) => route.fulfill({ body: 'help' }));
  const [beside] = await Promise.all([hotline.page.waitForEvent('popup'), link.click()]);
  await expect(beside.getByText('help')).toBeVisible();
  await hotline.documentation().getByRole('link', { name: 'and here' }).click();
  await expect(link).toBeVisible();
  await hotline.sees('shop, version 1');
});

test('a file that no documentation can be made from is told', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('nothing', 'just: words');
  await hotline.follow('See the documentation');
  await hotline.reads('The preview could not be made from this file.');

  await hotline.hasSpec('apart', shop.replace('{ description: The orders. }', "{ $ref: 'other.yaml' }"));
  await hotline.follow('See the documentation');
  await hotline.reads('cannot be joined into one');
});

test('a preview that does not start is told', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', shop);
  await hotline.page.route('**/assets/documentation-*.js', (route) => route.abort());
  await hotline.follow('See the documentation');
  await hotline.reads('The preview did not start. Load the page again.');
});

test('a viewer sees the documentation, and a version that is not there has none', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', shop);
  await hotline.follow('See the documentation');
  await hotline.sees('shop, version 1');
  const { pathname } = new URL(hotline.page.url());
  await hotline.leaves();
  await hotline.as('viewer');

  await hotline.open(pathname);
  await expect(hotline.documentation().getByRole('heading', { name: /^Shop/ })).toBeVisible();
  await hotline.open(pathname.replace(/[^/]+$/, '00000000-0000-7000-8000-000000000000'));
  await hotline.sees('No such page');
});
