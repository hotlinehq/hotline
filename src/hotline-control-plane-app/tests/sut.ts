// The app under test, driven in the words of its users. Each test
// has an organization of its own, so they can run side by side.
import { randomUUID } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { test as base, expect } from '@playwright/test';
import type { APIRequestContext, FrameLocator, Locator, Page } from '@playwright/test';
import { apis, createdProxyToken, integration, proxyConfigs, proxyConfigVersions, recoveryCodes } from '../src/read.ts';
import type { ProxySeries, Query, Tags } from '../src/read.ts';

const password = 'correct horse battery';
const serverAdmin = { email: 'eva@acme.example', password };

type Role = 'admin' | 'viewer';

export interface User {
  email: string;
  password: string;
}

function textAt(value: unknown, name: string): string {
  const found: unknown = typeof value === 'object' && value !== null ? Reflect.get(value, name) : undefined;
  if (typeof found !== 'string') throw new TypeError(`no ${name} in the answer`);
  return found;
}

const measures: Query['measure'][] = [
  'requestsPerSecond',
  'callsInProgress',
  'slowestCallSeconds',
  'appTLSFailures',
  'recordsLost',
  'oldestWaitSeconds',
  'certificateExpiry',
  'specChecksSkipped',
  'panicsCaught',
  'memoryUsedBytes',
  'memoryLimitBytes',
  'processorsInUse',
  'lastSentAt',
];

// queryOf reads a question for the observability source, as the control plane
// takes it.
function queryOf(body: unknown): Query {
  const ids: unknown = typeof body === 'object' && body !== null ? Reflect.get(body, 'serviceInstanceIds') : undefined;
  const steps: unknown = typeof body === 'object' && body !== null ? Reflect.get(body, 'stepSeconds') : undefined;
  const named = textAt(body, 'measure');
  const measure = measures.find((each) => each === named);
  if (measure === undefined) throw new TypeError(`no measure ${named}`);
  return {
    measure,
    serviceInstanceIds: Array.isArray(ids) ? ids.filter((id) => typeof id === 'string') : [],
    from: textAt(body, 'from'),
    until: textAt(body, 'until'),
    stepSeconds: typeof steps === 'number' ? steps : 0,
  };
}

// toSource is an exporter that sends all a proxy tells to the observability
// source in memory of the demo. A proxy config needs one.
export const toSource = {
  otlp: { endpoint: 'http://127.0.0.1:4322', queueFolder: '/var/lib/hotline/queue', queueDisk: '1GiB' },
};

// ownToSource is the telemetry section that sends the proxy's own numbers to
// the observability source.
export const ownToSource = { otlp: { endpoint: 'http://127.0.0.1:4322' } };

const plainSettings = {
  listeners: { apps: { address: 'tcp://:8080' } },
  exporters: [toSource],
  telemetry: ownToSource,
};

// openBao is a secret store that proxies log in to as their pods.
const openBao = {
  openbao: { address: 'https://bao.acme.example:8200', login: { kubernetes: { role: 'hotline-proxy' } } },
};

export class Hotline {
  readonly page: Page;
  readonly name = `Org ${randomUUID().slice(0, 8)}`;
  private readonly api: APIRequestContext;
  // loginName is the organization's short name, once it has its own login service.
  readonly loginName = `org-${randomUUID().slice(0, 8)}`;
  private id = '';
  private admin = '';
  // cookie is kept by hand: this client sends no secure cookie over plain
  // HTTP, not even to this machine, as browsers do.
  private cookie = '';

  constructor(page: Page, api: APIRequestContext) {
    this.page = page;
    this.api = api;
  }

  private readonly headers = (): Record<string, string> => ({ Cookie: this.cookie, 'X-Org': this.id });

