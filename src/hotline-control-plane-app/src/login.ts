// The pages for those who are not logged in: the login, an invitation and a
// new password. They are an app of their own without React, so that they load
// at once (Peter, 2026-12-22). login.html has all their parts, and here is
// what each page does with them.
import '@fontsource-variable/noto-sans/wght.css';
import './style.css';
import {
  acceptInvitation,
  getLoginOptions,
  isRefused,
  logIn,
  logInWithGoogle,
  logInWithRecoveryCode,
  logInWithService,
  messageOf,
  openInvitation,
  setPassword,
  startGoogleLogin,
  startServiceLogin,
} from './api.ts';
import { keepLogin, keepTest, takeLogin, textOf } from './keptlogin.ts';

function part<T extends HTMLElement>(id: string, kind: new () => T): T {
  const found = document.getElementById(id);
  if (!(found instanceof kind)) throw new Error(`login.html has no such part: ${id}`);
  return found;
}

const title = part('title', HTMLHeadingElement);
const about = part('about', HTMLParagraphElement);
const failed = part('failed', HTMLDivElement);
const why = part('why', HTMLDivElement);
const form = part('form', HTMLFormElement);
const email = part('email', HTMLInputElement);
const password = part('password', HTMLInputElement);
const organization = part('organization', HTMLInputElement);
const send = part('send', HTMLButtonElement);

function say(heading: string, more = ''): void {
  title.textContent = heading;
  document.title = `${heading} · Hotline`;
  about.textContent = more;
  about.hidden = more === '';
}

function fail(message: string): void {
  why.textContent = message;
  failed.hidden = message === '';
}

// lead shows a link to go on with: next, which most users want, or other.
function lead(id: 'next' | 'other', to: string, words: string): void {
  const link = part(id, HTMLAnchorElement);
  link.href = to;
  link.textContent = words;
  link.hidden = false;
}

// need shows a field of the form that is there but not used, or takes one away.
function need(field: 'organization' | 'email' | 'password', isNeeded: boolean): void {
  part(`${field}-field`, HTMLDivElement).hidden = !isNeeded;
  part(field, HTMLInputElement).disabled = !isNeeded;
}

interface Form {
  label: string;
  hint: string;
  isNew: boolean;
  button: string;
  // refused is what a wrong password is told with.
  refused: string;
  run: () => Promise<void>;
}

const lostLink = 'This link was used already, or is older than 24 hours. Ask an admin for a new one.';

// A link's token is taken out of the address bar at once.
const noToken = 'Open your link again. What makes it work is kept nowhere, so it is gone after a reload.';

// ask shows the form, and does what it is for each time it is sent.
function ask({ label, hint, isNew, button, refused, run }: Form): void {
  part('password-label', HTMLLabelElement).textContent = label;
  part('password-hint', HTMLElement).textContent = hint;
  password.autocomplete = isNew ? 'new-password' : 'current-password';
  if (isNew) password.minLength = 15;
  send.textContent = button;
  const sent = async (): Promise<void> => {
    send.disabled = true;
    fail('');
    try {
      await run();
    } catch (error) {
      if (isRefused(error, 401)) fail(refused);
      else fail(isRefused(error, 404) ? lostLink : messageOf(error));
    } finally {
      send.disabled = false;
    }
  };
  form.addEventListener('submit', (event) => {
    event.preventDefault();
    void sent();
  });
  form.hidden = false;
}

const newPassword = { hint: 'At least 15 characters. A few words are easy to remember.', isNew: true, refused: '' };

const isLogin = (path: string): boolean => path === '/login' || path.startsWith('/login/');

// pageAskedFor is the page to show after the login: the one in the address
// bar, or the one after the # when the app sent the user to /login. It starts
// with this site's origin, as a path that starts with two slashes would else
// be read as another site.
function pageAskedFor(): string {
  const { origin, pathname, hash } = window.location;
  const page = isLogin(pathname) ? URL.parse(hash.slice(1), origin) : URL.parse(origin + pathname);
  const isOurs =
    page?.origin === origin && !isLogin(page.pathname) && !['/invitation', '/password'].includes(page.pathname);
  return isOurs ? origin + page.pathname : '/';
}

// googleLogin is where the tab keeps a login with Google while it is there:
// its secret, the invitation it accepts, if any, and the page to show after it.
const googleLogin = 'hotline:google-login';

