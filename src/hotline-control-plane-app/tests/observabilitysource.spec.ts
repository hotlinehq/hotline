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
