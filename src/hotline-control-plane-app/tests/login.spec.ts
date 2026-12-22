import { expect, test } from './sut.ts';

test('a user logs in, stays logged in, and logs out', async ({ hotline }) => {
  await hotline.as('viewer');
  await hotline.reads(hotline.name);

  await hotline.page.reload();
  await hotline.sees('Proxies');
  await hotline.press('Log out');

  await hotline.sees('Log in');
  await hotline.reads('You are logged out.');
  await hotline.page.reload();
  await hotline.sees('Log in');
});

test('a wrong password is told, and the user can try again', async ({ hotline }) => {
  const person = await hotline.member('viewer');
  await hotline.open();

  await hotline.logIn({ ...person, password: 'wrong horse battery' });
  await hotline.reads('The email or the password is wrong.');
  await hotline.logIn(person);

  await hotline.sees('Proxies');
});

test('a page asked for before the login is shown after it', async ({ hotline }) => {
  await hotline.as('viewer');
  await hotline.follow('Tokens');
  await hotline.sees('Proxy tokens');
  const address = hotline.page.url();
  const person = await hotline.member('viewer');
  await hotline.page.context().clearCookies();

  await hotline.open(address);
  await hotline.logIn(person);

  await hotline.sees('Proxy tokens');
});

test('a session that ends sends the user to the login, which leads back', async ({ hotline }) => {
  const person = await hotline.as('viewer');

  await hotline.page.context().clearCookies();
  await hotline.follow('Tokens');
  await hotline.reads('Your session has ended. Log in again.');
  await hotline.logIn(person);

  await hotline.sees('Proxy tokens');
});

test('the login never leads to another site', async ({ hotline }) => {
  const person = await hotline.member('viewer');

  await hotline.open('/login?ended#//elsewhere.example/proxies');
  await hotline.logIn(person);

  await hotline.sees('Proxies');
});

test('the login loads without the rest of the app', async ({ hotline }) => {
  const scripts: number[] = [];
  hotline.page.on('response', async (response) => {
    if (response.request().resourceType() === 'script') scripts.push((await response.body()).length);
  });

  await hotline.open();
  await hotline.sees('Log in');
  await hotline.page.waitForLoadState('networkidle');

  expect(scripts.reduce((sum, size) => sum + size, 0)).toBeLessThan(15_000);
});

test('someone new joins with an invitation, once', async ({ hotline }) => {
  const { token, email } = await hotline.invited('viewer');

  await hotline.open(`/invitation#${token}`);
  await hotline.sees(`Join ${hotline.name}`);
  await hotline.reads(email);
  await hotline.page.getByLabel('Choose a password').fill('a password quite new');
  await hotline.press('Join');

  await hotline.sees('Proxies');
  expect(hotline.page.url()).not.toContain(token);
  await hotline.open(`/invitation#${token}`);
  await hotline.reads(/This link was used already/);
});

test('a user who joins while the login fails is sent to it, as the invitation is used up', async ({ hotline }) => {
  const { token } = await hotline.invited('viewer');
  await hotline.page.route('**/api/v1/session', (route) => route.abort());

  await hotline.open(`/invitation#${token}`);
  await hotline.page.getByLabel('Choose a password').fill('a password quite new');
  await hotline.press('Join');

  await hotline.reads('You joined. Log in now.');
});

test('a link leaves nothing in the address bar, and has to be opened again after a reload', async ({ hotline }) => {
  const { token } = await hotline.invited('viewer');

  await hotline.open(`/invitation#${token}`);
  await hotline.sees(`Join ${hotline.name}`);
  expect(hotline.page.url()).not.toContain(token);
  await hotline.page.reload();
  await hotline.reads(/Open your link again/);
  await hotline.open(`/invitation#${token}`);

  await hotline.sees(`Join ${hotline.name}`);
});

test('a page without encryption says why a login does not last', async ({ hotline }) => {
  await hotline.page.addInitScript('Object.defineProperty(window, "isSecureContext", { value: false })');

  await hotline.open();

  await hotline.reads(/Open this page with https/);
});

test('a user joins another organization with the password they have', async ({ hotline }) => {
  const { token } = await hotline.invited('viewer', 'eva@acme.example');

  await hotline.open(`/invitation#${token}`);
  await hotline.page.getByLabel('Your password').fill('wrong horse battery');
  await hotline.press('Join');
  await hotline.reads('The password is wrong.');
  await hotline.page.getByLabel('Your password').fill('correct horse battery');
  await hotline.press('Join');

  await hotline.sees('Proxies');
  await hotline.page.getByLabel('Organization').selectOption(hotline.name);
  await hotline.reads('No proxies yet');
});

test('a member sets a new password with a link', async ({ hotline }) => {
  const person = await hotline.member('viewer');
  const token = await hotline.passwordLinkFor(person);

  await hotline.open(`/password#${token}`);
  await hotline.page.getByLabel('New password').fill('a password quite new');
  await hotline.press('Set the password');
  await hotline.reads(/You have a new password/);
  await hotline.follow('Log in');
  await hotline.logIn({ ...person, password: 'a password quite new' });

  await hotline.sees('Proxies');
});

test('a control plane that does not answer is told, and tried again', async ({ hotline }) => {
  await hotline.as('viewer');
  await hotline.page.route('**/api/v1/me', (route) => route.abort());
  await hotline.open();
  await hotline.reads('The control plane does not answer. Check your connection.');

  await hotline.page.unroute('**/api/v1/me');
  await hotline.press('Try again');

  await hotline.sees('Proxies');
});

test('an answer that is not what the API promises is told, not shown', async ({ hotline }) => {
  await hotline.as('viewer');
  await hotline.page.route('**/api/v1/me', (route) => route.fulfill({ json: { id: 7 } }));

  await hotline.open();

  await hotline.reads(/The control plane answered with number in place of a text/);
});

for (const path of ['/nowhere', '/organizations/0197f3a0-0000-7000-8000-000000000001/proxies']) {
  test(`${path} is no page for a user it is not for`, async ({ hotline }) => {
    await hotline.as('viewer');

    await hotline.open(path);
    await hotline.sees('No such page');
    await hotline.follow('Go to your proxies');

    await hotline.sees('Proxies');
  });
}
