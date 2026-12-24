import type { Hotline } from './sut.ts';
import { expect, test } from './sut.ts';

const fills = async (hotline: Hotline): Promise<void> => {
  const { provider, clientId, clientSecret } = await hotline.provider();
  await hotline.page.getByLabel('Short name').fill(hotline.loginName);
  await hotline.page.getByLabel('Address of the login service').fill(provider);
  await hotline.page.getByLabel('Client ID').fill(clientId);
  await hotline.page.getByLabel('Client secret').fill(clientSecret);
};

test('an admin gives the organization its own login service, and logs in through it', async ({ hotline }) => {
  await hotline.asAdmin();
  await hotline.follow('Login service');
  await fills(hotline);
  await expect(hotline.page.getByLabel('the return address', { exact: true })).toHaveText(
    `http://127.0.0.1:8091/login/${hotline.loginName}/callback`,
  );
  await hotline.press('Save and test');
  await hotline.isAt(hotline.adminEmail());
  await hotline.reads('You came back from the login service.');
  expect(hotline.page.url()).not.toContain('code=');
  await hotline.press('Switch it on');

  await hotline.sees('Your login service is on');
  const codes = await hotline.page.getByLabel('the recovery codes', { exact: true }).textContent();
  expect(codes?.split('\n')).toHaveLength(10);
  // Looking up where to save them must not take them away.
  await hotline.page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await hotline.page.waitForLoadState('networkidle');
  await hotline.sees('Your login service is on');
  await hotline.follow('I saved the codes, log in');
  await hotline.isAt(hotline.adminEmail());

  await hotline.sees('Integrations');
  await hotline.follow('Login service');
  await hotline.reads('10 recovery codes are left.');
  await hotline.press('Make new recovery codes');
  await hotline.press('Make them');
  await expect(hotline.page.getByLabel('the recovery codes', { exact: true })).not.toHaveText(codes ?? '');
});

test('a test with another account switches nothing on, and can be tried again', async ({ hotline }) => {
  await hotline.asAdmin();
  await hotline.follow('Login service');
  await fills(hotline);
  await hotline.press('Save and test');
  await hotline.isAt('jan@acme.example');
  await hotline.press('Switch it on');
  await hotline.reads(/Test the login service with an account that has the same email/);

  await hotline.press('Test it');
  await hotline.isAt(hotline.adminEmail());
  await hotline.press('Switch it on');

  await hotline.sees('Your login service is on');
});

test('what is wrong with a login service is told where it is', async ({ hotline }) => {
  await hotline.asAdmin();
  await hotline.follow('Login service');
  await fills(hotline);
  await hotline.page.getByLabel('Address of the login service').fill('https://127.0.0.1:1');

  await hotline.press('Save and test');

  await hotline.reads(/No login service with OpenID Connect answers at this address/i);
});

test('without a key for secrets the page says what is missing', async ({ hotline }) => {
  await hotline.asAdmin();
  await hotline.page.route('**/api/v1/login-service', (route) =>
    route.fulfill({ json: { canSave: false, recoveryCodesLeft: 0 } }),
  );

  await hotline.follow('Login service');

  await hotline.reads('--secrets-key-file');
  await expect(hotline.page.getByLabel('Short name')).toBeHidden();
});

test('a viewer has no page for the login service', async ({ hotline }) => {
  await hotline.as('viewer');

  await expect(hotline.page.getByRole('link', { name: 'Login service' })).toBeHidden();
  await hotline.open(hotline.page.url().replace('integrations', 'login-service'));

  await hotline.sees('No such page');
});

test('the login address leads to the service at once, and back to the page asked for', async ({ hotline }) => {
  await hotline.hasLoginService();
  const { email } = await hotline.invited('viewer');
  await hotline.open(`/login/${hotline.loginName}`);
  await hotline.isAt(email);
  await hotline.sees('Integrations');
  await hotline.follow('Tokens');
  await hotline.sees('Proxy tokens');

  await hotline.page.context().clearCookies();
  await hotline.follow('Specs');
  await hotline.isAt(email);

  await hotline.sees('Specs');
  await hotline.press('Log out');
  await hotline.sees('You are logged out');
  await hotline.follow('Log in again');
  await hotline.isAt(email);
  await hotline.sees('Integrations');
});

