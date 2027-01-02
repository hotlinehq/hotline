import { expect, test } from './sut.ts';

test('those that need somebody have a tab of their own, and say what is wrong', async ({ hotline }) => {
  const token = await hotline.token('prod', { env: 'prod' });
  await hotline.proxyConnects(token, { env: 'prod', app: 'checkout' });
  await hotline.proxyConnects(token, { env: 'dev' });
  await hotline.proxyConnects(
    token,
    { env: 'prod', app: 'billing' },
    'admin: listen tcp :8081: bind: address already in use',
  );
  await hotline.as('viewer');
  await hotline.follow('Proxies');

  await expect(hotline.rows()).toHaveCount(3);
  await expect(hotline.page.getByRole('button', { name: /Need attention/ })).toContainText('2');
  await hotline.page.getByRole('button', { name: /Need attention/ }).click();
  await expect(hotline.rows()).toHaveCount(2);

  await hotline.page.getByRole('button', { name: /app=billing/ }).click();
  await hotline.reads(/address already in use/);
  await hotline.reads(/two of them cannot run on one machine/);
  await hotline.page.getByRole('button', { name: /Refused/ }).click();
  await hotline.reads(/Its tags are not those its token asks for/);
});

test('come 50 to a page, with the next and the previous one', async ({ hotline }) => {
  const token = await hotline.token('all');
  for (let i = 0; i < 51; i++) {
    // One after the other, so that their order is the order they came in.
    // oxlint-disable-next-line no-await-in-loop
    await hotline.proxyConnects(token, { number: String(i) });
  }
  await hotline.as('viewer');
  await hotline.follow('Proxies');

  await expect(hotline.rows()).toHaveCount(50);
  await expect(hotline.page.getByRole('button', { name: 'Previous' })).toBeDisabled();
  await hotline.press('Next');
  await expect(hotline.rows()).toHaveCount(1);
  await expect(hotline.rows()).toContainText('number=50');
  await expect(hotline.page.getByRole('button', { name: 'Next' })).toBeDisabled();
  await hotline.press('Previous');
  await expect(hotline.rows()).toHaveCount(50);
  await expect(hotline.page.getByRole('button', { name: /All/ })).toContainText('51');

  const { promise: answered, resolve: answer } = Promise.withResolvers<void>();
  await hotline.page.route(/view=notConnected/, async (route) => {
    await answered;
    await route.continue();
  });
  await hotline.page.getByRole('button', { name: /Not connected/ }).click();
  await expect(hotline.page.getByRole('button', { name: 'Next' }), 'not the next of All').toHaveCount(0);
  await expect(hotline.rows()).toHaveCount(0);
  answer();
  await hotline.reads('No proxy fits.');
});

test('take a search of at most 200 letters', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { env: 'prod' });
  await hotline.as('viewer');
  await hotline.follow('Proxies');

  await hotline.page.getByRole('searchbox').fill('a'.repeat(250));
  await expect(hotline.page.getByRole('searchbox')).toHaveValue('a'.repeat(200));
  await hotline.reads('No proxy fits.');
});

test('say in the list which version each one runs', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { env: 'prod' });
  await hotline.as('viewer');
  await hotline.follow('Proxies');

  await expect(hotline.page.locator('.proxies .names')).toContainText('Version');
  await expect(hotline.rows().getByRole('button')).toContainText('0.9.0');
});

test('say how their telemetry names them', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { env: 'prod' });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.rows().getByRole('button').click();

  await hotline.reads(/^service\.instance\.id=[0-9a-f-]{36}$/);
});

test('say which Go they were built with', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { env: 'prod' });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.rows().getByRole('button').click();

  await hotline.reads('go1.27.4');
});

test('say which proxy config they run, and when it is gone', async ({ hotline }) => {
  await hotline.hasProxyConfig('production', { env: 'prod' });
  await hotline.proxyConnects(await hotline.token('all'), { env: 'prod' });
  await hotline.as('admin');
  await hotline.follow('Proxies');
  await expect(hotline.rows()).toContainText('Running');
  await hotline.rows().getByRole('button').click();

  await hotline.follow('production, version 1');
  await hotline.sees('production');
  await hotline.press('Delete');
  await hotline.press('Delete the proxy config');
  await hotline.sees('Proxy configs');
  await hotline.follow('Proxies');

  await expect(hotline.rows()).toContainText('Orphaned', { timeout: 15_000 });
  await expect(hotline.page.getByRole('button', { name: /Need attention/ })).toContainText('1');
  await hotline.rows().getByRole('button').click();
  await hotline.reads('Deleted, version 1');
  await hotline.reads(/It goes on with the last one it took/);
});

