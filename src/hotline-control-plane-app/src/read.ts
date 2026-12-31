// What the control plane answers is unknown until it is read here, so a page
// never works with something other than its type says. The types come from the
// API's OpenAPI file: a field that changes there does not compile here.
import type { components } from './api.gen.ts';

type Schemas = components['schemas'];
export type Me = Schemas['Me'];
export type Membership = Schemas['Membership'];
export type Organization = Schemas['Organization'];
export type Api = Schemas['Api'];
export type NewApi = Schemas['NewApi'];
export type Integration = Schemas['Integration'];
export type NewIntegration = Schemas['NewIntegration'];
export type IntegrationPage = Schemas['IntegrationPage'];
export type Proxy = Schemas['Proxy'];
export type ProxyPage = Schemas['ProxyPage'];
export type ProxyView = Schemas['ProxyView'];
export type ProxyConfig = Schemas['ProxyConfig'];
export type NewProxyConfig = Schemas['NewProxyConfig'];
export type ChangedProxyConfig = Schemas['ChangedProxyConfig'];
export type OtelStorage = Schemas['OtelStorage'];
export type NewOtelStorage = Schemas['NewOtelStorage'];
export type Certificate = Schemas['Certificate'];
export type NewCertificate = Schemas['NewCertificate'];
export type ProxyConfigRollout = Schemas['ProxyConfigRollout'];
export type ApiKey = Schemas['ApiKey'];
export type Capability = Schemas['Capability'];
export type CreatedApiKey = Schemas['CreatedApiKey'];
export type ProxyToken = Schemas['ProxyToken'];
export type CreatedProxyToken = Schemas['CreatedProxyToken'];
export type LoginOptions = Schemas['LoginOptions'];
export type StartedLogin = Schemas['StartedLogin'];
export type FinishedLogin = Schemas['FinishedLogin'];
export type RecoveryLogin = Schemas['RecoveryLogin'];
export type LoginService = Schemas['LoginService'];
export type NewLoginService = Schemas['NewLoginService'];
export type LoginServiceState = Schemas['LoginServiceState'];
export type GoogleLogin = Schemas['GoogleLogin'];
export type OpenInvitation = Schemas['OpenInvitation'];
export type Role = Schemas['Role'];
export type Member = Schemas['Member'];
export type Invitation = Schemas['Invitation'];
export type NewInvitation = Schemas['NewInvitation'];
export type PasswordLink = Schemas['PasswordLink'];
export type OpampServer = Schemas['OpampServer'];
export type Tags = Schemas['Tags'];
export type SpecFile = Schemas['SpecFile'];
export type SpecDifference = Schemas['SpecDifference'];
export type SpecDifferenceList = Schemas['SpecDifferenceList'];
export type SpecDownloadLink = Schemas['SpecDownloadLink'];
export type SpecVersion = Schemas['SpecVersion'];
export type StartedSpecVersion = Schemas['StartedSpecVersion'];
export type BrokenRule = Schemas['BrokenRule'];
export type Query = Schemas['Query'];
export type QueryAnswer = Schemas['QueryAnswer'];
export type ProxySeries = Schemas['ProxySeries'];
export type Point = Schemas['Point'];
export type ObservabilitySourcePart = Schemas['ObservabilitySourcePart'];
export type ObservabilitySource = Schemas['ObservabilitySource'];
export type NewObservabilitySource = Schemas['NewObservabilitySource'];
export type StackSource = Schemas['StackSource'];

export type Read<T> = (value: unknown) => T;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function wrong(expected: string, value: unknown): TypeError {
  return new TypeError(`the control plane answered with ${typeof value} in place of ${expected}`);
}

function record(value: unknown): Record<string, unknown> {
  if (!isRecord(value)) throw wrong('an object', value);
  return value;
}

function text(value: unknown): string {
  if (typeof value !== 'string') throw wrong('a text', value);
  return value;
}

function count(value: unknown): number {
  if (typeof value !== 'number') throw wrong('a number', value);
  return value;
}

function yesNo(value: unknown): boolean {
  if (typeof value !== 'boolean') throw wrong('yes or no', value);
  return value;
}

function each<T>(value: unknown, read: Read<T>): T[] {
  if (!Array.isArray(value)) throw wrong('a list', value);
  return value.map((item: unknown) => read(item));
}

function oneOf<const T extends string>(value: unknown, words: readonly T[]): T {
  const found = words.find((word) => word === value);
  if (found === undefined) throw wrong(words.join(' or '), value);
  return found;
}

const role = (value: unknown): Role => oneOf(value, ['admin', 'viewer']);

export function organization(value: unknown): Organization {
  const o = record(value);
  return { id: text(o['id']), name: text(o['name']) };
}

export const organizations: Read<Organization[]> = (value) => each(record(value)['organizations'], organization);