  // call makes a call of the admin API as the server admin or as an admin.
  private async call(path: string, data: object): Promise<unknown> {
    const response = await this.api.post(path, { data, headers: this.headers() });
    expect(response.ok(), `${path}: ${response.status()} ${response.ok() ? '' : await response.text()}`).toBe(true);
    this.cookie = response.headers()['set-cookie']?.split(';')[0] ?? this.cookie;
    const text = await response.text();
    return text === '' ? undefined : JSON.parse(text);
  }

  readonly newUser = (): User => ({ email: `${randomUUID().slice(0, 8)}@acme.example`, password });

  readonly newGmail = (): string => `${randomUUID().slice(0, 8)}@gmail.com`;

  async start(): Promise<void> {
    await this.call('/api/v1/session', serverAdmin);
    this.id = textAt(await this.call('/api/v1/organizations', { name: this.name }), 'id');
    const admin = this.newUser();
    const invitation = await this.call(`/api/v1/organizations/${this.id}/first-admin`, { email: admin.email });
    await this.call('/api/v1/invitation/accept', { token: textAt(invitation, 'token'), password });
    await this.call('/api/v1/session', admin);
    this.admin = admin.email;
  }

  // provider is the pretend login service.
  async provider(): Promise<{ provider: string; clientId: string; clientSecret: string }> {
    const answer: unknown = await (await this.api.get('/demo/login-service')).json();
    return {
      provider: textAt(answer, 'provider'),
      clientId: textAt(answer, 'clientId'),
      clientSecret: textAt(answer, 'clientSecret'),
    };
  }

  // passes goes through a login at the service as a program, for the admin.
  private async passes(started: unknown): Promise<object> {
    const url = new URL(textAt(started, 'url'));
    url.pathname = '/chosen';
    url.searchParams.set('email', this.admin);
    const reply = await this.api.get(url.href, { maxRedirects: 0 });
    const back = new URL(reply.headers()['location'] ?? '');
    return {
      secret: textAt(started, 'secret'),
      state: back.searchParams.get('state'),
      code: back.searchParams.get('code'),
    };
  }

  // hasLoginService gives the organization its own login service, as a program does, and
  // gives the recovery codes.
  async hasLoginService(): Promise<string[]> {
    const saved = await this.api.put('/api/v1/login-service', {
      data: {
        ...(await this.provider()),
        name: this.loginName,
        returnAddress: `http://127.0.0.1:8091/login/${this.loginName}/callback`,
      },
      headers: this.headers(),
    });
    expect(saved.ok(), await saved.text()).toBe(true);
    const test = await this.passes(await this.call('/api/v1/login-service/test', {}));
    const codes = recoveryCodes(await this.call('/api/v1/login-service/switch-on', test));
    const service = `/api/v1/login-services/${this.loginName}`;
    await this.call(`${service}/session`, await this.passes(await this.call(`${service}/login`, {})));
    return codes;
  }

  // isAt is a user at the login service, who chooses an account there.
  async isAt(email: string): Promise<void> {
    await this.page.getByLabel('Google email').fill(email);
    await this.press('Continue');
  }

  adminEmail(): string {
    return this.admin;
  }

  // asAdmin is the app where the organization's first admin is logged in with
  // a password.
  async asAdmin(): Promise<void> {
    await this.open();
    await this.logIn({ email: this.admin, password });
    await this.sees('Integrations');
  }

  async invited(role: Role, email = this.newUser().email): Promise<{ token: string; email: string }> {
    const made = await this.call('/api/v1/invitations', { email, role });
    return { token: textAt(made, 'token'), email };
  }

  async member(role: Role): Promise<User> {
    const { token, email } = await this.invited(role);
    await this.call('/api/v1/invitation/accept', { token, password });
    return { email, password };
  }

  // accepts takes an invitation as the user who has an account already.
  async accepts(token: string): Promise<void> {
    await this.call('/api/v1/invitation/accept', { token, password });
  }

