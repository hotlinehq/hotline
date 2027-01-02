// What a proxy config says, as a form shows it and as two versions are compared.
import type { NewProxyConfig, Proxy, ProxyConfig, Tags } from './read.ts';

// A version saved before a telemetry section was needed has none. A saved one
// has copies of the secret stores it uses; one to save names them by their ids.
type Settings = Pick<NewProxyConfig, 'listeners' | 'certs' | 'exporters'> &
  Partial<Pick<NewProxyConfig, 'telemetry' | 'records' | 'ledger' | 'specChecks' | 'secretStoreIds'>> &
  Partial<Pick<ProxyConfig, 'secretStores'>>;
export type Values = Record<string, unknown>;

// The form keeps each part of a config as the config file writes it, and each field
// reads and writes one place in it, so no setting gets lost and none needs a field
// of JSON (Peter, 2026-12-31, config page Q2). Only names that people pick, those of
// listeners, certificates, headers and labels, are lines of their own, so that one
// can be typed without the others moving. key tells the lines apart while their text
// changes.

// PairLine is a name that people pick, with its value: a text, or where the proxy
// reads it on its machine.
export interface PairLine {
  key: number;
  name: string;
  value: unknown;
}

// PartLine is a listener or a certificate, under its name.
export interface PartLine {
  key: number;
  name: string;
  value: Values;
}

// ExporterLine is an OpenTelemetry collector: its otlp section, but its headers.
export interface ExporterLine {
  key: number;
  value: Values;
  headers: PairLine[];
  // sendsTelemetry says that the proxy's own numbers go to this collector too, as
  // the telemetry section (Q98).
  sendsTelemetry: boolean;
}

export interface SettingLines {
  listeners: PartLine[];
  // certs are the certificates, each read from somewhere or issued by a secret store.
  certs: PartLine[];
  // exporters are the OpenTelemetry collectors that get the records, each written
  // in the config (Peter, 2026-12-31: shared OTel storages went).
  exporters: ExporterLine[];
  // secretStores are the ids of those it uses.
  secretStores: string[];
  // telemetry is the telemetry section, but the connection that the ticked
  // collector gives it and its resource.
  telemetry: Values;
  resource: PairLine[];
  // labels are put on every record, trace and metric: the steps of
  // records.transform, as labels are their only kind.
  labels: PairLine[];
  records: Values;
  ledger: Values;
  specChecks: Values;
}

export const nextKey = (lines: readonly { key: number }[]): number => Math.max(-1, ...lines.map(({ key }) => key)) + 1;

export const isValues = (value: unknown): value is Values =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

// Reference is a setting the proxy reads from elsewhere: { env: NAME } reads a
// variable on its machine, { file: path } a file there (Peter, 2026-12-20), and
// { secretStore: id, path: path, field: name } a secret store (Peter, 2027-01-01).
// Any setting may be one (Q3). The form reads it as where it comes from and what it
// names, so that a field asks one thing, not which keys a value has.
export interface OnMachine {
  from: 'env' | 'file';
  where: string;
}

export interface InStore {
  from: 'secretStore';
  store: string;
  path: string;
  field: string;
}

export type Reference = OnMachine | InStore;

export function referenceOf(value: unknown): Reference | undefined {
  if (!isValues(value)) return undefined;
  const entries = Object.entries(value);
  const { secretStore: store, path, field } = value;
  if (entries.length === 3 && typeof store === 'string' && typeof path === 'string' && typeof field === 'string')
    return { from: 'secretStore', store, path, field };
  if (entries.length !== 1) return undefined;
  const [[from, where] = ['', '']] = entries;
  if ((from !== 'env' && from !== 'file') || typeof where !== 'string') return undefined;
  return { from, where };
}

export const referenceTo = (to: Reference): Values =>
  to.from === 'secretStore' ? { secretStore: to.store, path: to.path, field: to.field } : { [to.from]: to.where };

// movedTo is a reference that reads from somewhere else: a name or path of the
// proxy's machine stays as it was typed, and one in a store starts empty.
export function movedTo(from: Reference['from'], before: Reference | undefined, store: string): Reference {
  if (from === 'secretStore') return { from, store, path: '', field: '' };
  return { from, where: before === undefined || before.from === 'secretStore' ? '' : before.where };
}