function member(value: unknown): Member {
  const o = record(value);
  return { id: text(o['id']), email: text(o['email']), role: role(o['role']) };
}

export const members: Read<Member[]> = (value) => each(record(value)['members'], member);

function invitation(value: unknown): Invitation {
  const o = record(value);
  return { ...member(value), endsAt: text(o['endsAt']) };
}

export const invitations: Read<Invitation[]> = (value) => each(record(value)['invitations'], invitation);

export function newInvitation(value: unknown): NewInvitation {
  const o = record(value);
  return { invitation: invitation(o['invitation']), token: text(o['token']) };
}

export function passwordLink(value: unknown): PasswordLink {
  const o = record(value);
  return { token: text(o['token']), endsAt: text(o['endsAt']) };
}

function tags(value: unknown): Tags {
  return Object.fromEntries(Object.entries(record(value)).map(([name, tag]) => [name, text(tag)]));
}

function membership(value: unknown): Membership {
  const o = record(value);
  return { organization: organization(o['organization']), role: role(o['role']), ...loginNameOf(o) };
}

// loginNameOf is there for an organization with its own login service.
function loginNameOf(o: Record<string, unknown>): { loginName?: string } {
  return o['loginName'] === undefined ? {} : { loginName: text(o['loginName']) };
}

export function me(value: unknown): Me {
  const o = record(value);
  return {
    id: text(o['id']),
    email: text(o['email']),
    serverAdmin: yesNo(o['serverAdmin']),
    memberships: each(o['memberships'], membership),
    elsewhere: each(o['elsewhere'], membership),
  };
}

export function api(value: unknown): Api {
  const o = record(value);
  return {
    id: text(o['id']),
    name: text(o['name']),
    hosts: each(o['hosts'], text),
    specVersionId: text(o['specVersionId']),
    specId: text(o['specId']),
    specName: text(o['specName']),
    specVersionNumber: count(o['specVersionNumber']),
    integrationCount: count(o['integrationCount']),
    createdAt: text(o['createdAt']),
  };
}

export const apis: Read<Api[]> = (value) => each(record(value)['apis'], api);

export function integration(value: unknown): Integration {
  const o = record(value);
  return {
    id: text(o['id']),
    name: text(o['name']),
    apiIds: each(o['apiIds'], text),
    tags: tags(o['tags']),
    createdAt: text(o['createdAt']),
  };
}

export function integrationPage(value: unknown): IntegrationPage {
  const o = record(value);
  return {
    integrations: each(o['integrations'], integration),
    ...(o['next'] === undefined ? {} : { next: text(o['next']) }),
  };
}

function proxy(value: unknown): Proxy {
  const o = record(value);
  return {
    id: text(o['id']),
    proxyTokenId: text(o['proxyTokenId']),
    tags: tags(o['tags']),
    version: text(o['version']),
    serviceInstanceId: text(o['serviceInstanceId']),
    connected: yesNo(o['connected']),
    lastSeenAt: text(o['lastSeenAt']),
    state: oneOf(o['state'], ['sent', 'applied', 'idle', 'orphaned', 'failed', 'refused']),
    problem: text(o['problem']),
    ...(o['proxyConfigId'] === undefined ? {} : { proxyConfigId: text(o['proxyConfigId']) }),
    ...(o['proxyConfigVersion'] === undefined ? {} : { proxyConfigVersion: count(o['proxyConfigVersion']) }),
  };
}

export function proxyConfig(value: unknown): ProxyConfig {
  const o = record(value);
  return {
    id: text(o['id']),
    name: text(o['name']),
    tags: tags(o['tags']),
    listeners: record(o['listeners']),
    ...(o['certs'] === undefined ? {} : { certs: record(o['certs']) }),
    exporters: each(o['exporters'], record),
    ...(o['telemetry'] === undefined ? {} : { telemetry: record(o['telemetry']) }),
    ...(o['records'] === undefined ? {} : { records: record(o['records']) }),
    ...(o['ledger'] === undefined ? {} : { ledger: record(o['ledger']) }),
    ...(o['specChecks'] === undefined ? {} : { specChecks: record(o['specChecks']) }),
    ...(o['otelStorages'] === undefined ? {} : { otelStorages: each(o['otelStorages'], otelStorage) }),
    ...(o['certificates'] === undefined ? {} : { certificates: each(o['certificates'], certificate) }),
    ...(o['telemetryOtelStorageId'] === undefined ? {} : { telemetryOtelStorageId: text(o['telemetryOtelStorageId']) }),
    version: count(o['version']),
    savedAt: text(o['savedAt']),
  };
}

export function otelStorage(value: unknown): OtelStorage {
  const o = record(value);
  return {
    id: text(o['id']),
    name: text(o['name']),
    settings: record(o['settings']),
    version: count(o['version']),
    changedAt: text(o['changedAt']),
  };
}

