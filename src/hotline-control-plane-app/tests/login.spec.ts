import { expect, test } from './sut.ts';

test('a user logs in, stays logged in, and logs out', async ({ hotline }) => {
  await hotline.as('viewer');
  await hotline.reads(hotline.name);

  await hotline.page.reload();
  await hotline.sees('Integrations');
  await hotline.press('Log out');

  await hotline.sees('Log in');
  await hotline.reads('You are logged out.');
  await hotline.page.reload();
  await hotline.sees('Log in');
});

test('a wrong password is told, and the user can try again', async ({ hotline }) => {
  const user = await hotline.member('viewer');
  await hotline.open();

  await hotline.logIn({ ...user, password: 'wrong horse battery' });
  await hotline.reads('The email or the password is wrong.');
  await hotline.logIn(user);

  await hotline.sees('Integrations');
});

test('a page asked for before the login is shown after it', async ({ hotline }) => {
  await hotline.as('viewer');
  await hotline.follow('Tokens');
  await hotline.sees('Proxy tokens');
  const address = hotline.page.url();
  const user = await hotline.member('viewer');
  await hotline.page.context().clearCookies();

  await hotline.open(address);
  await hotline.logIn(user);

  await hotline.sees('Proxy tokens');
});

test('a session that ends sends the user to the login, which leads back', async ({ hotline }) => {
  const user = await hotline.as('viewer');

  await hotline.page.context().clearCookies();
  await hotline.follow('Tokens');
  await hotline.reads('Your session has ended. Log in again.');
  await hotline.logIn(user);

  await hotline.sees('Proxy tokens');
});

for (const address of [
  '/login?ended#//elsewhere.example/x',
  '/login#/.//elsewhere.example/x',
  '/login#http://127.0.0.1:8091//elsewhere.example/x',
  '/login#https://elsewhere.example/x',
]) {
  test(`the login never leads to another site: ${address}`, async ({ hotline }) => {
    const user = await hotline.member('viewer');

    await hotline.open(address);
    await hotline.logIn(user);
    await hotline.page.getByRole('button', { name: 'Log out' }).waitFor();

    expect(new URL(hotline.page.url()).host).toBe('127.0.0.1:8091');
  });
}

test('the login never leads to another site: from an address with two slashes', async ({ hotline }) => {
  const user = await hotline.member('viewer');
  // The page is given out as the control plane does it, which the demo's own addresses do not allow.
  await hotline.page.route('**//elsewhere.example/x', async (route) => {
    await route.fulfill({ response: await route.fetch({ url: 'http://127.0.0.1:8091/login' }) });
  });

  await hotline.open('http://127.0.0.1:8091//elsewhere.example/x');
  await hotline.logIn(user);
  await hotline.page.waitForLoadState();

  expect(new URL(hotline.page.url()).host).toBe('127.0.0.1:8091');
});

test('the login does not lead to itself', async ({ hotline }) => {
  const user = await hotline.member('viewer');

  await hotline.open('/login#/login');
  await hotline.logIn(user);

  await hotline.sees('Integrations');
});

test('a call that hangs does not keep a user from logging out', async ({ hotline }) => {
  await hotline.as('viewer');
  await hotline.page.route('**/members', () => undefined);
  await hotline.follow('Users');

  await hotline.press('Log out');

  await hotline.reads('You are logged out.');
});

test('the login loads without the rest of the app', async ({ hotline }) => {
  const scripts: number[] = [];
  hotline.page.on('response', async (response) => {
    if (response.request().resourceType() === 'script') scripts.push((await response.body()).length);
  });

  await hotline.open();
  await hotline.sees('Log in');
  await hotline.page.waitForLoadState('networkidle');

  expect(scripts.reduce((sum, size) => sum + size, 0)).toBeLessThan(22_000);
});

test('someone new joins with an invitation, once', async ({ hotline }) => {
  const { token, email } = await hotline.invited('viewer');

  await hotline.open(`/invitation#${token}`);
  await hotline.sees(`Join ${hotline.name}`);
  await hotline.reads(email);
  await hotline.page.getByLabel('Choose a password').fill('a password quite new');
  await hotline.press('Join');

  await hotline.sees('Integrations');
  expect(hotline.page.url()).not.toContain(token);
  await hotline.open(`/invitation#${token}`);
  await hotline.reads(/This link was used already/);
});

