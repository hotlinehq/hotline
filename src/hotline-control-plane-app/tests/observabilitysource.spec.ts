import { expect, test } from './sut.ts';

test('is the one in memory in the demo, which a viewer sees and cannot change', async ({ hotline }) => {
  await hotline.as('viewer');
  await hotline.follow('Observability');

  await hotline.sees('Observability source');
  await hotline.reads('Kept in memory');
  await expect(hotline.page.getByRole('region', { name: 'the push address' })).toHaveText('http://127.0.0.1:4322');
  await expect(hotline.page.getByRole('button', { name: 'Set up your own' })).toHaveCount(0);
});

test('is set up by hand once each part answers, and then asked for the charts', async ({ hotline }) => {
  await hotline.proxyConnects(await hotline.token('all'), { app: 'checkout' });
  await hotline.as('admin');
  await hotline.follow('Observability');
  await hotline.press('Set up your own');

  await hotline.fillsSource({ token: 'glc_demo' });
  await hotline.press('Test and save');

  await hotline.reads('Your proxies send here');
  await expect(hotline.page.getByRole('region', { name: 'the push address' })).toHaveText(
    'https://otlp.acme.example/otlp',
  );
  await hotline.reads('As user 123456');
  await expect(hotline.page.getByText('With the token alone')).toHaveCount(2);
  await hotline.follow('Proxies');
  await expect(hotline.row('app=checkout')).toContainText('No data');
  await hotline.reads('The observability source did not answer.');
});

test('says which part refuses the token, and keeps the one before', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Observability');
  await hotline.press('Set up your own');

  await hotline.fillsSource({ token: 'wrong' });
  await hotline.press('Test and save');

  await hotline.reads('metrics: it refuses the user and token');
  await hotline.page.reload();
  await hotline.reads('Kept in memory');
});

test('is filled in from a stack of Grafana Cloud, then tested and saved', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Observability');
  await hotline.press('Set up your own');

  await hotline.looksUpStack('demo', 'glc_demo');

  const backend = 'http://127.0.0.1:8091/demo/backend';
  await expect(hotline.page.getByRole('textbox', { name: 'Push address' })).toHaveValue(
    'https://otlp.demo.example/otlp',
  );
  await expect(hotline.page.getByLabel('Metrics address')).toHaveValue(`${backend}/api/prom`);
  await expect(hotline.page.getByLabel('Traces address')).toHaveValue(`${backend}/tempo`);
  await expect(hotline.page.getByLabel('Logs user')).toHaveValue('456');
  await hotline.page.getByLabel('Logs user').fill('4567');
  await hotline.page.getByRole('radio', { name: /^From Grafana Cloud/ }).check();
  await hotline.page.getByRole('radio', { name: /^By hand/ }).check();
  await expect(hotline.page.getByLabel('Logs user'), 'what was typed stays').toHaveValue('4567');
  await hotline.page.getByLabel('Logs user').fill('456');
  await hotline.press('Test and save');
  await hotline.reads('Your proxies send here');
  await hotline.reads('As user 789');
});

test('says when Grafana Cloud has no such stack, or refuses the token', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Observability');
  await hotline.press('Set up your own');

  await hotline.looksUpStack('bolt', 'glc_demo');
  await hotline.reads('no stack of Grafana Cloud has this name, or the token may not read it');
  await hotline.page.getByRole('radio', { name: /^By hand/ }).check();
  await hotline.page.getByRole('radio', { name: /^From Grafana Cloud/ }).check();
  await expect(hotline.page.getByLabel('Stack', { exact: true }), 'what was typed stays').toHaveValue('bolt');
  await expect(hotline.page.getByLabel('Grafana Cloud token')).toHaveValue('glc_demo');
  await hotline.looksUpStack('demo', 'wrong');
  await hotline.reads('this is no token that Grafana Cloud knows');
});

test('an answer of Grafana Cloud that comes after the admin went on by hand changes nothing', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Observability');
  await hotline.press('Set up your own');
  const answered = Promise.withResolvers<void>();
  const asked = new Promise<void>((resolve) => {
    void hotline.page.route('**/api/v1/observability-source/grafana-cloud', async (route) => {
      resolve();
      const response = await route.fetch();
      await answered.promise;
      await route.fulfill({ response });
    });
  });

  await hotline.looksUpStack('demo', 'glc_demo');
  await asked;
  await expect(hotline.page.getByLabel('Grafana Cloud token'), 'it is not changed while it is asked').toBeDisabled();
  await hotline.page.getByRole('radio', { name: /^By hand/ }).check();
  await hotline.page.getByLabel('Logs address').fill('https://loki.acme.example');
  const late = hotline.page.waitForResponse('**/api/v1/observability-source/grafana-cloud');
  answered.resolve();
  await late;
  // The page reads the answer after it comes: give it a few frames to.
  await hotline.page.evaluate(
    async () =>
      new Promise((resolve) => {
        setTimeout(() => requestAnimationFrame(() => requestAnimationFrame(resolve)), 100);
      }),
  );

  await expect(hotline.page.getByLabel('Logs address')).toHaveValue('https://loki.acme.example');
  await expect(hotline.page.getByLabel('Metrics address')).toHaveValue('');
});