  async passwordLinkFor(user: User): Promise<string> {
    const answer = await this.api.get('/api/v1/members', {
      headers: this.headers(),
    });
    const list: unknown = await answer.json();
    const members: unknown = typeof list === 'object' && list !== null ? Reflect.get(list, 'members') : undefined;
    if (!Array.isArray(members)) throw new TypeError('no members in the answer');
    const member: unknown = members.find((each: unknown) => textAt(each, 'email') === user.email);
    const path = `/api/v1/members/${textAt(member, 'id')}/password-link`;
    return textAt(await this.call(path, {}), 'token');
  }

  async token(name: string, tags: Record<string, string> = {}): Promise<string> {
    return createdProxyToken(await this.call('/api/v1/proxy-tokens', { name, tags })).token;
  }

  // proxyConnects makes the control plane believe that a proxy connected.
  async proxyConnects(token: string, tags: Record<string, string> = {}, problem = ''): Promise<void> {
    await this.call('/demo/proxies', { token, tags, problem });
  }

  // sourceAnswers stands in for the organization's observability source: each
  // proxy asked of it made perSecond requests a second in each minute asked,
  // and sent nothing in a minute without. Each proxy has its number in the
  // question. It gives the questions, as they come.
  async sourceAnswers(perSecond: (minute: Date, proxy: number) => number | undefined): Promise<Query[]> {
    const asked: Query[] = [];
    await this.page.route('**/api/v1/queries', async (route) => {
      const query = queryOf(route.request().postDataJSON());
      if (query.measure !== 'requestsPerSecond') {
        await route.fulfill({ json: { series: [] } });
        return;
      }
      asked.push(query);
      const minutes: string[] = [];
      for (let at = Date.parse(query.from); at < Date.parse(query.until); at += 60_000) {
        minutes.push(new Date(at).toISOString());
      }
      const series = query.serviceInstanceIds.map((serviceInstanceId, proxy) => ({
        serviceInstanceId,
        points: minutes.flatMap((at) => {
          const value = perSecond(new Date(at), proxy);
          return value === undefined ? [] : [{ at, value }];
        }),
      }));
      await route.fulfill({ json: { series } });
    });
    return asked;
  }

  // sourceKnows stands in for the organization's observability source with
  // answer, which gives the series of each question. It gives the questions,
  // as they come.
  async sourceKnows(answer: (query: Query) => ProxySeries[]): Promise<Query[]> {
    const asked: Query[] = [];
    await this.page.route('**/api/v1/queries', async (route) => {
      const query = queryOf(route.request().postDataJSON());
      asked.push(query);
      await route.fulfill({ json: { series: answer(query) } });
    });
    return asked;
  }

  // sourceRefuses has the control plane refuse each question for the
  // observability source, with a reason: each, or only the next few.
  async sourceRefuses(status: number, reason: string, times = Infinity): Promise<void> {
    await this.page.route(
      '**/api/v1/queries',
      (route) => route.fulfill({ status, json: { title: 'Refused', status, detail: reason } }),
      { times },
    );
  }

  // fillsSource fills the form of an observability source with the demo's
  // pretend backend, metrics as a user and the rest with the token alone.
  async fillsSource({ token }: { token: string }): Promise<void> {
    const backend = 'http://127.0.0.1:8091/demo/backend';
    await this.page.getByRole('radio', { name: /^By hand/ }).check();
    await this.page.getByRole('textbox', { name: 'Push address' }).fill('https://otlp.acme.example/otlp');
    await this.page.getByLabel('Metrics address').fill(`${backend}/prometheus`);
    await this.page.getByLabel('Metrics user').fill('123456');
    await this.page.getByLabel('Logs address').fill(`${backend}/loki`);
    await this.page.getByLabel('Traces address').fill(`${backend}/tempo`);
    await this.page.getByLabel('Token', { exact: true }).fill(token);
  }

  // looksUpStack asks the demo's pretend Grafana Cloud for a stack.
  async looksUpStack(stack: string, token: string): Promise<void> {
    await this.page.getByLabel('Stack', { exact: true }).fill(stack);
    await this.page.getByLabel('Grafana Cloud token').fill(token);
    await this.press('Fill in from Grafana Cloud');
  }

