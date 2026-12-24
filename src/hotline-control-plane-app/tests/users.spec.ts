import { randomUUID } from 'node:crypto';
import { expect, test } from './sut.ts';

test('the server admin makes an organization, its first admin joins and invites a user', async ({ hotline }) => {
  const name = `Cranes ${randomUUID().slice(0, 8)}`;
  const admin = hotline.newUser();
  const user = hotline.newUser();
  await hotline.asServerAdmin();
  await hotline.follow('Organizations');
  await hotline.page.getByLabel('Name of a new organization').fill(name);
  await hotline.press('Create the organization');
  await hotline.page.getByLabel('Email of its first admin').fill(admin.email);
  await hotline.press('Make the invitation');
  const toAdmin = await hotline.link();
  await hotline.leaves();

  await hotline.open(toAdmin);
  await hotline.sees(`Join ${name}`);
  await hotline.page.getByLabel('Choose a password').fill(admin.password);
  await hotline.press('Join');
  await hotline.follow('Users');
  await expect(hotline.rows()).toHaveText([`${admin.email} (you)Admin`]);
  await hotline.follow('Invite a user');
  await hotline.page.getByLabel('Email of the user').fill(user.email);
  await hotline.press('Make the invitation');
  await hotline.reads('Copy the link of the invitation now');
  await expect(hotline.row(user.email)).toContainText('Viewer');
  const toUser = await hotline.link();
  await hotline.leaves();

  await hotline.open(toUser);
  await hotline.reads('You were invited as a viewer');
  await hotline.page.getByLabel('Choose a password').fill(user.password);
  await hotline.press('Join');
  await hotline.follow('Users');
  await expect(hotline.rows()).toHaveCount(2);
});

test('the server admin runs a new organization themselves, and invites a user', async ({ hotline }) => {
  const name = `Cranes ${randomUUID().slice(0, 8)}`;
  const user = hotline.newUser();
  await hotline.asServerAdmin();
  await hotline.follow('Organizations');
  await hotline.page.getByLabel('Name of a new organization').fill(name);
  await hotline.press('Create the organization');

  await hotline.press('Make me its first admin');

  await expect(hotline.page.getByLabel('Organization').getByRole('option', { name })).toHaveCount(1);
  await hotline.follow('Go to its users');
  await hotline.sees('Users');
  await expect(hotline.page.getByLabel('Organization').locator('option:checked')).toHaveText(name);
  await expect(hotline.rows()).toHaveText([/\(you\)Admin$/]);
  await hotline.follow('Invite a user');
  await hotline.page.getByLabel('Email of the user').fill(user.email);
  await hotline.press('Make the invitation');
  await expect(hotline.row(user.email)).toContainText('Viewer');
});

test('the server admin gets into a new organization, and keeps a link, when the control plane is away after', async ({
  hotline,
}) => {
  await hotline.asServerAdmin();
  await hotline.follow('Organizations');
  await hotline.page.getByLabel('Name of a new organization').fill(`Cranes ${randomUUID().slice(0, 8)}`);
  await hotline.press('Create the organization');
  await hotline.page.getByLabel('Email of its first admin').fill('jan@acme.example');
  await hotline.press('Make the invitation');
  await hotline.reads('Copy the link of the invitation now');
  await hotline.page.route('**/api/v1/me', (route) => route.abort());

  await hotline.press('Make me its first admin');

  await hotline.reads('You are in this organization.');
  await hotline.reads('Copy the link of the invitation now');
  await hotline.page.unroute('**/api/v1/me');
  await hotline.follow('Go to its users');
  await expect(hotline.rows()).toHaveText([/\(you\)Admin$/]);
});

test('an organization that has an admin, or a name that is taken, is told', async ({ hotline }) => {
  await hotline.asServerAdmin();
  await hotline.follow('Organizations');

  await hotline.page.getByLabel('Name of a new organization').fill(hotline.name);
  await hotline.press('Create the organization');
  await expect(hotline.page.getByLabel('Name of a new organization')).toHaveAccessibleDescription(/has this name/);
  await hotline.press(hotline.name);
  await hotline.page.getByLabel('Email of its first admin').fill('jan@acme.example');
  await hotline.press('Make the invitation');

  await hotline.reads('The organization has an admin, who invites others.');
  await hotline.press('Make me its first admin');
  await expect(hotline.page.getByText('The organization has an admin, who invites others.')).toHaveCount(2);
});

test('the menu of the server admin, the longest there is, fits the screen', async ({ hotline }) => {
  await hotline.asServerAdmin();

  const menu = await hotline.page.getByRole('navigation').evaluate((nav) => ({
    hidden: nav.scrollWidth - nav.clientWidth,
    highest: Math.max(...Array.from(nav.children, (link) => link.clientHeight)),
  }));

  expect(menu.hidden).toBe(0);
  expect(menu.highest).toBeLessThan(64);
});

test('only the server admin sees the organizations', async ({ hotline }) => {
  await hotline.as('admin');
  await expect(hotline.page.getByRole('link', { name: 'Organizations' })).toHaveCount(0);

  await hotline.open('/organizations');

  await hotline.sees('No such page');
});