export function certificate(value: unknown): Certificate {
  const o = record(value);
  const settings = record(o['settings']);
  return {
    id: text(o['id']),
    name: text(o['name']),
    settings: { cert: text(settings['cert']), key: text(settings['key']) },
    version: count(o['version']),
    changedAt: text(o['changedAt']),
  };
}

export const otelStorages: Read<OtelStorage[]> = (value) => each(record(value)['otelStorages'], otelStorage);

export const certificates: Read<Certificate[]> = (value) => each(record(value)['certificates'], certificate);

export function proxyConfigRollout(value: unknown): ProxyConfigRollout {
  const o = record(value);
  return {
    version: count(o['version']),
    savedAt: text(o['savedAt']),
    onVersion: count(o['onVersion']),
    taking: count(o['taking']),
    notConnected: count(o['notConnected']),
    failed: each(o['failed'], (item) => {
      const f = record(item);
      return { problem: text(f['problem']), proxies: count(f['proxies']) };
    }),
    programs: each(o['programs'], (item) => {
      const p = record(item);
      return { version: text(p['version']), proxies: count(p['proxies']) };
    }),
  };
}

export const proxyConfigs: Read<ProxyConfig[]> = (value) => each(record(value)['proxyConfigs'], proxyConfig);

export const proxyConfigVersions: Read<ProxyConfig[]> = (value) => each(record(value)['versions'], proxyConfig);

export function proxyPage(value: unknown): ProxyPage {
  const o = record(value);
  const counts = record(o['counts']);
  return {
    proxies: each(o['proxies'], proxy),
    counts: {
      all: count(counts['all']),
      attention: count(counts['attention']),
      connected: count(counts['connected']),
      notConnected: count(counts['notConnected']),
    },
    ...(o['next'] === undefined ? {} : { next: text(o['next']) }),
  };
}

function point(value: unknown): Point {
  const o = record(value);
  return { at: text(o['at']), value: count(o['value']) };
}

function proxySeries(value: unknown): ProxySeries {
  const o = record(value);
  const series: ProxySeries = { serviceInstanceId: text(o['serviceInstanceId']), points: each(o['points'], point) };
  if (o['labels'] !== undefined) series.labels = tags(o['labels']);
  return series;
}

export const queryAnswer: Read<QueryAnswer> = (value) => ({ series: each(record(value)['series'], proxySeries) });

function proxyToken(value: unknown): ProxyToken {
  const o = record(value);
  return { id: text(o['id']), name: text(o['name']), tags: tags(o['tags']), createdAt: text(o['createdAt']) };
}

export const proxyTokens: Read<ProxyToken[]> = (value) => each(record(value)['proxyTokens'], proxyToken);

export function createdProxyToken(value: unknown): CreatedProxyToken {
  const o = record(value);
  return { proxyToken: proxyToken(o['proxyToken']), token: text(o['token']) };
}

// capabilities has every capability of the API as a key, so the type check fails
// when one is left out, as the API keys page did once with a new kind.
const capabilities: Record<Capability, true> = {
  'integrations:read': true,
  'integrations:write': true,
  'integrations:delete': true,
  'apis:read': true,
  'apis:write': true,
  'apis:delete': true,
  'specs:read': true,
  'specs:write': true,
  'proxies:read': true,
  'proxy-configs:read': true,
  'proxy-configs:write': true,
  'proxy-configs:delete': true,
  'otel-storages:read': true,
  'otel-storages:write': true,
  'otel-storages:delete': true,
  'certificates:read': true,
  'certificates:write': true,
  'certificates:delete': true,
  'metrics:read': true,
};

const isCapability = (value: unknown): value is Capability =>
  typeof value === 'string' && Object.hasOwn(capabilities, value);

function capability(value: unknown): Capability {
  if (isCapability(value)) return value;
  throw wrong(Object.keys(capabilities).join(' or '), value);
}

function apiKey(value: unknown): ApiKey {
  const o = record(value);
  return {
    id: text(o['id']),
    name: text(o['name']),
    capabilities: each(o['capabilities'], capability),
    ...(o['endsAt'] === undefined ? {} : { endsAt: text(o['endsAt']) }),
    createdAt: text(o['createdAt']),
    ...(o['lastUsedAt'] === undefined ? {} : { lastUsedAt: text(o['lastUsedAt']) }),
  };
}

export const apiKeys: Read<ApiKey[]> = (value) => each(record(value)['apiKeys'], apiKey);

export function createdApiKey(value: unknown): CreatedApiKey {
  const o = record(value);
  return { apiKey: apiKey(o['apiKey']), key: text(o['key']) };
}

export const loginOptions: Read<LoginOptions> = (value) => ({ google: yesNo(record(value)['google']) });

