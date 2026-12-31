// The calls of the admin API that the app makes. It has no other way to the
// control plane, so whatever a page does, a script can do too.
import * as read from './read.ts';
import type {
  Api,
  ApiKey,
  BrokenRule,
  Capability,
  Certificate,
  ChangedProxyConfig,
  OtelStorage,
  NewCertificate,
  NewOtelStorage,
  ProxyConfigRollout,
  CreatedApiKey,
  CreatedProxyToken,
  FinishedLogin,
  GoogleLogin,
  Integration,
  IntegrationPage,
  Invitation,
  LoginOptions,
  LoginServiceState,
  Me,
  Member,
  NewApi,
  NewIntegration,
  NewInvitation,
  NewLoginService,
  NewObservabilitySource,
  StackSource,
  NewProxyConfig,
  ObservabilitySource,
  OpampServer,
  OpenInvitation,
  Organization,
  PasswordLink,
  Proxy,
  ProxyPage,
  ProxyView,
  ProxyConfig,
  ProxyToken,
  Query,
  QueryAnswer,
  Read,
  RecoveryLogin,
  Role,
  SpecDifferenceList,
  SpecDownloadLink,
  SpecFile,
  SpecVersion,
  StartedLogin,
  StartedSpecVersion,
  Tags,
} from './read.ts';

// Refused is an answer that says no. Its message is for the user.
export class Refused extends Error {
  readonly status: number;
  readonly errors: readonly BrokenRule[];

  constructor(status: number, detail: string, errors: readonly BrokenRule[]) {
    super(detail);
    this.name = 'Refused';
    this.status = status;
    this.errors = errors;
  }

  // of says what is wrong at a place of the request, such as body.name,
  // or inside it.
  of(place: string): string {
    const isThere = (at: string): boolean => at === place || at.startsWith(`${place}.`) || at.startsWith(`${place}[`);
    return this.errors.find((error) => isThere(error.place))?.detail ?? '';
  }
}

export function isRefused(error: unknown, status: number): boolean {
  return error instanceof Refused && error.status === status;
}

// messageOf is what to tell the user about an error.
export function messageOf(error: unknown): string {
  if (error instanceof Refused) {
    if (error.status >= 500 || error.message === '')
      return `The control plane had a problem (${error.status}). Try again in a moment.`;
    return sentence(error.errors[0]?.detail ?? error.message);
  }
  if (error instanceof TypeError && error.message.startsWith('the control plane')) return sentence(error.message);
  if (error instanceof DOMException && error.name !== 'AbortError')
    return 'The file changed since you chose it, or cannot be read. Choose it again.';
  return 'The control plane does not answer. Check your connection.';
}