test('an admin changes a role and removes a user, each after a second thought', async ({ hotline }) => {
  const user = await hotline.member('viewer');
  await hotline.as('admin');
  await hotline.follow('Users');
  await hotline.row(user.email).getByRole('button').click();

  await hotline.press('Make an admin');
  await hotline.press('Cancel');
  await expect(hotline.row(user.email)).toContainText('Viewer');
  await hotline.press('Make an admin');
  await hotline.press('Change the role');
  await expect(hotline.row(user.email).getByRole('button', { expanded: true })).toContainText('Admin');
  await hotline.press('Remove');
  await hotline.press('Remove the user');

  await expect(hotline.row(user.email)).toHaveCount(0);
});

test('an admin who makes themselves a viewer logs in again, and sees what a viewer sees', async ({ hotline }) => {
  const admin = await hotline.as('admin');
  await hotline.follow('Users');
  await hotline.row(admin.email).getByRole('button').click();

  await hotline.press('Make a viewer');
  await hotline.press('Change the role');
  await hotline.reads('Your session has ended. Log in again.');
  await hotline.logIn(admin);

  await hotline.sees('Integrations');
  await hotline.follow('Proxies');
  await hotline.reads('An admin of the organization can add one.');
  await expect(hotline.page.getByRole('link', { name: 'Add a proxy' })).toHaveCount(0);
});

test('the last admin stays, and the reason is told', async ({ hotline }) => {
  const admin = await hotline.as('admin');
  await hotline.follow('Users');
  await expect(hotline.rows()).toHaveCount(2);
  const other = hotline.rows().filter({ hasNotText: admin.email });
  await other.getByRole('button').click();
  await hotline.press('Remove');
  await hotline.press('Remove the user');
  await expect(hotline.rows()).toHaveCount(1);
  await hotline.row(admin.email).getByRole('button').click();

  await hotline.press('Remove');
  await hotline.press('Remove the user');

  await hotline.reads('The organization would have no admin left.');
});

test('an admin makes a link with which a user sets a new password', async ({ hotline }) => {
  const user = await hotline.member('viewer');
  await hotline.as('admin');
  await hotline.follow('Users');
  await hotline.row(user.email).getByRole('button').click();
  await hotline.press('Make a link for a new password');
  const link = await hotline.link();
  await hotline.leaves();

  await hotline.open(link);
  await hotline.page.getByLabel('New password').fill('a password quite new');
  await hotline.press('Set the password');
  await hotline.follow('Log in');
  await hotline.logIn({ ...user, password: 'a password quite new' });

  await hotline.sees('Integrations');
});

test('a link stays until the admin is done with it, and names the user it is for', async ({ hotline }) => {
  const admin = await hotline.as('admin');
  await hotline.follow('Users');
  await hotline.row(admin.email).getByRole('button').click();
  await hotline.press('Make a link for a new password');
  await hotline.reads(`for a new password now, and send it to ${admin.email}`);

  await hotline.row(admin.email).getByRole('button', { expanded: true }).click();
  expect(await hotline.link()).toContain('/password#');
  await hotline.press('Done');

  await expect(hotline.page.getByLabel('the link', { exact: true })).toHaveCount(0);
});

test('the link names the user it was made for, whatever is typed meanwhile', async ({ hotline }) => {
  await hotline.as('admin');
  await hotline.follow('Invitations');
  await hotline.page.route('**/invitations', async (route) => {
    if (route.request().method() === 'POST') {
      await hotline.page.getByLabel('Email of the user').fill('two@acme.example');
    }
    await route.continue();
  });

  await hotline.page.getByLabel('Email of the user').fill('one@acme.example');
  await hotline.press('Make the invitation');

  await hotline.reads(/send it to one@acme.example/);
  await hotline.press('Withdraw the invitation of one@acme.example');
  await expect(hotline.page.getByLabel('the link', { exact: true })).toHaveCount(0);
});

test('the pages stay with the organization the user picked', async ({ hotline }) => {
  await hotline.invited('viewer', 'eva@acme.example').then(async ({ token }) => {
    await hotline.accepts(token);
  });
  await hotline.asServerAdmin();
  await hotline.page.getByLabel('Organization').selectOption(hotline.name);

  await hotline.follow('Organizations');
  await hotline.follow('Users');

  await expect(hotline.page.getByLabel('Organization')).toHaveValue(/.+/);
  await expect(hotline.page.getByLabel('Organization').locator('option:checked')).toHaveText(hotline.name);
});

test('an invitation that is withdrawn works no more', async ({ hotline }) => {
  const { token, email } = await hotline.invited('viewer');
  await hotline.as('admin');
  await hotline.follow('Invitations');

  await hotline.press(`Withdraw the invitation of ${email}`);
  await hotline.reads('No invitation is open.');

  await hotline.open(`/invitation#${token}`);
  await hotline.reads(/This link was used already/);
});

test('a viewer sees users and invitations, and changes none', async ({ hotline }) => {
  const { email } = await hotline.invited('viewer');
  await hotline.as('viewer');

  await hotline.follow('Users');
  await expect(hotline.rows()).toHaveCount(2);
  await expect(hotline.rows().getByRole('button')).toHaveCount(0);
  await expect(hotline.page.getByRole('link', { name: 'Invite a user' })).toHaveCount(0);
  await hotline.follow('Invitations');

  await expect(hotline.rows()).toContainText([email]);
  await expect(hotline.page.getByRole('main').getByRole('button')).toHaveCount(0);
});