test('someone new joins with Google, and logs in with it later', async ({ hotline }) => {
  const { token, email } = await hotline.invited('viewer', hotline.newGmail());

  await hotline.open(`/invitation#${token}`);
  await hotline.logInWithGoogle(email);
  await hotline.sees('Integrations');
  expect(hotline.page.url()).not.toContain('code=');
  await hotline.follow('Tokens');
  await hotline.sees('Proxy tokens');
  const address = hotline.page.url();
  await hotline.page.context().clearCookies();
  await hotline.open(address);
  await hotline.logInWithGoogle(email);

  await hotline.sees('Proxy tokens');
});

test('a stranger does not get in with Google', async ({ hotline }) => {
  await hotline.open();

  await hotline.logInWithGoogle(hotline.newGmail());

  await hotline.reads('There is no user with this email: ask an admin to invite you.');
  await hotline.follow('Try again');
  await hotline.sees('Log in');
});

test('an invitation can be tried again after the wrong Google account', async ({ hotline }) => {
  const { token, email } = await hotline.invited('viewer', hotline.newGmail());
  await hotline.open(`/invitation#${token}`);

  await hotline.logInWithGoogle(hotline.newGmail());
  await hotline.reads(/The invitation is for another email/);
  await hotline.follow('Try again');
  await hotline.logInWithGoogle(email);

  await hotline.sees('Integrations');
});

test('a login with Google that this tab did not start asks nobody', async ({ hotline }) => {
  let isAsked = false;
  hotline.page.on('request', (request) => {
    isAsked ||= request.url().endsWith('/api/v1/google-session');
  });

  await hotline.open('/login/callback?state=made-up&code=made-up');

  await hotline.reads('This login was not started in this tab. Start it again.');
  expect(isAsked).toBe(false);
});

test('a user who goes back from Google can start again', async ({ hotline }) => {
  const { token, email } = await hotline.invited('viewer', hotline.newGmail());
  await hotline.open(`/invitation#${token}`);
  await hotline.press('Sign in with Google');
  await hotline.page.getByLabel('Google email').waitFor();

  await hotline.open('/login/callback?error=access_denied');
  await hotline.reads('You did not finish the login with Google.');
  await hotline.follow('Try again');
  await hotline.logInWithGoogle(email);

  await hotline.sees('Integrations');
});

test('the Google button works again after the Back button', async ({ hotline }) => {
  await hotline.open();
  await hotline.press('Sign in with Google');
  await hotline.page.getByLabel('Google email').waitFor();

  await hotline.page.goBack();
  await hotline.press('Sign in with Google');

  await hotline.page.getByLabel('Google email').waitFor();
});

test('a user who joins with Google while the login fails is sent to it', async ({ hotline }) => {
  const { token, email } = await hotline.invited('viewer', hotline.newGmail());
  await hotline.page.route('**/api/v1/google-session', (route) => route.fulfill({ status: 409, json: {} }));
  await hotline.open(`/invitation#${token}`);

  await hotline.logInWithGoogle(email);

  await hotline.reads('You joined. Log in now.');
});

test('the login has no Google button where nobody set it up', async ({ hotline }) => {
  await hotline.page.route('**/api/v1/login-options', (route) => route.fulfill({ json: { google: false } }));

  await hotline.open();
  await hotline.sees('Log in');
  await hotline.page.waitForLoadState('networkidle');

  await expect(hotline.page.getByRole('button', { name: 'Sign in with Google' })).toBeHidden();
});

test('a Google login that cannot be started is told', async ({ hotline }) => {
  await hotline.page.route('**/api/v1/google-login', (route) => route.abort());
  await hotline.open();

  await hotline.press('Sign in with Google');

  await hotline.reads('The control plane does not answer. Check your connection.');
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

  await hotline.sees('Integrations');
  await hotline.page.getByLabel('Organization').selectOption(hotline.name);
  await hotline.reads('No integrations yet.');
});

test('a member sets a new password with a link', async ({ hotline }) => {
  const user = await hotline.member('viewer');
  const token = await hotline.passwordLinkFor(user);

  await hotline.open(`/password#${token}`);
  await hotline.page.getByLabel('New password').fill('a password quite new');
  await hotline.press('Set the password');
  await hotline.reads(/You have a new password/);
  await hotline.follow('Log in');
  await hotline.logIn({ ...user, password: 'a password quite new' });

  await hotline.sees('Integrations');
});

test('a control plane that does not answer is told, and tried again', async ({ hotline }) => {
  await hotline.as('viewer');
  await hotline.page.route('**/api/v1/me', (route) => route.abort());
  await hotline.open();
  await hotline.reads('The control plane does not answer. Check your connection.');

  await hotline.page.unroute('**/api/v1/me');
  await hotline.press('Try again');

  await hotline.sees('Integrations');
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
    await hotline.follow('Go to the first page');

    await hotline.sees('Integrations');
  });
}