  // versionsSavedBeforeTelemetry has the versions of proxy configs read as
  // if they were saved before a telemetry section was needed: with none.
  async versionsSavedBeforeTelemetry(): Promise<void> {
    await this.page.route('**/api/v1/proxy-configs/*/versions', async (route) => {
      const response = await route.fetch();
      const versions = proxyConfigVersions(await response.json()).map(({ telemetry: _none, ...version }) => version);
      await route.fulfill({ response, json: { versions } });
    });
  }

  // versionsFailOnce has the first question for the versions of a proxy
  // config fail, as on a network blip.
  async versionsFailOnce(): Promise<void> {
    await this.page.route('**/api/v1/proxy-configs/*/versions', (route) => route.fulfill({ status: 500 }), {
      times: 1,
    });
  }

  // hasProxyConfig makes a proxy config as another program does.
  async hasProxyConfig(name: string, tags: Tags = {}, settings: object = plainSettings): Promise<void> {
    await this.call('/api/v1/proxy-configs', { name, tags, ...settings });
  }

  // addsCollector adds a collector to stage 4 of the form, that also gets the proxy's
  // own health numbers.
  async addsCollector(address: string): Promise<void> {
    await this.press('Add a collector');
    await this.page.getByLabel('Address of the collector', { exact: true }).last().fill(address);
    await this.page.getByRole('radio', { name: "Also gets the proxy's own health numbers" }).last().check();
  }

  // hasSecretStore saves a secret store that proxy configs can use, and gives its id.
  async hasSecretStore(name: string, settings: object = openBao): Promise<string> {
    return textAt(await this.call('/api/v1/secret-stores', { name, settings }), 'id');
  }

  // secretStoreSettings are the settings a secret store has now.
  async secretStoreSettings(id: string): Promise<unknown> {
    const store = await this.api.get(`/api/v1/secret-stores/${id}`, { headers: this.headers() });
    const answer: unknown = await store.json();
    return typeof answer === 'object' && answer !== null && 'settings' in answer ? answer.settings : undefined;
  }

  // changesSecretStore gives a secret store another name, as another admin does.
  async changesSecretStore(id: string, name: string): Promise<void> {
    const changed = await this.api.put(`/api/v1/secret-stores/${id}`, {
      data: { name, settings: openBao, version: 1 },
      headers: this.headers(),
    });
    expect(changed.ok(), await changed.text()).toBe(true);
  }

  // card is the part of a form with a title.
  card(title: string): Locator {
    return this.page.getByRole('group', { name: title, exact: true });
  }

  // fillsCertificate says which files a certificate of the form is read from.
  async fillsCertificate(name: string): Promise<void> {
    // A new card takes the focus as it opens, also from a field being filled.
    await expect(this.card(name).getByLabel('Name')).toBeFocused();
    await this.card(name).getByLabel('File of the certificate').fill('/etc/hotline/ca.pem');
    await this.card(name).getByLabel('File of its key').fill('/etc/hotline/ca-key.pem');
  }

  // changesProxyConfig gives one another name, as another admin does.
  async changesProxyConfig(name: string, newName: string): Promise<void> {
    const path = '/api/v1/proxy-configs';
    const answer = await this.api.get(path, { headers: this.headers() });
    const config = proxyConfigs(await answer.json()).find((each) => each.name === name);
    const data = { ...plainSettings, name: newName, version: config?.version };
    const changed = await this.api.put(`${path}/${config?.id}`, { data, headers: this.headers() });
    expect(changed.ok(), await changed.text()).toBe(true);
  }

  // opensProxyConfig opens the page of one.
  // opens follows the line of a list that has a name, to the page of what it names.
  async opens(name: string): Promise<void> {
    await this.row(name).getByRole('link').click();
  }