// titleOf says what an address is, as people say it, also when the proxy reads it from
// elsewhere.
export function titleOf(address: unknown): string {
  const reference = referenceOf(address);
  if (reference === undefined) return typeof address === 'string' ? addressOf(address) : '';
  if (reference.from === 'secretStore') return `the address at ${reference.path} in a secret store`;
  return `the address in the ${reference.from === 'env' ? 'variable' : 'file'} ${reference.where}`;
}

// valueAt is what stands at a path of keys, undefined where nothing does.
export function valueAt(values: unknown, path: readonly string[]): unknown {
  let here = values;
  for (const name of path) {
    if (!isValues(here)) return undefined;
    here = here[name];
  }
  return here;
}

// withValue gives values with value at path. Undefined takes the setting out, and so
// does an empty list; a section left empty goes too, except the first keep keys of
// path, such as the kind of a listener.
export function withValue(values: Values, path: readonly string[], value: unknown, keep = 0): Values {
  const [name, ...rest] = path;
  if (name === undefined) return values;
  const inner =
    rest.length === 0 ? value : withValue(isValues(values[name]) ? values[name] : {}, rest, value, keep - 1);
  const empty =
    inner === undefined ||
    (Array.isArray(inner) && inner.length === 0) ||
    (rest.length > 0 && keep <= 0 && isValues(inner) && Object.keys(inner).length === 0);
  const { [name]: _gone, ...others } = values;
  return empty ? others : { ...values, [name]: inner };
}

// Ingress is the kind of a listener, by the part that it has (docs/proxy-listeners.md).
export type Ingress = 'plain' | 'https' | 'tunnels' | 'firewall' | 'capture' | 'socks5';

export const ingresses: readonly { kind: Ingress; name: string; says: string; part?: string; address: string }[] = [
  { kind: 'plain', name: 'Plain calls', says: 'Apps send http to the proxy.', address: 'tcp://:8080' },
  {
    kind: 'https',
    name: 'Calls with https',
    says: "Apps call the proxy's own address with https.",
    part: 'tls',
    address: 'tcp://:8443',
  },
  {
    kind: 'tunnels',
    name: 'Tunnels',
    says: 'Apps set the proxy as their http proxy.',
    part: 'connect',
    address: 'tcp://:8080',
  },
  {
    kind: 'firewall',
    name: 'Sent by a firewall',
    says: 'The firewall turns calls aside to the proxy.',
    part: 'transparent',
    address: 'tcp://:15001',
  },
  {
    kind: 'capture',
    name: 'The Mac capture app',
    says: 'Hotline Capture hands over the calls of chosen apps.',
    part: 'capture',
    address: 'unix:///var/run/hotline/capture.sock',
  },
  {
    kind: 'socks5',
    name: 'SOCKS5',
    says: 'Apps set the proxy as their SOCKS5 proxy.',
    part: 'socks5',
    address: 'tcp://:1080',
  },
];

// ingressOf is the kind of a listener. A listener that tunnels may take calls with
// https directly too, and is a tunnel.
export function ingressOf(listener: Values): Ingress {
  const order: Ingress[] = ['firewall', 'capture', 'socks5', 'tunnels', 'https'];
  return order.find((kind) => partOf(kind) in listener) ?? 'plain';
}

// partOf is the part of a listener that makes it of a kind, none for plain calls.
export const partOf = (kind: Ingress): string => ingresses.find((each) => each.kind === kind)?.part ?? '';

// newListener is one of a kind, named by its kind as no other listener is, as the
// name is only a key of the config file.
export function newListener(kind: Ingress, lines: readonly PartLine[]): PartLine {
  const part = partOf(kind);
  const address = ingresses.find((each) => each.kind === kind)?.address ?? '';
  const names = new Set(lines.map(({ name }) => name.trim()));
  let name: string = kind;
  for (let count = 2; names.has(name); count++) name = `${kind}-${count.toString()}`;
  return { key: nextKey(lines), name, value: { address, ...(part === '' ? {} : { [part]: {} }) } };
}

export const newExporter = (key: number): ExporterLine => ({
  key,
  value: { endpoint: '', queueFolder: `/var/lib/hotline/queue/${(key + 1).toString()}`, queueDisk: '1GiB' },
  headers: [],
  sendsTelemetry: false,
});

export const newSettings: SettingLines = {
  listeners: [{ key: 0, name: 'tunnels', value: { address: 'tcp://:8080', connect: {} } }],
  certs: [],
  exporters: [],
  secretStores: [],
  telemetry: {},
  resource: [],
  labels: [],
  records: {},
  ledger: {},
  specChecks: {},
};

