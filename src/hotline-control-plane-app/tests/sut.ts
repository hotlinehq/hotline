// The app under test, driven in the words of the people who use it. Each test
// has an organization of its own, so they can run side by side.
import { randomUUID } from 'node:crypto';
import { test as base, expect } from '@playwright/test';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { createdProxyToken } from '../src/read.ts';

const password = 'correct horse battery';
const serverAdmin = { email: 'eva@acme.example', password };

type Role = 'admin' | 'viewer';

export interface Person {
  email: string;
  password: string;
}

function textAt(value: unknown, name: string): string {
  const found: unknown = typeof value === 'object' && value !== null ? Reflect.get(value, name) : undefined;
  if (typeof found !== 'string') throw new TypeError(`no ${name} in the answer`);
  return found;
}

export class Hotline {
  readonly page: Page;
  readonly name = `Org ${randomUUID().slice(0, 8)}`;
  private readonly api: APIRequestContext;
  private id = '';
  // cookie is kept by hand: this client sends no secure cookie over plain
  // HTTP, not even to this machine, as browsers do.
  private cookie = '';

  constructor(page: Page, api: APIRequestContext) {
    this.page = page;
    this.api = api;
  }

  // call makes a call of the admin API as the server admin or as an admin.
  private async call(path: string, data: object): Promise<unknown> {
    const response = await this.api.post(path, { data, headers: { Cookie: this.cookie } });
    expect(response.ok(), `${path}: ${response.status()}`).toBe(true);
    this.cookie = response.headers()['set-cookie']?.split(';')[0] ?? this.cookie;
    const text = await response.text();
    return text === '' ? undefined : JSON.parse(text);
  }

  private readonly someone = (): Person => ({ email: `${randomUUID().slice(0, 8)}@acme.example`, password });

  async start(): Promise<void> {
    await this.call('/api/v1/session', serverAdmin);
    this.id = textAt(await this.call('/api/v1/organizations', { name: this.name }), 'id');
    const admin = this.someone();
    const invitation = await this.call(`/api/v1/organizations/${this.id}/first-admin`, { email: admin.email });
    await this.call('/api/v1/invitation/accept', { token: textAt(invitation, 'token'), password });
    await this.call('/api/v1/session', admin);
  }

  async invited(role: Role, email = this.someone().email): Promise<{ token: string; email: string }> {
    const made = await this.call(`/api/v1/organizations/${this.id}/invitations`, { email, role });
    return { token: textAt(made, 'token'), email };
  }

  async member(role: Role): Promise<Person> {
    const { token, email } = await this.invited(role);
    await this.call('/api/v1/invitation/accept', { token, password });
    return { email, password };
  }

  async passwordLinkFor(person: Person): Promise<string> {
    const answer = await this.api.get(`/api/v1/organizations/${this.id}/members`, {
      headers: { Cookie: this.cookie },
    });
    const list: unknown = await answer.json();
    const members: unknown = typeof list === 'object' && list !== null ? Reflect.get(list, 'members') : undefined;
    if (!Array.isArray(members)) throw new TypeError('no members in the answer');
    const member: unknown = members.find((each: unknown) => textAt(each, 'email') === person.email);
    const path = `/api/v1/organizations/${this.id}/members/${textAt(member, 'id')}/password-link`;
    return textAt(await this.call(path, {}), 'token');
  }

  async token(name: string, tags: Record<string, string> = {}): Promise<string> {
    return createdProxyToken(await this.call(`/api/v1/organizations/${this.id}/proxy-tokens`, { name, tags })).token;
  }

  // proxyConnects makes the control plane believe that a proxy connected.
  async proxyConnects(token: string, tags: Record<string, string> = {}, problem = ''): Promise<void> {
    await this.call('/demo/proxies', { token, tags, problem });
  }

  async open(path = '/'): Promise<void> {
    await this.page.goto(path);
  }

  async logIn(person: Person): Promise<void> {
    await this.page.getByLabel('Email').fill(person.email);
    await this.page.getByLabel('Password', { exact: true }).fill(person.password);
    await this.press('Log in');
  }

  // as is the app where a member of the organization is logged in.
  async as(role: Role): Promise<Person> {
    const person = await this.member(role);
    await this.open();
    await this.logIn(person);
    await this.sees('Proxies');
    return person;
  }

  async press(name: string): Promise<void> {
    await this.page.getByRole('button', { name, exact: true }).click();
  }

  async follow(name: string): Promise<void> {
    await this.page.getByRole('link', { name, exact: true }).click();
  }

  // sees waits for the page with a title.
  async sees(title: string): Promise<void> {
    await expect(this.page.getByRole('heading', { level: 1, name: title, exact: true })).toBeVisible();
  }

  async reads(text: string | RegExp): Promise<void> {
    await expect(this.page.getByText(text).first()).toBeVisible();
  }

  rows(): Locator {
    return this.page.locator('.list > li');
  }
}

export const test = base.extend<{ hotline: Hotline }>({
  hotline: async ({ page, playwright, baseURL }, run) => {
    const faults: string[] = [];
    page.on('pageerror', (error) => faults.push(error.message));
    page.on('console', (message) => {
      // The browser writes down each answer that says no.
      if (message.type() === 'error' && !message.text().startsWith('Failed to load resource')) {
        faults.push(message.text());
      }
    });
    const api = await playwright.request.newContext(baseURL === undefined ? {} : { baseURL });
    const hotline = new Hotline(page, api);
    await hotline.start();
    await run(hotline);
    await api.dispose();
    expect(faults, 'errors in the browser').toEqual([]);
  },
});

export { expect } from '@playwright/test';
