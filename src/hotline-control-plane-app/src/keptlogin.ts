// A login through an organization's own login service, while the browser is
// there. The tab keeps it, and both the login's pages and the app read it.
import type { FinishedLogin } from './read.ts';

export interface StartedServiceLogin {
  // name is the organization's short name.
  name: string;
  secret: string;
  // page is the one to show after it.
  page: string;
  // test is the organization's ID when an admin tests the service.
  test?: string;
}

const started = 'hotline:service-login';
const tested = 'hotline:tested-login';

export function textOf(value: unknown, name: string): string | undefined {
  const found: unknown = typeof value === 'object' && value !== null ? Reflect.get(value, name) : undefined;
  return typeof found === 'string' ? found : undefined;
}

function kept(place: string): unknown {
  return JSON.parse(window.sessionStorage.getItem(place) ?? '{}');
}

export function keepLogin(login: StartedServiceLogin): void {
  forgetTest();
  window.sessionStorage.setItem(started, JSON.stringify(login));
}

// takeLogin gives the login that this tab started at a short name, once.
export function takeLogin(name: string): StartedServiceLogin | undefined {
  const login = kept(started);
  window.sessionStorage.removeItem(started);
  const [secret, page, test] = [textOf(login, 'secret'), textOf(login, 'page'), textOf(login, 'test')];
  if (secret === undefined || page === undefined || textOf(login, 'name') !== name) return undefined;
  return { name, secret, page, ...(test === undefined ? {} : { test }) };
}

// keepTest hands an admin's test over to the app, which finishes it.
export function keepTest(organization: string, login: FinishedLogin): void {
  window.sessionStorage.setItem(tested, JSON.stringify({ organization, ...login }));
}

export function finishedTest(organization: string): FinishedLogin | undefined {
  const login = kept(tested);
  const [secret, state, code] = [textOf(login, 'secret'), textOf(login, 'state'), textOf(login, 'code')];
  if (textOf(login, 'organization') !== organization) return undefined;
  if (secret === undefined || state === undefined || code === undefined) return undefined;
  return { secret, state, code };
}

export function forgetTest(): void {
  window.sessionStorage.removeItem(tested);
}