// hourlyKeyTypes are the keys a proxy can sign batches with, the strongest first.
export const hourlyKeyTypes = ['ml-dsa-87', 'ml-dsa-65', 'ml-dsa-44', 'ed25519'];

// ownMetrics are the numbers the proxy sends about itself, which telemetry.disable
// may turn off, as hotline-proxy-config's OwnMetrics names them.
export const ownMetrics = [
  'http.server.active_requests',
  'hotline.app_tls.failures',
  'hotline.exporter.queue.size',
  'hotline.exporter.queue.oldest.age',
  'hotline.exporter.queue.disk.usage',
  'hotline.exporter.sent',
  'hotline.exporter.dropped',
  'hotline.certificate.not_after',
  'hotline.spec_check.dropped',
  'hotline.spec_check.queue.size',
  'hotline.spec_check.queue.memory.usage',
  'hotline.panics.caught',
  'hotline.integration.waiting',
  'hotline.integration.unknown',
  'hotline.integration.not_confirmed',
  'go.memory.used',
  'go.memory.allocated',
  'go.memory.limit',
  'go.memory.gc.goal',
  'go.goroutine.count',
  'process.cpu.time',
];

const pairsOf = (values: unknown): PairLine[] =>
  Object.entries(isValues(values) ? values : {}).map(([name, value], key) => ({ key, name, value }));

const partsOf = (values: unknown): PartLine[] =>
  Object.entries(isValues(values) ? values : {}).map(([name, value], key) => ({
    key,
    name,
    value: isValues(value) ? value : {},
  }));

// connection is what the telemetry section takes from the ticked collector.
const connection = new Set(['endpoint', 'headers', 'tls', 'compression', 'h2c']);

export function settingLinesOf({
  listeners,
  certs = {},
  exporters,
  telemetry = {},
  records = {},
  ledger = {},
  specChecks = {},
  secretStores = [],
}: Settings): SettingLines {
  const lines = exporters.map((exporter, key): ExporterLine => {
    const otlp = isValues(exporter['otlp']) ? exporter['otlp'] : {};
    const { headers, ...value } = otlp;
    // Headers written as nothing stay as they were written.
    if (pairsOf(headers).length === 0) return { key, value: otlp, headers: [], sendsTelemetry: false };
    return { key, value, headers: pairsOf(headers), sendsTelemetry: false };
  });
  return {
    listeners: partsOf(listeners),
    certs: partsOf(certs),
    secretStores: secretStores.map(({ id }) => id),
    ...telemetryLinesOf(lines, telemetry),
    labels: pairsOf(labelsOf(records)),
    records,
    ledger,
    specChecks,
  };
}

// labelsOf are the labels of the steps of records.transform: later labels win over
// earlier ones, as when the steps run one after another.
function labelsOf(records: Values): Values {
  const steps: unknown[] = Array.isArray(records['transform']) ? records['transform'] : [];
  const labels: Values = {};
  for (const step of steps) if (isValues(step) && isValues(step['labels'])) Object.assign(labels, step['labels']);
  return labels;
}

// collectorOf is the otlp section of a collector, as it is sent. Two headers of one
// name are said on review, so this never throws.
const collectorOf = ({ value, headers }: ExporterLine): Values =>
  headers.length === 0 ? value : { ...value, headers: Object.fromEntries(headers.map((row) => [row.name, row.value])) };

// freeNames are the keys under which people pick the names, as the proxy reads them.
const freeNames = new Set(['tags', 'labels', 'resource', 'headers']);

// sorted is a value with the keys of each object in one order, so that two written
// in another order compare the same.
const sorted = (value: unknown): unknown =>
  Array.isArray(value)
    ? value.map(sorted)
    : isValues(value)
      ? Object.fromEntries(
          Object.entries(value)
            .toSorted(([a], [b]) => (a < b ? -1 : 1))
            .map(([name, each]) => [name, sorted(each)]),
        )
      : value;

// connectionOf is what the telemetry section takes from the ticked collector. No
// headers and headers written as nothing are the same.
const connectionOf = (otlp: Values): string =>
  JSON.stringify(
    [...connection].map((name) => {
      const value = otlp[name];
      return name === 'headers' && isValues(value) && Object.keys(value).length === 0 ? null : sorted(value ?? null);
    }),
  );