  async opensProxyConfig(name: string): Promise<void> {
    await this.follow('Proxy configs');
    await this.page.getByRole('link', { name: new RegExp(`^${name}`) }).click();
    await this.sees(name);
  }

  // gives is a spec's file chosen in the form.
  async gives(content: string): Promise<void> {
    await this.page.getByLabel('On this computer').check();
    await this.page
      .getByLabel('File', { exact: true })
      .setInputFiles({ name: 'openapi.yaml', mimeType: 'application/yaml', buffer: Buffer.from(content) });
  }

  // hasSpec makes a spec with a file and waits until it is checked.
  async hasSpec(name: string, content: string): Promise<void> {
    await this.follow('Specs');
    await this.follow('Add a spec');
    await this.page.getByLabel('Name').fill(name);
    await this.gives(content);
    await this.press('Add the spec');
    await this.sees(name);
    await expect(this.rows().first()).toContainText(/Ready|Failed/);
  }

  // hasApi makes an api with a spec that shows by the name of its own.
  async hasApi(name: string, spec: string, hosts: string): Promise<void> {
    await this.follow('Apis');
    await this.follow('Add an api');
    await this.page.getByLabel('Name', { exact: true }).fill(name);
    await this.page.getByLabel('Host names').fill(hosts);
    await this.page.getByLabel('Spec').selectOption(spec);
    await this.press('Add the api');
    await this.sees(name);
  }

  // hasIntegration makes an integration that uses an api, and gives its ID.
  async hasIntegration(name: string, api: string, tag?: readonly [string, string]): Promise<string> {
    await this.follow('Integrations');
    await this.follow('Add an integration');
    await this.page.getByLabel('Name', { exact: true }).fill(name);
    await this.page.getByRole('checkbox', { name: new RegExp(`^${api}`) }).check();
    if (tag !== undefined) {
      await this.page.getByLabel('Tag name').fill(tag[0]);
      await this.page.getByLabel('Tag value').fill(tag[1]);
    }
    await this.press('Add the integration');
    await this.sees(name);
    return (await this.page.getByLabel('the integration ID', { exact: true }).textContent()) ?? '';
  }

  // hasApiKey makes an API key that may do the things named, and stays where it is shown.
  async hasApiKey(name: string, ...may: string[]): Promise<{ key: string; address: string }> {
    await this.follow('API keys');
    await this.follow('Add an API key');
    await this.page.getByLabel('Name').fill(name);
    // One after another, as each tick changes what the form has chosen.
    await may.reduce(async (before, each) => {
      await before;
      await this.page.getByLabel(each).check();
    }, Promise.resolve());
    await this.press('Make the API key');
    return {
      key: (await this.page.getByLabel('the key', { exact: true }).textContent()) ?? '',
      address: (await this.page.getByLabel('the address', { exact: true }).textContent()) ?? '',
    };
  }

  // tagsOf are the tags of an integration as the control plane has them.
  async tagsOf(id: string): Promise<Tags> {
    const path = `/api/v1/integrations/${id}`;
    return integration(await (await this.api.get(path, { headers: this.headers() })).json()).tags;
  }

  // hasIntegrations makes many at once that use an api, as another program does.
  async hasIntegrations(count: number, api: string, tags: Tags = {}): Promise<void> {
    const answer = await this.api.get('/api/v1/apis', { headers: this.headers() });
    const { id } = apis(await answer.json()).find((each) => each.name === api) ?? { id: '' };
    await Promise.all(
      Array.from({ length: count }, (_, n) =>
        this.call('/api/v1/integrations', { name: `Customer ${n + 1}`, apiIds: [id], tags }),
      ),
    );
  }

  // hasNextVersion does the same for the next version of the spec that shows.
  async hasNextVersion(content: string, number: number): Promise<void> {
    await this.press('New version');
    await this.gives(content);
    await this.press('Add the version');
    await expect(this.rows().first()).toContainText(new RegExp(`^${number}(Ready|Failed)`));
  }