function sentence(text: string): string {
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}${text.endsWith('.') ? '' : '.'}`;
}

type Method = 'GET' | 'POST' | 'PUT' | 'DELETE';

const sessionPath = '/api/v1/session';

const sessionEnded = 'hotline:session-ended';

// whenLoggedOut tells of a call that needs a session and has none any more.
// It gives a function that stops it.
export function whenLoggedOut(tell: () => void): () => void {
  window.addEventListener(sessionEnded, tell);
  return () => {
    window.removeEventListener(sessionEnded, tell);
  };
}

// leaving is true while the user logs out: no page may start a call then.
let leaving = false;
let open = new AbortController();
const underWay = new Set<Promise<unknown>>();

function sent(body: object | undefined, organization: string | undefined): RequestInit {
  const headers = new Headers();
  if (organization !== undefined) headers.set('X-Org', organization);
  if (body === undefined) return { headers };
  if (body instanceof Blob) {
    headers.set('Content-Type', 'application/octet-stream');
    return { body, headers };
  }
  headers.set('Content-Type', 'application/json');
  return { body: JSON.stringify(body), headers };
}

async function send(method: Method, path: string, body?: object, organization?: string): Promise<Response> {
  if (leaving && path !== sessionPath) throw new Error('the user is logging out');
  const response = await fetch(path, {
    method,
    signal: path === sessionPath ? null : open.signal,
    ...sent(body, organization),
  });
  if (response.ok) return response;
  // Something on the way may answer with a page.
  const answer: unknown = await response.json().catch(() => null);
  const { detail, errors } = read.problem(answer);
  if (response.status === 401) window.dispatchEvent(new Event(sessionEnded));
  throw new Refused(response.status, detail, errors);
}

async function counted<T>(call: Promise<T>): Promise<T> {
  underWay.add(call);
  try {
    return await call;
  } finally {
    underWay.delete(call);
  }
}

interface Calls {
  get: <T>(path: string, reader: Read<T>) => Promise<T>;
  ask: <T>(path: string, body: object, reader: Read<T>, method?: Method) => Promise<T>;
  act: (method: Method, path: string, body?: object) => Promise<void>;
}

// inside are the calls inside an organization. Those without one are about the user, all
// organizations or a one-time link.
function inside(organization?: string): Calls {
  return {
    get: (path, reader) =>
      counted(send('GET', path, undefined, organization).then(async (response) => reader(await response.json()))),
    ask: (path, body, reader, method = 'POST') =>
      counted(send(method, path, body, organization).then(async (response) => reader(await response.json()))),
    act: async (method, path, body) => {
      await counted(send(method, path, body, organization));
    },
  };
}

const { get, ask, act } = inside();

export const getMe = (): Promise<Me> => get('/api/v1/me', read.me);

export const logIn = (email: string, password: string): Promise<void> => act('POST', sessionPath, { email, password });

export const getLoginOptions = (): Promise<LoginOptions> => get('/api/v1/login-options', read.loginOptions);

export const startGoogleLogin = (): Promise<StartedLogin> => ask('/api/v1/google-login', {}, read.startedLogin);

export const logInWithGoogle = (login: GoogleLogin): Promise<void> => act('POST', '/api/v1/google-session', login);

const servicePath = (loginName: string): string => `/api/v1/login-services/${encodeURIComponent(loginName)}`;

export const startServiceLogin = (loginName: string): Promise<StartedLogin> =>
  ask(`${servicePath(loginName)}/login`, {}, read.startedLogin);

export const logInWithService = (loginName: string, login: FinishedLogin): Promise<void> =>
  act('POST', `${servicePath(loginName)}/session`, login);

export const logInWithRecoveryCode = (loginName: string, login: RecoveryLogin): Promise<void> =>
  act('POST', `${servicePath(loginName)}/recovery-session`, login);

const loginServicePath = '/api/v1/login-service';

export const getLoginService = (organization: string): Promise<LoginServiceState> =>
  inside(organization).get(loginServicePath, read.loginServiceState);

export const saveLoginService = (organization: string, service: NewLoginService): Promise<void> =>
  inside(organization).act('PUT', loginServicePath, service);

export const testLoginService = (organization: string): Promise<StartedLogin> =>
  inside(organization).ask(`${loginServicePath}/test`, {}, read.startedLogin);

// switchOnLoginService and createRecoveryCodes give the new codes.
export const switchOnLoginService = (organization: string, login: FinishedLogin): Promise<string[]> =>
  inside(organization).ask(`${loginServicePath}/switch-on`, login, read.recoveryCodes);

export const createRecoveryCodes = (organization: string): Promise<string[]> =>
  inside(organization).ask('/api/v1/recovery-codes', {}, read.recoveryCodes);

// logOut waits for the calls under way: a reply that came after it could
// bring a new cookie. One that takes too long is given up.
export async function logOut(): Promise<void> {
  leaving = true;
  try {
    const late = window.setTimeout(() => {
      open.abort();
    }, 2000);
    await Promise.allSettled(underWay);
    window.clearTimeout(late);
    await act('DELETE', sessionPath);
  } finally {
    leaving = false;
    open = new AbortController();
  }
}

const apiPath = (id: string): string => `/api/v1/apis/${encodeURIComponent(id)}`;

export const listApis = (organization: string): Promise<Api[]> => inside(organization).get('/api/v1/apis', read.apis);

export const getApi = (organization: string, id: string): Promise<Api> =>
  inside(organization).get(apiPath(id), read.api);

export const createApi = (organization: string, api: NewApi): Promise<Api> =>
  inside(organization).ask('/api/v1/apis', api, read.api);

export const changeApi = (organization: string, id: string, api: NewApi): Promise<Api> =>
  inside(organization).ask(apiPath(id), api, read.api, 'PUT');

export const deleteApi = (organization: string, id: string): Promise<void> =>
  inside(organization).act('DELETE', apiPath(id));

const integrationPath = (id: string): string => `/api/v1/integrations/${encodeURIComponent(id)}`;

// listIntegrations gives the first ones that fit. An empty search or api is
// none.
export function listIntegrations(
  organization: string,
  { search, apiId, limit }: { search: string; apiId: string; limit: number },
): Promise<IntegrationPage> {
  const query = new URLSearchParams({ limit: String(limit) });
  if (search !== '') query.set('search', search);
  if (apiId !== '') query.set('apiId', apiId);
  return inside(organization).get(`/api/v1/integrations?${query.toString()}`, read.integrationPage);
}

export const getIntegration = (organization: string, id: string): Promise<Integration> =>
  inside(organization).get(integrationPath(id), read.integration);

export const createIntegration = (organization: string, integration: NewIntegration): Promise<Integration> =>
  inside(organization).ask('/api/v1/integrations', integration, read.integration);

export const changeIntegration = (
  organization: string,
  id: string,
  integration: NewIntegration,
): Promise<Integration> => inside(organization).ask(integrationPath(id), integration, read.integration, 'PUT');

export const deleteIntegration = (organization: string, id: string): Promise<void> =>
  inside(organization).act('DELETE', integrationPath(id));

// listProxies gives a page of the proxies that fit. An empty search, view or
// after is none.
export function listProxies(
  organization: string,
  { view, search, after, limit }: { view: ProxyView | ''; search: string; after: string; limit: number },
): Promise<ProxyPage> {
  const query = new URLSearchParams({ limit: String(limit) });
  if (view !== '') query.set('view', view);
  if (search !== '') query.set('search', search);
  if (after !== '') query.set('after', after);
  return inside(organization).get(`/api/v1/proxies?${query.toString()}`, read.proxyPage);
}

// allProxies follows the pages to the last, for the pages that need every
// proxy.
export async function allProxies(organization: string, after = ''): Promise<Proxy[]> {
  const page = await listProxies(organization, { view: '', search: '', after, limit: 500 });
  if (page.next === undefined) return page.proxies;
  return [...page.proxies, ...(await allProxies(organization, page.next))];
}

const observabilitySourcePath = '/api/v1/observability-source';

// getObservabilitySource is the organization's source, a 404 while it has none.
export const getObservabilitySource = (organization: string): Promise<ObservabilitySource> =>
  inside(organization).get(observabilitySourcePath, read.observabilitySource);

// saveObservabilitySource tests each part of the source, and saves it once all
// three answered.
export const saveObservabilitySource = (organization: string, source: NewObservabilitySource): Promise<void> =>
  inside(organization).act('PUT', observabilitySourcePath, source);

// lookUpGrafanaCloudStack is the source of a stack of Grafana Cloud, for the
// admin to save with the token.
export const lookUpGrafanaCloudStack = (organization: string, stack: string, token: string): Promise<StackSource> =>
  inside(organization).ask(`${observabilitySourcePath}/grafana-cloud`, { stack, token }, read.stackSource);

// runQuery asks the organization's observability source.
export const runQuery = (organization: string, query: Query): Promise<QueryAnswer> =>
  inside(organization).ask('/api/v1/queries', query, read.queryAnswer);

const proxyConfigPath = (id: string): string => `/api/v1/proxy-configs/${encodeURIComponent(id)}`;

export const listProxyConfigs = (organization: string): Promise<ProxyConfig[]> =>
  inside(organization).get('/api/v1/proxy-configs', read.proxyConfigs);

// listProxyConfigVersions gives the newest version first.
export const listProxyConfigVersions = (organization: string, id: string): Promise<ProxyConfig[]> =>
  inside(organization).get(`${proxyConfigPath(id)}/versions`, read.proxyConfigVersions);

export const createProxyConfig = (organization: string, config: NewProxyConfig): Promise<ProxyConfig> =>
  inside(organization).ask('/api/v1/proxy-configs', config, read.proxyConfig);

export const changeProxyConfig = (organization: string, id: string, config: ChangedProxyConfig): Promise<ProxyConfig> =>
  inside(organization).ask(proxyConfigPath(id), config, read.proxyConfig, 'PUT');

export const deleteProxyConfig = (organization: string, id: string): Promise<void> =>
  inside(organization).act('DELETE', proxyConfigPath(id));

// getProxyConfigRollout counts how far the newest version reached its proxies.
export const getProxyConfigRollout = (organization: string, id: string): Promise<ProxyConfigRollout> =>
  inside(organization).get(`${proxyConfigPath(id)}/rollout`, read.proxyConfigRollout);

// OTel storages and certificates are shared by proxy configs, by their ids.
const otelStoragePath = (id: string): string => `/api/v1/otel-storages/${encodeURIComponent(id)}`;
const certificatePath = (id: string): string => `/api/v1/certificates/${encodeURIComponent(id)}`;

export const listOtelStorages = (organization: string): Promise<OtelStorage[]> =>
  inside(organization).get('/api/v1/otel-storages', read.otelStorages);

export const getOtelStorage = (organization: string, id: string): Promise<OtelStorage> =>
  inside(organization).get(otelStoragePath(id), read.otelStorage);

export const createOtelStorage = (organization: string, otelStorage: NewOtelStorage): Promise<OtelStorage> =>
  inside(organization).ask('/api/v1/otel-storages', otelStorage, read.otelStorage);

export const changeOtelStorage = (
  organization: string,
  id: string,
  otelStorage: NewOtelStorage & { version: number },
): Promise<OtelStorage> => inside(organization).ask(otelStoragePath(id), otelStorage, read.otelStorage, 'PUT');

export const deleteOtelStorage = (organization: string, id: string): Promise<void> =>
  inside(organization).act('DELETE', otelStoragePath(id));

export const listCertificates = (organization: string): Promise<Certificate[]> =>
  inside(organization).get('/api/v1/certificates', read.certificates);

export const getCertificate = (organization: string, id: string): Promise<Certificate> =>
  inside(organization).get(certificatePath(id), read.certificate);

export const createCertificate = (organization: string, certificate: NewCertificate): Promise<Certificate> =>
  inside(organization).ask('/api/v1/certificates', certificate, read.certificate);

export const changeCertificate = (
  organization: string,
  id: string,
  certificate: NewCertificate & { version: number },
): Promise<Certificate> => inside(organization).ask(certificatePath(id), certificate, read.certificate, 'PUT');

export const deleteCertificate = (organization: string, id: string): Promise<void> =>
  inside(organization).act('DELETE', certificatePath(id));

export const listApiKeys = (organization: string): Promise<ApiKey[]> =>
  inside(organization).get('/api/v1/api-keys', read.apiKeys);

export const createApiKey = (
  organization: string,
  name: string,
  capabilities: readonly Capability[],
  endsAt: string | undefined,
): Promise<CreatedApiKey> =>
  inside(organization).ask('/api/v1/api-keys', { name, capabilities, endsAt }, read.createdApiKey);

export const deleteApiKey = (organization: string, id: string): Promise<void> =>
  inside(organization).act('DELETE', `/api/v1/api-keys/${encodeURIComponent(id)}`);

export const listProxyTokens = (organization: string): Promise<ProxyToken[]> =>
  inside(organization).get('/api/v1/proxy-tokens', read.proxyTokens);

export const createProxyToken = (organization: string, name: string, tags: Tags): Promise<CreatedProxyToken> =>
  inside(organization).ask('/api/v1/proxy-tokens', { name, tags }, read.createdProxyToken);

// getOpampServer is where proxies connect, with an empty url when whoever runs
// the control plane did not say.
export const getOpampServer = (): Promise<OpampServer> => get('/api/v1/opamp-server', read.opampServer);

export const deleteProxyToken = (organization: string, id: string): Promise<void> =>
  inside(organization).act('DELETE', `/api/v1/proxy-tokens/${encodeURIComponent(id)}`);

export const listOrganizations = (): Promise<Organization[]> => get('/api/v1/organizations', read.organizations);

export const createOrganization = (name: string): Promise<Organization> =>
  ask('/api/v1/organizations', { name }, read.organization);

export const inviteFirstAdmin = (organization: string, email: string): Promise<NewInvitation> =>
  ask(`/api/v1/organizations/${encodeURIComponent(organization)}/first-admin`, { email }, read.newInvitation);

export const becomeFirstAdmin = (organization: string): Promise<void> =>
  act('POST', `/api/v1/organizations/${encodeURIComponent(organization)}/first-admin/me`);

export const listMembers = (organization: string): Promise<Member[]> =>
  inside(organization).get('/api/v1/members', read.members);

const memberPath = (user: string): string => `/api/v1/members/${encodeURIComponent(user)}`;

export const changeRole = (organization: string, user: string, role: Role): Promise<void> =>
  inside(organization).act('PUT', memberPath(user), { role });

export const removeMember = (organization: string, user: string): Promise<void> =>
  inside(organization).act('DELETE', memberPath(user));

export const createPasswordLink = (organization: string, user: string): Promise<PasswordLink> =>
  inside(organization).ask(`${memberPath(user)}/password-link`, {}, read.passwordLink);

export const listInvitations = (organization: string): Promise<Invitation[]> =>
  inside(organization).get('/api/v1/invitations', read.invitations);

export const inviteMember = (organization: string, email: string, role: Role): Promise<NewInvitation> =>
  inside(organization).ask('/api/v1/invitations', { email, role }, read.newInvitation);

export const withdrawInvitation = (organization: string, id: string): Promise<void> =>
  inside(organization).act('DELETE', `/api/v1/invitations/${encodeURIComponent(id)}`);

// listSpecs gives the latest version of each spec.
export const listSpecs = (organization: string): Promise<SpecVersion[]> =>
  inside(organization).get('/api/v1/specs', read.specs);

const versionsPath = (spec: string): string => `/api/v1/specs/${encodeURIComponent(spec)}/versions`;

const versionPath = (version: string): string => `/api/v1/spec-versions/${encodeURIComponent(version)}`;

// listSpecVersions gives the newest version first.
export const listSpecVersions = (organization: string, spec: string): Promise<SpecVersion[]> =>
  inside(organization).get(versionsPath(spec), read.specVersions);

// createSpec imports the first version from a web address, or without one gives
// the link to upload it to.
export const createSpec = (organization: string, name: string, url?: string): Promise<StartedSpecVersion> =>
  inside(organization).ask('/api/v1/specs', { name, ...from(url) }, read.startedSpecVersion);

// startSpecVersion does the same for the next version, or again for one that is not
// ready.
export const startSpecVersion = (organization: string, spec: string, url?: string): Promise<StartedSpecVersion> =>
  inside(organization).ask(versionsPath(spec), from(url), read.startedSpecVersion);

const from = (url: string | undefined): object => (url === undefined ? {} : { from: { url } });

export const getSpecVersion = (organization: string, version: string): Promise<SpecVersion> =>
  inside(organization).get(versionPath(version), read.specVersion);

export const uploadSpecFile = (uploadUrl: string, file: Blob): Promise<void> => act('PUT', uploadUrl, file);

export const checkSpecVersion = (organization: string, version: string): Promise<void> =>
  inside(organization).act('POST', `${versionPath(version)}/check`);

// listSpecDifferences compares a version with an older one.
export const listSpecDifferences = (
  organization: string,
  version: string,
  older: string,
): Promise<SpecDifferenceList> =>
  inside(organization).get(
    `${versionPath(version)}/differences?from=${encodeURIComponent(older)}`,
    read.specDifferences,
  );

// createSpecDownloadLink gives a link to a file of a version, as it came or as the
// proxies get it. It works without a login for a few minutes.
export const createSpecDownloadLink = (
  organization: string,
  version: string,
  file: SpecFile,
): Promise<SpecDownloadLink> =>
  inside(organization).ask(`${versionPath(version)}/download-link`, { file }, read.specDownloadLink);

// readSpecFile gives the text of a version as it came, as one file.
export async function readSpecFile(organization: string, version: string): Promise<string> {
  const { url } = await createSpecDownloadLink(organization, version, 'joined');
  return counted(send('GET', url).then((response) => response.text()));
}

export const openInvitation = (token: string): Promise<OpenInvitation> =>
  ask('/api/v1/invitation', { token }, read.openInvitation);

export const acceptInvitation = (token: string, password: string): Promise<void> =>
  act('POST', '/api/v1/invitation/accept', { token, password });

export const setPassword = (token: string, password: string): Promise<void> =>
  act('POST', '/api/v1/password', { token, password });