// telemetryLinesOf ticks the collector whose connection the telemetry section has,
// all of it the same. A section that sends elsewhere, or in another way, stays as
// it is, and the form shows its settings apart.
function telemetryLinesOf(
  lines: ExporterLine[],
  telemetry: Values,
): Pick<SettingLines, 'exporters' | 'telemetry' | 'resource'> {
  const otlp = isValues(telemetry['otlp']) ? telemetry['otlp'] : undefined;
  if (otlp === undefined) return { exporters: lines, telemetry, resource: [] };
  const { resource, ...rest } = otlp;
  const labels = pairsOf(resource);
  // A resource written as nothing stays as it was written.
  const own = labels.length === 0 ? otlp : rest;
  const at = lines.findIndex((line) => connectionOf(collectorOf(line)) === connectionOf(own));
  return {
    exporters: lines.map((line, n) => (n === at ? { ...line, sendsTelemetry: true } : line)),
    telemetry: {
      ...telemetry,
      otlp: at === -1 ? own : Object.fromEntries(Object.entries(own).filter(([name]) => !connection.has(name))),
    },
    resource: labels,
  };
}

// WrongLine says what in a form cannot be sent.
export class WrongLine extends Error {}

// named gives an object with each line under its name, and refuses a name that is there
// twice, as one of the two would be lost.
function named<T extends { name: string }>(lines: readonly T[], what: string, read: (line: T) => unknown): Values {
  const names = lines.map(({ name }) => name.trim());
  const twice = names.find((name, at) => names.indexOf(name) !== at);
  if (twice !== undefined) throw new WrongLine(`Two ${what} have the name “${twice}”.`);
  return Object.fromEntries(lines.map((line) => [line.name.trim(), read(line)]));
}

const headersIn = (headers: readonly PairLine[]): Values => named(headers, 'headers', ({ value }) => value);

// settingsIn gives what the lines say, or throws a WrongLine.
export function settingsIn({
  listeners,
  certs,
  exporters,
  secretStores,
  telemetry,
  resource,
  labels,
  records,
  ledger,
  specChecks,
}: SettingLines): Required<Pick<Settings, 'telemetry'>> & Settings {
  const collectors = exporters.map(({ value, headers }) => ({
    otlp: headers.length === 0 ? value : { ...value, headers: headersIn(headers) },
  }));
  const written = named(labels, 'labels', ({ value }) => value);
  // Steps of labels that say what the lines say stay as they were written.
  const { transform: _transform, ...others } = records;
  const recordsNow =
    JSON.stringify(written) === JSON.stringify(labelsOf(records))
      ? records
      : { ...others, ...(labels.length === 0 ? {} : { transform: [{ labels: written }] }) };
  return {
    listeners: named(listeners, 'listeners', ({ value }) => value),
    ...(certs.length === 0 ? {} : { certs: named(certs, 'certificates', ({ value }) => value) }),
    exporters: collectors,
    ...(secretStores.length === 0 ? {} : { secretStoreIds: secretStores }),
    telemetry: telemetryIn(exporters, collectors, telemetry, resource),
    ...(Object.keys(recordsNow).length === 0 ? {} : { records: recordsNow }),
    ...(Object.keys(ledger).length === 0 ? {} : { ledger }),
    ...(Object.keys(specChecks).length === 0 ? {} : { specChecks }),
  };
}

// telemetryIn is the telemetry section: the ticked collector's connection, and the
// settings of the proxy's own numbers. Without a tick it is what it was, maybe
// nothing, which the control plane refuses with why.
function telemetryIn(
  exporters: readonly ExporterLine[],
  collectors: readonly { otlp: Values }[],
  telemetry: Values,
  resource: readonly PairLine[],
): Values {
  const ticked = exporters.flatMap(({ sendsTelemetry }, at) => (sendsTelemetry ? [collectors[at]?.otlp ?? {}] : []));
  if (ticked.length > 1) throw new WrongLine('The proxy can send its own health numbers to one place only.');
  const [from] = ticked;
  const own = isValues(telemetry['otlp']) ? telemetry['otlp'] : {};
  const written =
    resource.length === 0 ? {} : { resource: named(resource, 'labels of where the proxy runs', ({ value }) => value) };
  if (from === undefined)
    return Object.keys(written).length === 0 ? telemetry : { ...telemetry, otlp: { ...own, ...written } };
  // The tick owns the connection: none of an earlier one stays.
  const kept = Object.entries(own).filter(([name]) => !connection.has(name));
  const given = Object.entries(from).filter(([name]) => connection.has(name));
  return { ...telemetry, otlp: { ...Object.fromEntries([...kept, ...given]), ...written } };
}