test('load in a tab nobody looks at yet, and again once somebody does', async ({ hotline }) => {
  const token = await hotline.token('prod');
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.page.addInitScript('Object.defineProperty(document, "hidden", { value: true, writable: true })');

  await hotline.page.reload();
  await hotline.reads('No proxies yet');
  await hotline.proxyConnects(token);
  await hotline.page.waitForTimeout(6000);
  await expect(hotline.rows()).toHaveCount(0);
  await hotline.page.evaluate('document.hidden = false; document.dispatchEvent(new Event("visibilitychange"))');

  await expect(hotline.rows()).toHaveCount(1);
});

test('are found by tag, and a new one shows up by itself', async ({ hotline }) => {
  const token = await hotline.token('all');
  await hotline.proxyConnects(token, { env: 'prod', app: 'checkout' });
  await hotline.proxyConnects(token, { env: 'dev', app: 'checkout' });
  await hotline.as('viewer');
  await hotline.follow('Proxies');

  await hotline.page.getByRole('searchbox').fill('checkout env=dev');
  await expect(hotline.rows()).toHaveCount(1);
  await hotline.page.getByRole('searchbox').fill('billing');
  await hotline.reads('No proxy fits.');
  await hotline.proxyConnects(token, { env: 'dev', app: 'billing' });

  await expect(hotline.rows()).toContainText(['app=billing'], { timeout: 10_000 });
});

test('fit the screen', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { [`a${'long'.repeat(20)}name`]: 'value'.repeat(30) });
  await hotline.as('admin');
  await hotline.follow('Proxies');
  await hotline.rows().getByRole('button').click();

  const tooWide = await hotline.page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);

  expect(tooWide).toBeLessThanOrEqual(0);
});

test('show the requests a second of each over the last hour, asked once for the page', async ({ hotline }) => {
  const token = await hotline.token('all');
  await hotline.proxyConnects(token, { app: 'checkout' });
  await hotline.proxyConnects(token, { app: 'billing' });
  const asked = await hotline.sourceAnswers((minute) => minute.getUTCMinutes() + 10);
  await hotline.page.clock.install({ time: new Date('2026-12-25T09:30:20Z') });
  await hotline.as('viewer');
  await hotline.follow('Proxies');

  await expect(hotline.row('app=checkout')).toContainText('39/s');
  await expect(hotline.row('app=billing').locator('svg.rate')).toHaveAttribute(
    'aria-label',
    'Requests a second in the last hour: now 39, at most 69',
  );
  expect(asked).toHaveLength(1);
  expect(asked[0]).toMatchObject({
    measure: 'requestsPerSecond',
    from: '2026-12-25T08:30:00.000Z',
    until: '2026-12-25T09:30:00.000Z',
    stepSeconds: 60,
  });
  expect(asked[0]?.serviceInstanceIds).toHaveLength(2);
});

test('ask each minute only for the new minutes, and the two before them again', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  const asked = await hotline.sourceAnswers((minute) => {
    if (minute.getUTCHours() === 8 && minute.getUTCMinutes() === 45) return 80;
    return minute.getUTCMinutes() === 30 ? 50 : 5;
  });
  await hotline.page.clock.install({ time: new Date('2026-12-25T09:30:20Z') });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await expect(hotline.row('app=checkout')).toContainText('5/s');

  await hotline.page.clock.runFor(60_000);

  await expect(hotline.row('app=checkout').locator('svg.rate')).toHaveAttribute(
    'aria-label',
    'Requests a second in the last hour: now 50, at most 80',
  );
  expect(asked).toHaveLength(2);
  expect(asked[1]).toMatchObject({ from: '2026-12-25T09:28:00.000Z', until: '2026-12-25T09:31:00.000Z' });
});

