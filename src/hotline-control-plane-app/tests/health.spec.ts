import { expect, ownToSource, test, toSource } from './sut.ts';
import type { ProxySeries, Query } from '../src/read.ts';

const now = new Date('2026-12-25T09:30:20Z');
const day = 86_400_000;

// stepsOf are the starts of the steps of a question.
function stepsOf(query: Query): string[] {
  const steps: string[] = [];
  for (let at = Date.parse(query.from); at < Date.parse(query.until); at += query.stepSeconds * 1000) {
    steps.push(new Date(at).toISOString());
  }
  return steps;
}

// healthy is what a busy proxy with two ingresses tells of itself: each
// measure a line or two, a step at a time, and no memory limit.
function healthy(query: Query): ProxySeries[] {
  const [id = ''] = query.serviceInstanceIds;
  const line = (labels: Record<string, string> | undefined, value: number): ProxySeries => ({
    serviceInstanceId: id,
    ...(labels === undefined ? {} : { labels }),
    points: stepsOf(query).map((at) => ({ at, value })),
  });
  const lines: Record<Query['measure'], ProxySeries[]> = {
    requestsPerSecond: [],
    callsInProgress: [line({ 'hotline.ingress': 'connect' }, 4), line({ 'hotline.ingress': 'forward_proxy' }, 2)],
    slowestCallSeconds: [line({ 'hotline.ingress': 'connect' }, 0.25)],
    processorsInUse: [line(undefined, 0.5)],
    memoryUsedBytes: [line(undefined, 64 * 1024 * 1024)],
    memoryLimitBytes: [],
    appTLSFailures: [line({ 'error.type': 'certificate_unknown' }, 3)],
    recordsLost: [line({ 'hotline.exporter': 'http://collector:4318', 'hotline.drop.reason': 'queue_full' }, 12)],
    oldestWaitSeconds: [line({ 'hotline.exporter': 'http://collector:4318' }, 2)],
    certificateExpiry: [line({ 'hotline.certificate.use': 'proxy.tls' }, (now.getTime() + 12.5 * day) / 1000)],
    specChecksSkipped: [],
    panicsCaught: [],
    lastSentAt: [line(undefined, (now.getTime() - 20_000) / 1000)],
  };
  return lines[query.measure];
}

test('show the health of a proxy in its details, over the last hour', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  const asked = await hotline.sourceKnows(healthy);
  await hotline.page.clock.install({ time: now });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.row('app=checkout').getByRole('button').click();
  const health = hotline.page.getByRole('region', { name: 'Health' });

  await expect(health.getByRole('region', { name: 'Last data received' })).toContainText('Just now');
  await expect(health.getByRole('region', { name: 'Certificates' })).toContainText('proxy.tls12 days left');
  await expect(health.getByRole('region', { name: 'Oldest waiting record' })).toContainText('2 s');
  await expect(health.getByRole('img', { name: /^Calls in progress: / })).toHaveAttribute(
    'aria-label',
    'Calls in progress: connect last 4, forward proxy last 2',
  );
  await expect(health.getByRole('region', { name: 'Calls in progress' }).getByRole('listitem')).toHaveText([
    'connect4',
    'forward proxy2',
  ]);
  await expect(health.getByRole('region', { name: 'Memory' })).toContainText('No memory limit set.');
  await expect(health.getByRole('region', { name: 'Panics caught' })).toContainText('No data yet');
  await expect(health.getByRole('region', { name: 'TLS failures from apps' })).toContainText('certificate unknown3');
  await expect(health.getByRole('region', { name: 'Records lost' })).toContainText('queue full12');
  expect(asked.find(({ measure }) => measure === 'callsInProgress')).toMatchObject({
    from: '2026-12-25T08:30:00.000Z',
    until: '2026-12-25T09:30:00.000Z',
    stepSeconds: 60,
  });
  expect(asked.find(({ measure }) => measure === 'appTLSFailures')).toMatchObject({
    from: '2026-12-25T08:30:00.000Z',
    until: '2026-12-25T09:30:00.000Z',
    stepSeconds: 3600,
  });
});

test('show the time under the pointer, and the value of each line', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.sourceKnows(healthy);
  await hotline.page.clock.install({ time: now });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.row('app=checkout').getByRole('button').click();
  const chart = hotline.page.getByRole('region', { name: 'Calls in progress' });

  await chart.getByRole('img').hover();

  await expect(chart.locator('.tip')).toContainText('connect 4forward proxy 2');
});

test('ask for a point each 5 minutes over 3 days, and 15 over 30', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  const asked = await hotline.sourceKnows(healthy);
  await hotline.page.clock.install({ time: now });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.row('app=checkout').getByRole('button').click();

  await hotline.page.getByRole('button', { name: 'Custom' }).click();
  await hotline.page.getByRole('textbox', { name: 'From' }).fill('2026-12-22T09:30');
  await hotline.page.getByRole('button', { name: 'Show' }).click();
  await expect.poll(() => asked.find(({ stepSeconds }) => stepSeconds === 300)?.measure).toBeDefined();

  await hotline.page.getByRole('textbox', { name: 'From' }).fill('2026-11-26T09:30');
  await hotline.page.getByRole('button', { name: 'Show' }).click();
  await expect.poll(() => asked.find(({ stepSeconds }) => stepSeconds === 900)).toBeDefined();

  await hotline.page.getByRole('textbox', { name: 'From' }).fill('2026-11-01T09:30');
  await expect(hotline.page.getByText('The start is at most 30 days ago.')).toBeVisible();
  await expect(hotline.page.getByRole('button', { name: 'Show' })).toBeDisabled();
});