test('an invitation leads to the organization’s own login', async ({ hotline }) => {
  await hotline.hasLoginService();
  const { token, email } = await hotline.invited('viewer');

  await hotline.open(`/invitation#${token}`);
  await expect(hotline.page.getByLabel('Choose a password')).toBeHidden();
  await hotline.follow('Join with your organization’s login');
  await hotline.isAt(email);

  await hotline.sees('Integrations');
});

test('a stranger does not get in, and can try again', async ({ hotline }) => {
  await hotline.hasLoginService();
  await hotline.open(`/login/${hotline.loginName}`);
  await hotline.isAt('stranger@acme.example');
  await hotline.reads(/This organization has no user with this email/);

  await hotline.follow('Try again');

  await hotline.isAt(hotline.adminEmail());
  await hotline.sees('Integrations');
});

test('an admin gets in with a recovery code when the service is broken', async ({ hotline }) => {
  const [code = ''] = await hotline.hasLoginService();
  await hotline.open(`/login/${hotline.loginName}/callback?error=server_error`);
  await hotline.reads('This login was not started in this tab. Start it again.');

  await hotline.follow('Use a recovery code');
  await expect(hotline.page.getByLabel('Short name of your organization')).toHaveValue(hotline.loginName);
  await hotline.page.getByLabel('Email').fill(hotline.adminEmail());
  await hotline.page.getByLabel('Recovery code').fill('wrong');
  await hotline.press('Log in');
  await hotline.reads('The short name, the email or the code is wrong.');
  await hotline.page.getByLabel('Recovery code').fill(code);
  await hotline.press('Log in');

  await hotline.sees('Integrations');
});

test('a login that the user gave up at the service is told', async ({ hotline }) => {
  await hotline.hasLoginService();
  await hotline.open(`/login/${hotline.loginName}`);
  await hotline.page.getByLabel('Google email').waitFor();

  await hotline.open(`/login/${hotline.loginName}/callback?error=access_denied`);

  await hotline.reads('You did not finish the login.');
});

test('the common login leads to the one of an organization', async ({ hotline }) => {
  await hotline.hasLoginService();
  await hotline.open();
  await hotline.follow('Log in with your organization');
  await hotline.page.getByLabel('Short name of your organization').fill('nobodys-name');
  await hotline.press('Go on');
  await hotline.reads(/No organization has its own login service under this short name/);
  await hotline.follow('Type the short name again');
  await hotline.page.getByLabel('Short name of your organization').fill(hotline.loginName);
  await hotline.press('Go on');

  await hotline.isAt(hotline.adminEmail());

  await hotline.sees('Integrations');
});

test('a password does not open the organization, and the app leads to its login', async ({ hotline }) => {
  await hotline.hasLoginService();
  await hotline.open();
  await hotline.logIn({ email: hotline.adminEmail(), password: 'correct horse battery' });
  await hotline.sees('Log in to open it');

  await hotline.follow(`Log in to ${hotline.name}`);
  await hotline.isAt(hotline.adminEmail());

  await hotline.sees('Integrations');
});

test('a user of more organizations picks the one with its own login', async ({ hotline }) => {
  const { token } = await hotline.invited('viewer', 'eva@acme.example');
  await hotline.accepts(token);
  await hotline.hasLoginService();
  await hotline.asServerAdmin();

  await hotline.page.getByLabel('Organization', { exact: true }).selectOption(hotline.name);
  await hotline.isAt('eva@acme.example');

  await hotline.reads('No integrations yet.');
  await expect(hotline.page.getByRole('link', { name: 'Organizations' })).toBeHidden();
});