  // documentation is inside the frame that shows it.
  documentation(): FrameLocator {
    return this.page.frameLocator('iframe');
  }

  // losesAnswer has the next call reach the control plane and its answer get lost.
  async losesAnswer(method: string, path: string): Promise<void> {
    let isLost = false;
    await this.page.route(path, async (route) => {
      if (isLost || route.request().method() !== method) return route.fallback();
      isLost = true;
      await route.fetch();
      return route.abort();
    });
  }

  // downloads gives the name and the content of the file that a button gives.
  async downloads(button: string): Promise<{ name: string; content: string }> {
    const [download] = await Promise.all([this.page.waitForEvent('download'), this.press(button)]);
    return { name: download.suggestedFilename(), content: await readFile(await download.path(), 'utf8') };
  }

  async open(path = '/'): Promise<void> {
    await this.page.goto(path);
  }

  async logIn(user: User): Promise<void> {
    await this.page.getByLabel('Email').fill(user.email);
    await this.page.getByLabel('Password', { exact: true }).fill(user.password);
    await this.press('Log in');
  }

  // logInWithGoogle chooses an account on the page of the pretend Google.
  async logInWithGoogle(email: string): Promise<void> {
    await this.press('Sign in with Google');
    await this.isAt(email);
  }

  // as is the app where a member of the organization is logged in.
  async as(role: Role): Promise<User> {
    const user = await this.member(role);
    await this.open();
    await this.logIn(user);
    await this.sees('Integrations');
    return user;
  }

  async asServerAdmin(): Promise<void> {
    await this.open();
    await this.logIn(serverAdmin);
    await this.sees('Integrations');
  }

  // link is the one-time link the page shows, which is shown only once.
  async link(): Promise<string> {
    const text = await this.page.getByLabel('the link', { exact: true }).textContent();
    return text ?? '';
  }

  async leaves(): Promise<void> {
    await this.press('Log out');
    await this.sees('Log in');
  }

  // row is the line of a list that has a text in it.
  row(text: string): Locator {
    return this.rows().filter({ hasText: text });
  }

  async press(name: string, at = 0): Promise<void> {
    const buttons = this.page.getByRole('button', { name, exact: true });
    await (at === 0 ? buttons : buttons.nth(at)).click();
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

  // columns are the names above the list that the user sees. Each has to stand
  // right above what the first row has there.
  async columns(): Promise<string[]> {
    await expect(this.rows().first().locator('.row')).toBeVisible();
    return this.page.locator('.table').evaluate((table) => {
      const [names, row] = Array.from(table.querySelectorAll('.row'), (each) => Array.from(each.children));
      return (names ?? []).flatMap((name, at) => {
        if (name.clientWidth === 0 || name.textContent === '') return [];
        const off = name.getBoundingClientRect().left - (row?.[at]?.getBoundingClientRect().left ?? 0);
        return Math.abs(off) < 1 ? [name.textContent] : [`${name.textContent} is not above its column`];
      });
    });
  }

  // rollout is the count of how far a proxy config reached its proxies.
  rollout(): Locator {
    return this.page.getByRole('region', { name: 'Proxies using it' });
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
      // The browser writes down each answer that says no, and that Redoc's logo from
      // elsewhere may not load.
      if (message.type() === 'error' && !/^Failed to load resource|cdn\.redoc\.ly/.test(message.text())) {
        faults.push(message.text());
      }
    });
    const api = await playwright.request.newContext({
      ignoreHTTPSErrors: true,
      ...(baseURL === undefined ? {} : { baseURL }),
    });
    const hotline = new Hotline(page, api);
    await hotline.start();
    await run(hotline);
    // A question the page still asks as the test ends would find its answer gone.
    await page.unrouteAll({ behavior: 'ignoreErrors' });
    await api.dispose();
    expect(faults, 'errors in the browser').toEqual([]);
  },
});

export { expect } from '@playwright/test';