type Content = Settings & { name: string; tags?: Tags };

// itemNames names each item of a list by what it is, never by where it stands: an
// exporter by the address it sends to, another item by its first setting. A name
// that comes again gets an ordinal word, such as "console, second".
function itemNames(items: readonly unknown[]): string[] {
  const used = new Set<string>();
  return items.map((item) => {
    const name = itemName(item);
    let label = name;
    for (let count = 2; used.has(label); count++) label = `${name}, ${ordinals[count] ?? `number ${count.toString()}`}`;
    used.add(label);
    return label;
  });
}

const ordinals: Record<number, string> = { 2: 'second', 3: 'third', 4: 'fourth', 5: 'fifth' };

export function itemName(item: unknown): string {
  if (typeof item === 'string') return item;
  if (!isValues(item)) return JSON.stringify(item);
  const otlp = item['otlp'];
  if (isValues(otlp) && typeof otlp['endpoint'] === 'string') return addressOf(otlp['endpoint']);
  return Object.keys(item)[0] ?? 'empty';
}

// addressOf is an endpoint without its scheme, as people say it: 127.0.0.1:4318.
export function addressOf(endpoint: string): string {
  return endpoint.replace(/^[a-z]+:\/\//, '').replace(/\/$/, '');
}

// A Setting is one single value of a config. names say where it is, as people read
// it: from its section down, an item of a list by what it is and a secret store by its
// name. The key of the map that holds it says it in what stays when those change: a
// secret store by its id, and an item of a list as keysOf gives it, by its name unless
// differencesOf pairs it with an older one.
export interface Setting {
  names: string[];
  value: string;
}

// KeysOf gives the keys of the items of the list at a path of keys.
type KeysOf = (path: readonly string[], items: readonly unknown[]) => string[];

// placesOf gives each single setting by its key, in an order that stays the same.
// lists, when given, gets the keys of the items of each list, by its path.
export function placesOf(
  content: Content,
  keysOf: KeysOf = (_path, items) => itemNames(items),
  lists?: Map<string, string[]>,
): Map<string, Setting> {
  const {
    name,
    tags = {},
    listeners,
    certs = {},
    exporters,
    telemetry = {},
    records = {},
    ledger = {},
    specChecks = {},
    secretStores = [],
  } = content;
  const places = new Map<string, Setting>([[JSON.stringify(['name']), { names: ['name'], value: name }]]);
  const add = (keys: string[], names: string[], value: unknown): void => {
    // What the proxy reads from elsewhere is one setting, as the form shows it.
    // A map whose keys people pick, such as tags, is never one: a tag may be named env.
    const reference = freeNames.has(keys.at(-1) ?? '') ? undefined : referenceOf(value);
    if (reference !== undefined) {
      places.set(JSON.stringify(keys), {
        names,
        value:
          reference.from === 'secretStore'
            ? `secret store ${reference.store}, ${reference.path}, field ${reference.field}`
            : `${reference.from === 'env' ? 'variable' : 'file'} ${reference.where}`,
      });
      return;
    }
    const items = Array.isArray(value) ? keysOf(keys, value) : [];
    if (Array.isArray(value)) lists?.set(JSON.stringify(keys), items);
    const inside: readonly [string, string, unknown][] = Array.isArray(value)
      ? itemNames(value).map((item, at) => [items[at] ?? item, item, value[at]])
      : Object.entries(isValues(value) ? value : {})
          .toSorted(([a], [b]) => (a < b ? -1 : 1))
          .map(([each, item]) => [each, each, item]);
    for (const [key, each, item] of inside) add([...keys, key], [...names, each], item);
    if (inside.length === 0) places.set(JSON.stringify(keys), { names, value: written(value) });
  };
  for (const [section, value] of Object.entries({
    tags,
    listeners,
    certs,
    exporters,
    telemetry,
    records,
    ledger,
    specChecks,
  }))
    if (Object.keys(value).length > 0) add([section], [section], value);
  // Secret stores are told by their names, as people know them.
  for (const store of secretStores) add(['secretStores', store.id], ['secretStores', store.name], store.settings);
  return places;
}

// withNames says the secret stores in a text by their names, as people know them.
export const withNames = (text: string, stores: readonly { id: string; name: string }[]): string =>
  stores.reduce((said, { id, name }) => said.replaceAll(id, name), text);

// written is a single value as people read it: a part with no settings, such as the
// kind of a listener, is on.
const written = (value: unknown): string =>
  typeof value === 'string'
    ? value
    : isValues(value)
      ? 'on'
      : Array.isArray(value) && value.length === 0
        ? 'an empty list'
        : JSON.stringify(value);

export interface Difference {
  key: string;
  names: string[];
  before: string | undefined;
  now: string | undefined;
}

// differencesOf compares two versions. Without an older one all is new. A setting is
// told by its names in the newer version, where it still is, and a secret store by the
// name it has there, so that a new name of a store is no change of what names it.
export function differencesOf(before: Content | undefined, now: Content): Difference[] {
  const lists = new Map<string, string[]>();
  const old = before === undefined ? new Map<string, Setting>() : placesOf(before, undefined, lists);
  const latest = placesOf(now, (path, items) => pairedKeys(itemNames(items), lists.get(JSON.stringify(path)) ?? []));
  const parts = [
    'name',
    'tags',
    'listeners',
    'certs',
    'secretStores',
    'records',
    'ledger',
    'exporters',
    'telemetry',
    'specChecks',
  ];
  const stores = [...(now.secretStores ?? []), ...(before?.secretStores ?? [])];
  const said = (value: string | undefined): string | undefined =>
    value === undefined ? undefined : withNames(value, stores);
  // The first name of a setting is its section.
  const sectionOf = (key: string): number => parts.indexOf((latest.get(key) ?? old.get(key))?.names[0] ?? '');
  return [...new Set([...latest.keys(), ...old.keys()])]
    .toSorted((a, b) => sectionOf(a) - sectionOf(b))
    .map((key) => {
      const [was, is] = [old.get(key), latest.get(key)];
      return { key, names: is?.names ?? was?.names ?? [], before: was?.value, now: is?.value };
    })
    .filter((each) => each.before !== each.now)
    .map(({ key, names, before: was, now: is }) => ({ key, names, before: said(was), now: said(is) }));
}

// pairedKeys are the keys of the items of a list, named so now, next to the older keys
// of the same list. An item keeps its name when the older list has it, so a removed or
// moved one is told right. One whose name is new takes the older key at its place, when
// that one is gone and the counts agree, so a new address is a change of one item and not a removed one and
// another added.
function pairedKeys(names: readonly string[], older: readonly string[]): string[] {
  // Only when as many older names went as new ones came is the pairing sure: a removal
  // beside a new address would otherwise blame the wrong item.
  const gone = older.filter((name) => !names.includes(name)).length;
  const fresh = names.filter((name) => !older.includes(name)).length;
  if (gone !== fresh) return [...names];
  return names.map((name, at) => {
    const was = older[at];
    return older.includes(name) || was === undefined || names.includes(was) ? name : was;
  });
}

// configFor is the proxy config that the control plane picks for a proxy: of those whose
// tags it has, the one with the most.
function configFor<T extends { tags: Tags }>(tags: Tags, configs: readonly T[]): T | undefined {
  return configs
    .filter((config) => Object.entries(config.tags).every(([name, value]) => tags[name] === value))
    .toSorted((a, b) => Object.keys(b.tags).length - Object.keys(a.tags).length)[0];
}

// followersOf gives the connected proxies that a proxy config is for. An orphaned one still
// runs it, and none is for it.
export const followersOf = (id: string, proxies: readonly Proxy[]): Proxy[] =>
  proxies.filter(({ connected, proxyConfigId, state }) => connected && proxyConfigId === id && state !== 'orphaned');

// reachOf counts the connected proxies that get a proxy config once it is saved, and those
// that have it now and do not get it then. id is empty for a new one.
export function reachOf(
  { id, tags }: { id: string; tags: Tags },
  configs: readonly ProxyConfig[],
  proxies: readonly Proxy[],
): { get: number; lose: number } {
  const then = [...configs.filter((config) => config.id !== id), { id, tags }];
  const fit = proxies.filter(({ connected, state }) => connected && state !== 'refused');
  const isFor = (proxy: Proxy): boolean => configFor(proxy.tags, then)?.id === id;
  return {
    get: fit.filter(isFor).length,
    lose: followersOf(id, fit).filter((proxy) => !isFor(proxy)).length,
  };
}