// offerGoogle shows the button for it, where somebody set that up.
async function offerGoogle(page: string, invitation?: string): Promise<void> {
  const button = part('google', HTMLButtonElement);
  const start = async (): Promise<void> => {
    button.disabled = true;
    fail('');
    try {
      const { url, secret } = await startGoogleLogin();
      window.sessionStorage.setItem(googleLogin, JSON.stringify({ secret, page, invitation }));
      window.location.assign(url);
    } catch (error) {
      fail(messageOf(error));
    } finally {
      // Also for a user who comes back from Google with the Back button.
      button.disabled = false;
    }
  };
  button.addEventListener('click', () => {
    void start();
  });
  // Without an answer the user still has the password.
  const { google } = await getLoginOptions().catch(() => ({ google: false }));
  button.hidden = !google;
}

// backFromGoogle finishes the login that this tab started.
async function backFromGoogle(answer: URLSearchParams): Promise<void> {
  say('Log in with Google', 'One moment…');
  const kept: unknown = JSON.parse(window.sessionStorage.getItem(googleLogin) ?? '{}');
  window.sessionStorage.removeItem(googleLogin);
  const invitation = textOf(kept, 'invitation');
  const [secret, state, code] = [textOf(kept, 'secret'), answer.get('state'), answer.get('code')];
  try {
    // Without a secret somebody else sent the user here, maybe with a code of
    // their own, to have them work in the wrong account.
    if (secret === undefined) {
      fail('This login was not started in this tab. Start it again.');
    } else if (state === null || code === null) {
      fail('You did not finish the login with Google.');
    } else {
      const login = { secret, state, code };
      await logInWithGoogle(invitation === undefined ? login : { ...login, invitation });
      window.location.replace(textOf(kept, 'page') ?? '/');
      return;
    }
  } catch (error) {
    if (isRefused(error, 409)) {
      window.location.replace('/login?joined');
      return;
    }
    fail(isRefused(error, 404) ? lostLink : messageOf(error));
  }
  say('Log in with Google');
  lead('next', invitation === undefined ? '/login' : `/invitation#${invitation}`, 'Try again');
}

const recovery = 'Use a recovery code';

// serviceFailed is the page after a login through an organization's own service
// that did not work.
function serviceFailed(name: string, error: unknown): void {
  say('Log in');
  const isNobodys = isRefused(error, 404);
  fail(typeof error === 'string' ? error : messageOf(error));
  if (isNobodys) lead('next', '/login?organization', 'Type the short name again');
  else lead('next', `/login/${name}`, 'Try again');
  if (!isNobodys) lead('other', `/login/${name}?recovery`, recovery);
}

// toService leaves for the login service of the organization at once: there is
// nothing to choose here (Peter, 2026-12-24).
async function toService(name: string): Promise<void> {
  say('Log in', 'One moment…');
  try {
    const { url, secret } = await startServiceLogin(name);
    keepLogin({ name, secret, page: pageAskedFor() });
    // Back leads to where the user was before, not to here and away again.
    window.location.replace(url);
  } catch (error) {
    serviceFailed(name, error);
  }
}

// backFromService finishes the login that this tab started.
async function backFromService(name: string, answer: URLSearchParams): Promise<void> {
  say('Log in', 'One moment…');
  const login = takeLogin(name);
  const [state, code] = [answer.get('state'), answer.get('code')];
  if (login === undefined) {
    serviceFailed(name, 'This login was not started in this tab. Start it again.');
    return;
  }
  const finished = state === null || code === null ? undefined : { secret: login.secret, state, code };
  if (login.test !== undefined) {
    // Only the app, where the admin is logged in, can finish a test.
    if (finished !== undefined) keepTest(login.test, finished);
    window.location.replace(login.page);
    return;
  }
  if (finished === undefined) {
    serviceFailed(name, 'You did not finish the login.');
    return;
  }
  try {
    await logInWithService(name, finished);
    window.location.replace(login.page);
  } catch (error) {
    serviceFailed(name, error);
  }
}

function organizationPage(): void {
  say('Log in with your organization');
  need('organization', true);
  need('email', false);
  need('password', false);
  ask({
    label: '',
    hint: '',
    isNew: false,
    button: 'Go on',
    refused: '',
    run: () => {
      window.location.assign(`/login/${organization.value}${window.location.hash}`);
      return Promise.resolve();
    },
  });
  lead('other', '/login?recovery', recovery);
}