export function startedLogin(value: unknown): StartedLogin {
  const o = record(value);
  return { url: text(o['url']), secret: text(o['secret']) };
}

function loginService(value: unknown): LoginService {
  const o = record(value);
  return {
    name: text(o['name']),
    returnAddress: text(o['returnAddress']),
    provider: text(o['provider']),
    clientId: text(o['clientId']),
    savedAt: text(o['savedAt']),
  };
}

export function loginServiceState(value: unknown): LoginServiceState {
  const o = record(value);
  return {
    canSave: yesNo(o['canSave']),
    recoveryCodesLeft: count(o['recoveryCodesLeft']),
    ...(o['current'] === undefined ? {} : { current: loginService(o['current']) }),
    ...(o['untested'] === undefined ? {} : { untested: loginService(o['untested']) }),
  };
}

function observabilitySourcePart(value: unknown): ObservabilitySourcePart {
  const o = record(value);
  return { address: text(o['address']), user: text(o['user']) };
}

export function observabilitySource(value: unknown): ObservabilitySource {
  const o = record(value);
  return {
    pushAddress: text(o['pushAddress']),
    metrics: observabilitySourcePart(o['metrics']),
    logs: observabilitySourcePart(o['logs']),
    traces: observabilitySourcePart(o['traces']),
    inMemory: yesNo(o['inMemory']),
    ...(o['savedAt'] === undefined ? {} : { savedAt: text(o['savedAt']) }),
  };
}

export function stackSource(value: unknown): StackSource {
  const o = record(value);
  return {
    pushAddress: text(o['pushAddress']),
    metrics: observabilitySourcePart(o['metrics']),
    logs: observabilitySourcePart(o['logs']),
    traces: observabilitySourcePart(o['traces']),
  };
}

export const recoveryCodes: Read<string[]> = (value) => each(record(value)['codes'], text);

export const opampServer: Read<OpampServer> = (value) => ({ url: text(record(value)['url']) });

export function specVersion(value: unknown): SpecVersion {
  const o = record(value);
  return {
    id: text(o['id']),
    specId: text(o['specId']),
    specName: text(o['specName']),
    number: count(o['number']),
    state: oneOf(o['state'], ['fetching', 'waiting', 'checking', 'ready', 'failed']),
    ...(o['importedFrom'] === undefined ? {} : { importedFrom: text(o['importedFrom']) }),
    problems: each(o['problems'], text),
    changes: each(o['changes'], text),
    size: count(o['size']),
    createdAt: text(o['createdAt']),
  };
}

export const specs: Read<SpecVersion[]> = (value) => each(record(value)['specs'], specVersion);

export const specVersions: Read<SpecVersion[]> = (value) => each(record(value)['versions'], specVersion);

export function startedSpecVersion(value: unknown): StartedSpecVersion {
  const o = record(value);
  return {
    version: specVersion(o['version']),
    ...(o['uploadUrl'] === undefined ? {} : { uploadUrl: text(o['uploadUrl']) }),
  };
}

function specDifference(value: unknown): SpecDifference {
  const o = record(value);
  return {
    kind: oneOf(o['kind'], ['added', 'removed', 'changed']),
    breaking: yesNo(o['breaking']),
    ...(o['place'] === undefined ? {} : { place: text(o['place']) }),
    text: text(o['text']),
    ...(o['before'] === undefined ? {} : { before: text(o['before']) }),
    ...(o['after'] === undefined ? {} : { after: text(o['after']) }),
    calls: each(o['calls'], text),
    callCount: count(o['callCount']),
  };
}

export function specDifferences(value: unknown): SpecDifferenceList {
  const o = record(value);
  return {
    total: count(o['total']),
    breaking: count(o['breaking']),
    differences: each(o['differences'], specDifference),
  };
}

export function specDownloadLink(value: unknown): SpecDownloadLink {
  const o = record(value);
  return { url: text(o['url']), endsAt: text(o['endsAt']) };
}

export function openInvitation(value: unknown): OpenInvitation {
  const o = record(value);
  return {
    organization: organization(o['organization']),
    email: text(o['email']),
    role: role(o['role']),
    hasAccount: yesNo(o['hasAccount']),
    ...loginNameOf(o),
  };
}

// problem reads an error, as RFC 9457 has it. One that something on the way
// answered, such as a load balancer, may be anything.
export function problem(value: unknown): { detail: string; errors: BrokenRule[] } {
  if (!isRecord(value)) return { detail: '', errors: [] };
  const errors = Array.isArray(value['errors']) ? value['errors'].filter(isRecord) : [];
  return {
    detail: typeof value['detail'] === 'string' ? value['detail'] : '',
    errors: errors.map((o) => ({ place: String(o['place']), detail: String(o['detail']) })),
  };
}
