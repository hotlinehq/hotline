import { expect, test } from './sut.ts';

const first = `openapi: 3.1.0
info: { title: Shop, version: '1' }
paths:
  /orders:
    post:
      description: Packed within an hour.
      requestBody:
        content:
          application/json:
            schema: { $ref: '#/components/schemas/Order' }
      responses: { '200': { description: The order. } }
components:
  schemas:
    Order: { type: object, properties: { item: { type: string } } }
`;
const second = first.replace('within an hour', 'within two hours');
const third = second.replace('properties: {', 'required: [country], properties: { country: { type: string },');

test('what changed since the version before is told, and since an older one', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', first);
  await expect(hotline.page.getByRole('link', { name: 'What changed' })).toHaveCount(0);
  await hotline.hasNextVersion(second, 2);
  await hotline.hasNextVersion(third, 3);

  await hotline.follow('What changed');
  await hotline.sees('shop: version 3 compared with version 2');
  await hotline.reads('1 change, 1 of them breaking');
  await expect(hotline.rows()).toHaveCount(1);
  await expect(hotline.rows()).toContainText(/Yes.*country.*the field was added, and is required.*POST \/orders/s);

  await hotline.page.getByLabel('Compare with').selectOption('Version 1');
  await hotline.sees('shop: version 3 compared with version 1');
  await hotline.reads('2 changes, 1 of them breaking');
  await expect(hotline.rows().last()).toContainText(/No.*description changed.*within an hour.*within two hours/s);
  await hotline.page.reload();
  await hotline.sees('shop: version 3 compared with version 1');

  await hotline.follow('All versions');
  await hotline.sees('shop');
});

test('a comparison that takes long says so, and one of the same file finds nothing', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', first);
  await hotline.hasNextVersion(first, 2);
  const compared = Promise.withResolvers<undefined>();
  await hotline.page.route('**/differences?*', async (route) => {
    await compared.promise;
    await route.continue();
  });
  await hotline.follow('What changed');

  await hotline.reads('Comparing the versions…');
  compared.resolve(undefined);
  await hotline.reads('Nothing changed.');
  await expect(hotline.rows()).toHaveCount(0);
});

test('a long list of changes and of calls is told in part', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', first);
  await hotline.hasNextVersion(second, 2);
  await hotline.page.route('**/differences?*', (route) =>
    route.fulfill({
      json: {
        total: 2400,
        breaking: 0,
        differences: [{ kind: 'removed', breaking: false, text: 'gone', calls: ['GET /a', 'GET /b'], callCount: 214 }],
      },
    }),
  );
  await hotline.follow('What changed');

  await hotline.reads('2,400 changes, none of them breaking. The first 1 are listed.');
  await expect(hotline.rows()).toContainText(/GET \/a\s+GET \/b\s+and 212 more/);
});

test('versions that cannot be compared are told, and one that is not there has no page', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.hasSpec('shop', first);
  await hotline.hasNextVersion(second, 2);
  await hotline.page.route('**/differences?*', (route) =>
    route.fulfill({
      status: 409,
      contentType: 'application/problem+json',
      json: { title: 'Conflict', status: 409, detail: 'the versions cannot be compared: too much' },
    }),
  );
  await hotline.follow('What changed');
  await hotline.reads('the versions cannot be compared: too much');

  const { pathname } = new URL(hotline.page.url());
  await hotline.open(pathname.replace(/[^/]+$/, '00000000-0000-7000-8000-000000000000'));
  await hotline.sees('No such page');

  await hotline.open(pathname.replace(/\/changes\/.*/, ''));
  await hotline.hasNextVersion('just: words', 3);
  await expect(hotline.page.getByRole('link', { name: 'What changed' })).toHaveCount(0);
});