test('ask the whole hour at once for a proxy that comes, and keep the charts of the others', async ({ hotline }) => {
  const token = await hotline.token('all');
  await hotline.proxyConnects(token, { app: 'checkout' });
  const asked = await hotline.sourceAnswers(() => 7);
  await hotline.page.clock.install({ time: new Date('2026-12-25T09:30:20Z') });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await expect(hotline.row('app=checkout')).toContainText('7/s');

  await hotline.proxyConnects(token, { app: 'billing' });
  await hotline.page.clock.runFor(5_000);

  await expect(hotline.row('app=billing')).toContainText('7/s');
  await expect(hotline.row('app=checkout')).toContainText('7/s');
  expect(asked).toHaveLength(2);
  expect(asked[1]?.from).toBe('2026-12-25T08:30:00.000Z');
  expect(asked[1]?.serviceInstanceIds).toHaveLength(2);
});

test('break the line at a minute without a point, and say when a proxy sent nothing', async ({ hotline }) => {
  const token = await hotline.token('all');
  await hotline.proxyConnects(token, { app: 'checkout' });
  await hotline.proxyConnects(token, { app: 'billing' });
  await hotline.sourceAnswers((minute, proxy) => (proxy === 0 || minute.getUTCMinutes() === 0 ? undefined : 3));
  await hotline.page.clock.install({ time: new Date('2026-12-25T09:30:20Z') });
  await hotline.as('viewer');
  await hotline.follow('Proxies');

  await expect(hotline.rows().filter({ hasText: 'Nothing sent' })).toHaveCount(1);
  const path = hotline.rows().locator('svg.rate path');
  await expect(path).toHaveAttribute('d', /^M[^M]*M[^M]*$/);
});

test('say there is no data, and why once, when the observability source does not answer', async ({ hotline }) => {
  const token = await hotline.token('all');
  await hotline.proxyConnects(token, { app: 'checkout' });
  await hotline.proxyConnects(token, { app: 'billing' });
  await hotline.sourceRefuses(502, 'the observability source did not answer');
  await hotline.as('viewer');
  await hotline.follow('Proxies');

  await expect(hotline.rows().filter({ hasText: 'No data' })).toHaveCount(2);
  await expect(hotline.page.getByRole('alert')).toHaveText('The observability source did not answer.');
});

test('show the chart again, and no reason, once the observability source answers again', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.sourceAnswers(() => 7);
  await hotline.sourceRefuses(502, 'the observability source did not answer', 1);
  await hotline.page.clock.install({ time: new Date('2026-12-25T09:30:20Z') });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await expect(hotline.row('app=checkout')).toContainText('No data');

  await hotline.page.clock.runFor(60_000);

  await expect(hotline.row('app=checkout')).toContainText('7/s');
  await expect(hotline.page.getByRole('alert')).toHaveCount(0);
});

test('show a late count of the minute under the pointer as soon as it comes', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  let late = false;
  await hotline.sourceAnswers(() => (late ? 9 : 4));
  await hotline.page.clock.install({ time: new Date('2026-12-25T09:30:20Z') });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline
    .row('app=checkout')
    .locator('svg.rate')
    .hover({ position: { x: 99, y: 12 } });
  await expect(hotline.row('app=checkout')).toContainText(/\d{1,2}:\d{2}.*4\/s/);

  late = true;
  await hotline.page.clock.runFor(60_000);

  await expect(hotline.row('app=checkout')).toContainText(/\d{1,2}:\d{2}.*9\/s/);
});

test('say why there is no data when the organization has no observability source', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.sourceRefuses(409, 'the organization has no observability source');
  await hotline.as('viewer');
  await hotline.follow('Proxies');

  await expect(hotline.row('app=checkout')).toContainText('No data');
  await expect(hotline.page.getByRole('alert')).toHaveText('The organization has no observability source.');
});

test('show the time and amount of a minute under the pointer, within the line', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.sourceAnswers(() => 123_456);
  await hotline.as('admin');
  await hotline.follow('Proxies');
  const chart = hotline.row('app=checkout').locator('svg.rate');

  await chart.hover({ position: { x: 50, y: 12 } });

  await expect(hotline.row('app=checkout')).toContainText(/\d{1,2}:\d{2}.*123K\/s/);
  const tooWide = await hotline.page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  expect(tooWide).toBeLessThanOrEqual(0);
});

test('ask the observability source of the control plane', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.as('viewer');
  const answered = hotline.page.waitForResponse('**/api/v1/queries');
  await hotline.follow('Proxies');

  expect((await answered).status()).toBe(200);
  await expect(hotline.row('app=checkout')).not.toContainText('No data');
});