function recoveryPage(name: string): void {
  say(recovery, 'For an admin of an organization whose own login service does not work.');
  need('organization', true);
  organization.value = name;
  password.type = 'text';
  ask({
    label: 'Recovery code',
    hint: 'Each code works once.',
    isNew: false,
    button: 'Log in',
    refused: 'The short name, the email or the code is wrong.',
    run: async () => {
      await logInWithRecoveryCode(organization.value, { email: email.value, code: password.value });
      window.location.replace('/');
    },
  });
  password.autocomplete = 'off';
}

const reasons = new Map([
  ['?ended', 'Your session has ended. Log in again.'],
  ['?joined', 'You joined. Log in now.'],
  ['?left', 'You are logged out.'],
]);

function logInPage(): void {
  say('Log in', reasons.get(window.location.search));
  void offerGoogle(pageAskedFor());
  lead('other', `/login?organization#${pageAskedFor()}`, 'Log in with your organization');
  if (!window.isSecureContext) fail('Open this page with https. Without it the browser keeps no login.');
  ask({
    label: 'Password',
    hint: 'Forgot it? Ask an admin of your organization for a link.',
    isNew: false,
    button: 'Log in',
    refused: 'The email or the password is wrong.',
    run: async () => {
      await logIn(email.value, password.value);
      window.location.replace(pageAskedFor());
    },
  });
}

async function invitationPage(token: string): Promise<void> {
  say('Join an organization');
  if (token === '') {
    fail(noToken);
    return;
  }
  try {
    const { organization: to, email: invited, role, hasAccount, loginName } = await openInvitation(token);
    say(
      `Join ${to.name}`,
      `You were invited as ${role === 'admin' ? 'an admin' : 'a viewer'}, with the email ${invited}.`,
    );
    if (loginName !== undefined) {
      lead('next', `/login/${loginName}`, 'Join with your organization’s login');
      return;
    }
    // It stays in the form for the browser's password store, which needs a name.
    email.value = invited;
    part('email-field', HTMLDivElement).hidden = true;
    void offerGoogle('/', token);
    ask({
      ...(hasAccount
        ? {
            label: 'Your password',
            hint: 'You have an account already. Use its password. An admin of an organization you are in can give you a link for a new one.',
            isNew: false,
          }
        : { ...newPassword, label: 'Choose a password' }),
      button: 'Join',
      refused: 'The password is wrong.',
      run: async () => {
        await acceptInvitation(token, password.value);
        const loggedIn = await logIn(invited, password.value).then(
          () => true,
          () => false,
        );
        // The invitation is used up now, so there is no second try here.
        window.location.replace(loggedIn ? '/' : '/login?joined');
      },
    });
  } catch (error) {
    fail(isRefused(error, 404) ? lostLink : messageOf(error));
  }
}

function newPasswordPage(token: string): void {
  say('Set a new password');
  if (token === '') {
    fail(noToken);
    return;
  }
  part('email-field', HTMLDivElement).hidden = true;
  email.disabled = true;
  ask({
    ...newPassword,
    label: 'New password',
    button: 'Set the password',
    run: async () => {
      await setPassword(token, password.value);
      form.hidden = true;
      say('Set a new password', 'You have a new password, and are logged out everywhere else.');
      part('next', HTMLAnchorElement).hidden = false;
      title.focus();
    },
  });
}

// organizationsLogin is all pages at the address of one organization's login.
function organizationsLogin(name: string, isBack: boolean): void {
  const query = window.location.search;
  if (isBack) {
    window.history.replaceState(null, '', `/login/${name}`);
    void backFromService(name, new URLSearchParams(query));
  } else if (query === '?recovery') {
    recoveryPage(name);
  } else if (query === '?left') {
    say('You are logged out');
    lead('next', `/login/${name}`, 'Log in again');
  } else {
    void toService(name);
  }
}

const token = window.location.hash.slice(1);
const [, name, back] = /^\/login\/([^/]+)(\/callback)?$/.exec(window.location.pathname) ?? [];
switch (window.location.pathname) {
  case '/login/callback': {
    const answer = new URLSearchParams(window.location.search);
    window.history.replaceState(null, '', '/login/callback');
    void backFromGoogle(answer);
    break;
  }
  case '/invitation':
    window.history.replaceState(null, '', '/invitation');
    void invitationPage(token);
    break;
  case '/password':
    window.history.replaceState(null, '', '/password');
    newPasswordPage(token);
    break;
  default:
    if (name !== undefined) organizationsLogin(name, back !== undefined);
    else if (window.location.search === '?organization') organizationPage();
    else if (window.location.search === '?recovery') recoveryPage('');
    else logInPage();
}
// Another link opened in the same tab changes only what follows the #.
window.addEventListener('hashchange', () => {
  window.location.reload();
});