test('say there is no data yet in each chart, and why when the source does not answer', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.sourceRefuses(502, 'the observability source did not answer');
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.row('app=checkout').getByRole('button').click();
  const health = hotline.page.getByRole('region', { name: 'Health' });

  await expect(health.getByRole('region', { name: 'Calls in progress' })).toContainText(
    'The observability source did not answer.',
  );
  await expect(health.getByRole('region', { name: 'Last data received' })).toContainText('Not known');
  await expect(health.getByRole('region', { name: 'Certificates' })).toContainText(
    'Not knownThe observability source did not answer.',
  );
  await expect(health.getByRole('region', { name: 'Oldest waiting record' })).toContainText(
    'Not knownThe observability source did not answer.',
  );
});

// lastSent has the source's newest send of the proxy at a time.
function lastSent(at: string): (query: Query) => ProxySeries[] {
  return (query) =>
    query.measure === 'lastSentAt'
      ? [
          {
            serviceInstanceId: query.serviceInstanceIds[0] ?? '',
            // A point is the minute the send came in; its value is the send.
            points: [{ at: `${at.slice(0, 17)}00Z`, value: Date.parse(at) / 1000 }],
          },
        ]
      : [];
}

// A proxy sends each minute; at 9:30:20 a send is missing once it is more
// than 15 seconds late.
for (const [at, state, detail] of [
  ['2026-12-25T09:29:40Z', 'fine', 'Just now'],
  ['2026-12-25T09:29:00Z', 'warn', '1 minute ago'],
  ['2026-12-25T09:27:00Z', 'bad', '3 minutes ago'],
] as const) {
  test(`mark the last data ${state} when the newest send was at ${at.slice(11, 19)}, a send a minute`, async ({
    hotline,
  }) => {
    await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
    const asked = await hotline.sourceKnows(lastSent(at));
    await hotline.page.clock.install({ time: now });
    await hotline.as('viewer');
    await hotline.follow('Proxies');
    await hotline.row('app=checkout').getByRole('button').click();

    await expect(hotline.page.getByRole('region', { name: 'Last data received' })).toHaveClass(new RegExp(state));
    await expect(hotline.page.getByRole('region', { name: 'Last data received' })).toContainText(detail);
    expect(asked.find(({ measure }) => measure === 'lastSentAt')).toMatchObject({
      until: '2026-12-25T09:31:00.000Z',
    });
  });
}

test('say why the memory limit is not known, rather than that there is none', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.sourceKnows(healthy);
  await hotline.page.route('**/api/v1/queries', async (route) => {
    const body: unknown = route.request().postDataJSON();
    if (typeof body === 'object' && body !== null && Reflect.get(body, 'measure') === 'memoryLimitBytes') {
      await route.fulfill({ status: 502, json: { title: 'Refused', status: 502, detail: 'no answer' } });
      return;
    }
    await route.fallback();
  });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.row('app=checkout').getByRole('button').click();
  const memory = hotline.page.getByRole('region', { name: 'Memory' });

  await expect(memory).toContainText('The observability source did not answer.');
  await expect(memory).not.toContainText('No memory limit set.');
});

test('read how often the proxy sends from the config it runs', async ({ hotline }) => {
  await hotline.hasProxyConfig(
    'all',
    {},
    {
      listeners: { apps: { address: 'tcp://:8080' } },
      exporters: [toSource],
      telemetry: { otlp: { ...ownToSource.otlp, metricInterval: '0.5m' } },
    },
  );
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.sourceKnows(lastSent('2026-12-25T09:29:30Z'));
  await hotline.page.clock.install({ time: now });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.row('app=checkout').getByRole('button').click();

  await expect(hotline.page.getByRole('region', { name: 'Last data received' })).toHaveClass(/warn/, {
    timeout: 15_000,
  });
});

test('ask again soon for the config a proxy runs when it could not be read', async ({ hotline }) => {
  await hotline.hasProxyConfig(
    'all',
    {},
    {
      listeners: { apps: { address: 'tcp://:8080' } },
      exporters: [toSource],
      telemetry: { otlp: { ...ownToSource.otlp, metricInterval: '5m' } },
    },
  );
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.sourceKnows(lastSent('2026-12-25T09:27:20Z'));
  await hotline.versionsFailOnce();
  await hotline.page.clock.install({ time: now });
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.row('app=checkout').getByRole('button').click();
  const lastData = hotline.page.getByRole('region', { name: 'Last data received' });
  await expect(lastData).toHaveClass(/warn/, { timeout: 15_000 });

  await hotline.page.clock.fastForward(61_000);

  await expect(lastData).toHaveClass(/fine/);
});

test('say that the config a proxy runs sends none of its own health numbers', async ({ hotline }) => {
  await hotline.hasProxyConfig('all');
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.sourceKnows(healthy);
  await hotline.versionsSavedBeforeTelemetry();
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.row('app=checkout').getByRole('button').click();

  await expect(hotline.page.getByRole('region', { name: 'Health' }).getByRole('alert')).toContainText(
    "Its proxy config, all version 1, sends none of the proxy's own health numbers.",
  );
});

test('say nothing of the config of a proxy that could not use it, as it runs another one', async ({ hotline }) => {
  await hotline.hasProxyConfig('all');
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' }, 'a certificate file is not there');
  await hotline.sourceKnows(healthy);
  await hotline.versionsSavedBeforeTelemetry();
  await hotline.as('viewer');
  await hotline.follow('Proxies');
  await hotline.row('app=checkout').getByRole('button').click();
  const health = hotline.page.getByRole('region', { name: 'Health' });

  await expect(health.getByRole('region', { name: 'Last config' })).toContainText('Failed');
  await expect(health.getByRole('alert')).toHaveCount(0);
});
