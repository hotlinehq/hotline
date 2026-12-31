// What a proxy config says, as a form shows it and as two versions are compared.
import type { NewProxyConfig, Proxy, ProxyConfig, Tags } from './read.ts';

// A version saved before a telemetry section was needed has none. A saved one
// has copies of the certificates it uses; one to save names them by their ids.
type Settings = Pick<NewProxyConfig, 'listeners' | 'certs' | 'exporters'> &
  Partial<Pick<NewProxyConfig, 'telemetry' | 'records' | 'ledger' | 'specChecks' | 'certificateIds'>> &
  Partial<Pick<ProxyConfig, 'certificates'>>;
type Values = Record<string, unknown>;

// key tells the lines of a form apart while their text changes. more is JSON, with the
// settings that the form has no field for, so that none gets lost.
export interface ListenerLine {
  key: number;
  name: string;
  address: string;
  // authority is the name of the certificates that open the calls apps make with https.
  authority: string;
  more: string;
}

export interface CertLine {
  key: number;
  name: string;
  cert: string;
  keyFile: string;
  more: string;
}

export interface HeaderLine {
  key: number;
  name: string;
  from: 'env' | 'file';
  where: string;
}

export interface ExporterLine {
  key: number;
  // kind is other for what the form has no fields for, written as JSON.
  kind: 'otlp' | 'other';
  endpoint: string;
  headers: HeaderLine[];
  queueFolder: string;
  queueDisk: string;
  more: string;
  // sendsTelemetry says that the proxy's own numbers go to this collector
  // too, as the telemetry section, each metricInterval: a minute when it is
  // empty (Q98).
  sendsTelemetry: boolean;
  metricInterval: string;
}

export interface LabelLine {
  key: number;
  name: string;
  value: string;
}

export interface SettingLines {
  listeners: ListenerLine[];
  // certs are those written in the config itself, from before certificates
  // were shared.
  certs: CertLine[];
  // exporters are the OpenTelemetry collectors that get the records, each
  // written in the config (Peter, 2026-12-31: shared OTel storages went).
  exporters: ExporterLine[];
  // certificates are the ids of the shared ones it uses.
  certificates: string[];
  // telemetry holds what the telemetry section says besides the collector
  // the form sends the proxy's own numbers to, so that none of it gets lost.
  telemetry: Values;
  // labels are put on every record, trace and metric; hourlyKeyType and
  // signingCert say how batches of records are signed (stage 3).
  labels: LabelLine[];
  hourlyKeyType: string;
  signingCert: string;
  // kept is what records, ledger and specChecks say besides, sent back as it
  // came.
  kept: Pick<Settings, 'records' | 'ledger' | 'specChecks'>;
}

export const nextKey = (lines: readonly { key: number }[]): number => Math.max(-1, ...lines.map(({ key }) => key)) + 1;

export const newExporter = (key: number): ExporterLine => ({
  key,
  kind: 'otlp',
  endpoint: '',
  headers: [],
  queueFolder: `/var/lib/hotline/queue/${key + 1}`,
  queueDisk: '1GiB',
  more: '',
  sendsTelemetry: false,
  metricInterval: '',
});

export const newListener = (key: number): ListenerLine => ({ key, name: '', address: '', authority: '', more: '' });

export const newSettings: SettingLines = {
  listeners: [{ ...newListener(0), name: 'apps', address: 'tcp://:8080' }],
  certs: [],
  exporters: [],
  certificates: [],
  telemetry: {},
  labels: [],
  hourlyKeyType: '',
  signingCert: '',
  kept: {},
};

// hourlyKeyTypes are the keys a proxy can sign batches with, the strongest first.
export const hourlyKeyTypes = ['ml-dsa-87', 'ml-dsa-65', 'ml-dsa-44', 'ed25519'];

const isValues = (value: unknown): value is Values =>
  typeof value === 'object' && value !== null && !Array.isArray(value);
const textOf = (value: unknown): string => (typeof value === 'string' ? value : '');
const jsonOf = (values: Values): string =>
  Object.keys(values).length === 0 ? '' : JSON.stringify(values, undefined, 2);

// taken gives the settings that are texts, which have a field, and the others.
function taken(from: unknown, names: readonly string[]): { texts: Values; rest: Values } {
  const values = Object.entries(isValues(from) ? from : {});
  const has = ([name, value]: [string, unknown]): boolean => names.includes(name) && typeof value === 'string';
  return {
    texts: Object.fromEntries(values.filter(has)),
    rest: Object.fromEntries(values.filter((entry) => !has(entry))),
  };
}

export function settingLinesOf({
  listeners,
  certs = {},
  exporters,
  telemetry = {},
  records,
  ledger,
  specChecks,
  certificates = [],
}: Settings): SettingLines {
  const lines = exporters.map(exporterLineOf);
  const processing = processingLinesOf(records, ledger);
  return {
    listeners: Object.entries(listeners).map(([name, listener], key) => {
      const { texts, rest } = taken(listener, ['address']);
      const connect = taken(rest['connect'], ['cert']);
      const authority = textOf(connect.texts['cert']);
      if (authority !== '') {
        delete rest['connect'];
        if (Object.keys(connect.rest).length > 0) rest['connect'] = connect.rest;
      }
      return { key, name, address: textOf(texts['address']), authority, more: jsonOf(rest) };
    }),
    certs: Object.entries(certs).map(([name, pair], key) => {
      const { texts, rest } = taken(pair, ['cert', 'key']);
      return { key, name, cert: textOf(texts['cert']), keyFile: textOf(texts['key']), more: jsonOf(rest) };
    }),
    certificates: certificates.map(({ id }) => id),
    ...telemetryLinesOf(lines, telemetry),
    ...processing,
    kept: { ...processing.kept, ...(specChecks === undefined ? {} : { specChecks }) },
  };
}

// processingLinesOf takes the labels of the first labels step and how batches
// are signed out of records and ledger, and keeps the rest as it is.
function processingLinesOf(
  records: Values | undefined,
  ledger: Values | undefined,
): Pick<SettingLines, 'labels' | 'hourlyKeyType' | 'signingCert' | 'kept'> {
  const kept: SettingLines['kept'] = {};
  const steps = Array.isArray(records?.['transform']) ? [...(records['transform'] as unknown[])] : [];
  const at = steps.findIndex((step) => isValues(step) && Object.keys(step).length === 1 && isValues(step['labels']));
  const labels: LabelLine[] = [];
  const step: unknown = steps[at];
  const written = isValues(step) && isValues(step['labels']) ? Object.entries(step['labels']) : [];
  if (written.length > 0 && written.every(([, value]) => typeof value === 'string')) {
    labels.push(...written.map(([label, value], key) => ({ key, name: label, value: textOf(value) })));
    steps.splice(at, 1);
  }
  if (records !== undefined) {
    const { transform: _transform, ...rest } = records;
    const others = steps.length === 0 ? rest : { ...rest, transform: steps };
    if (Object.keys(others).length > 0 || labels.length === 0) kept.records = others;
  }
  const signing = taken(ledger?.['signing'], ['hourlyKeyType', 'cert']);
  if (ledger !== undefined) {
    const { signing: _signing, ...rest } = ledger;
    const others = Object.keys(signing.rest).length === 0 ? rest : { ...rest, signing: signing.rest };
    if (Object.keys(others).length > 0) kept.ledger = others;
  }
  return {
    labels,
    hourlyKeyType: textOf(signing.texts['hourlyKeyType']),
    signingCert: textOf(signing.texts['cert']),
    kept,
  };
}

// telemetryLinesOf ticks the collector that the telemetry section sends to, at the same
// address, a slash at the end aside, with the same headers. A section that sends
// elsewhere stays as it is.
function telemetryLinesOf(lines: ExporterLine[], telemetry: Values): Pick<SettingLines, 'exporters' | 'telemetry'> {
  const { otlp, ...others } = telemetry;
  const { texts, rest } = taken(otlp, ['endpoint', 'metricInterval']);
  const headers = isValues(rest['headers']) ? headerLinesOf(rest['headers']) : [];
  delete rest['headers'];
  const sameHeaders = (line: ExporterLine): boolean =>
    headers !== undefined && writtenAs(line.headers) === writtenAs(headers);
  const at = lines.findIndex(
    (line) =>
      line.kind === 'otlp' &&
      line.endpoint !== '' &&
      sameAddress(line.endpoint, textOf(texts['endpoint'])) &&
      sameHeaders(line),
  );
  const left = Object.keys(rest).length === 0 ? others : { ...others, otlp: rest };
  if (at !== -1)
    return {
      exporters: lines.map((line, n) =>
        n === at ? { ...line, sendsTelemetry: true, metricInterval: textOf(texts['metricInterval']) } : line,
      ),
      telemetry: left,
    };
  return { exporters: lines, telemetry };
}

// writtenAs is how headers are written, to compare them: headers named
// twice are said only on review, so this never throws.
const writtenAs = (headers: HeaderLine[]): string =>
  JSON.stringify(headers.map(({ name, from, where }) => [name.trim(), from, where.trim()]));

// sameAddress compares two addresses as the control plane does.
const sameAddress = (a: string, b: string): boolean => a.replace(/\/$/, '') === b.replace(/\/$/, '');

// headersIn are the headers of lines, each with where the proxy finds its value.
const headersIn = (headers: HeaderLine[]): Values =>
  named(headers, 'headers', ({ from, where }) => ({ [from]: where.trim() }));

export function exporterLineOf(exporter: Values, key: number): ExporterLine {
  const [kind, ...others] = Object.keys(exporter);
  if (others.length > 0 || kind !== 'otlp') return { ...newExporter(key), kind: 'other', more: jsonOf(exporter) };
  const { texts, rest } = taken(exporter[kind], ['endpoint', 'queueFolder', 'queueDisk']);
  const headers = isValues(rest['headers']) ? headerLinesOf(rest['headers']) : undefined;
  if (headers !== undefined) delete rest['headers'];
  return {
    key,
    kind,
    endpoint: textOf(texts['endpoint']),
    headers: headers ?? [],
    queueFolder: textOf(texts['queueFolder']),
    queueDisk: textOf(texts['queueDisk']),
    more: jsonOf(rest),
    sendsTelemetry: false,
    metricInterval: '',
  };
}

function headerLinesOf(headers: Values): HeaderLine[] | undefined {
  const lines = Object.entries(headers).map(([name, value], key): HeaderLine | undefined => {
    const { env, file } = isValues(value) ? value : {};
    if (typeof env === 'string') return { key, name, from: 'env', where: env };
    return typeof file === 'string' ? { key, name, from: 'file', where: file } : undefined;
  });
  const known = lines.filter((line) => line !== undefined);
  return known.length === lines.length ? known : undefined;
}

// WrongLine says what in a form cannot be sent.
export class WrongLine extends Error {}

// valuesIn reads what somebody typed as JSON.
function valuesIn(more: string, of: string): Values {
  if (more.trim() === '') return {};
  let values: unknown;
  try {
    values = JSON.parse(more);
  } catch (error) {
    throw new WrongLine(`The other settings of ${of} are not JSON: ${error instanceof Error ? error.message : ''}`);
  }
  if (!isValues(values)) throw new WrongLine(`The other settings of ${of} have to stand between { and }.`);
  return values;
}

// isAmongOthers says whether a setting that has a field is among the other settings, as
// one that the proxy reads from a variable is.
export function isAmongOthers(name: string, more: string): boolean {
  try {
    return name in valuesIn(more, '');
  } catch {
    return false;
  }
}

// joined adds what has a field to the other settings, and refuses a setting that stands in
// both, as one of the two would be lost.
function joined(rest: Values, fields: Values, of: string): Values {
  const typed = Object.entries(fields).filter(([, value]) => value !== '');
  const twice = typed.find(([name]) => name in rest);
  if (twice !== undefined)
    throw new WrongLine(`The setting “${twice[0]}” of ${of} is there twice: in its field and in the other settings.`);
  return { ...rest, ...Object.fromEntries(typed) };
}

// named gives an object with each line under its name, and refuses a name that is there
// twice, as one of the two would be lost.
function named<T extends { name: string }>(lines: readonly T[], what: string, read: (line: T) => unknown): Values {
  const names = lines.map(({ name }) => name.trim());
  const twice = names.find((name, at) => names.indexOf(name) !== at);
  if (twice !== undefined) throw new WrongLine(`Two ${what} have the name “${twice}”.`);
  return Object.fromEntries(lines.map((line) => [line.name.trim(), read(line)]));
}

// settingsIn gives what the lines say, or throws a WrongLine.
export function settingsIn({
  listeners,
  certs,
  exporters,
  certificates,
  telemetry,
  labels,
  hourlyKeyType,
  signingCert,
  kept,
}: SettingLines): Required<Pick<Settings, 'telemetry'>> & Settings {
  const pairs = named(certs, 'certificates', ({ name, cert, keyFile, more }) => {
    const of = `the certificate “${name}”`;
    return joined(valuesIn(more, of), { cert: cert.trim(), key: keyFile.trim() }, of);
  });
  return {
    listeners: named(listeners, 'listeners', ({ name, address, authority, more }) => {
      const of = `the listener “${name}”`;
      const others = joined(valuesIn(more, of), { address: address.trim() }, of);
      if (authority === '') return others;
      return {
        ...others,
        connect: joined(isValues(others['connect']) ? others['connect'] : {}, { cert: authority }, of),
      };
    }),
    ...(certs.length === 0 ? {} : { certs: pairs }),
    exporters: exporters.map((line) => exporterIn(line, `the collector at “${line.endpoint.trim()}”`)),
    ...(certificates.length === 0 ? {} : { certificateIds: certificates }),
    ...telemetryIn(exporters, telemetry),
    ...processingIn(labels, hourlyKeyType, signingCert, kept),
  };
}

// processingIn puts the labels first among the steps of records, and how batches
// are signed into ledger, next to what they said besides.
function processingIn(
  labels: readonly LabelLine[],
  hourlyKeyType: string,
  signingCert: string,
  { records, ledger, specChecks }: SettingLines['kept'],
): Pick<Settings, 'records' | 'ledger' | 'specChecks'> {
  const steps = Array.isArray(records?.['transform']) ? (records['transform'] as unknown[]) : [];
  const written = labels.length === 0 ? {} : { labels: named(labels, 'labels', ({ value }) => value) };
  const transform = labels.length === 0 ? steps : [written, ...steps];
  const recordsNow = { ...records, ...(transform.length === 0 ? {} : { transform }) };
  if (transform.length === 0) delete recordsNow['transform'];
  const signing = {
    ...(isValues(ledger?.['signing']) ? ledger['signing'] : {}),
    ...(hourlyKeyType === '' ? {} : { hourlyKeyType }),
    ...(signingCert === '' ? {} : { cert: signingCert }),
  };
  const ledgerNow = { ...ledger, ...(Object.keys(signing).length === 0 ? {} : { signing }) };
  return {
    ...(Object.keys(recordsNow).length === 0 && records === undefined ? {} : { records: recordsNow }),
    ...(Object.keys(ledgerNow).length === 0 ? {} : { ledger: ledgerNow }),
    ...(specChecks === undefined ? {} : { specChecks }),
  };
}

// telemetryIn is the telemetry section: the ticked collector's address and
// headers, how often, and the settings with no field. The tick owns the
// address, the headers and how often, so none of an earlier section stays.
function telemetryIn(exporters: ExporterLine[], telemetry: Values): Pick<NewProxyConfig, 'telemetry'> {
  const ticked = exporters.filter(({ kind, sendsTelemetry }) => kind === 'otlp' && sendsTelemetry);
  if (ticked.length > 1) throw new WrongLine('The proxy can send its own health numbers to one place only.');
  const [line] = ticked;
  // Without a tick it is what it was, maybe nothing, which the control
  // plane refuses with why.
  if (line === undefined) return { telemetry };
  const {
    endpoint: _endpoint,
    headers: _headers,
    metricInterval: _interval,
    ...kept
  } = isValues(telemetry['otlp']) ? telemetry['otlp'] : {};
  const every = line.metricInterval.trim();
  const otlp = {
    ...kept,
    endpoint: line.endpoint.trim(),
    ...(line.headers.length === 0 ? {} : { headers: headersIn(line.headers) }),
    ...(every === '' ? {} : { metricInterval: every }),
  };
  return { telemetry: { ...telemetry, otlp } };
}

function exporterIn({ kind, endpoint, headers, queueFolder, queueDisk, more }: ExporterLine, of: string): Values {
  const rest = valuesIn(more, of);
  if (kind === 'other') return rest;
  const typed = { endpoint: endpoint.trim(), queueFolder: queueFolder.trim(), queueDisk: queueDisk.trim() };
  const otlp = joined(rest, { ...typed, ...(headers.length === 0 ? {} : { headers: headersIn(headers) }) }, of);
  return { otlp };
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
// it: from its section down, an item of a list by what it is and a shared part by its
// name. The key of the map that holds it says it in what stays when those change: a
// shared part by its id, and an item of a list as keysOf gives it, by its name unless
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
    certificates = [],
  } = content;
  const places = new Map<string, Setting>([[JSON.stringify(['name']), { names: ['name'], value: name }]]);
  const add = (keys: string[], names: string[], value: unknown): void => {
    const items = Array.isArray(value) ? keysOf(keys, value) : [];
    if (Array.isArray(value)) lists?.set(JSON.stringify(keys), items);
    const inside: readonly [string, string, unknown][] = Array.isArray(value)
      ? itemNames(value).map((item, at) => [items[at] ?? item, item, value[at]])
      : Object.entries(isValues(value) ? value : {})
          .toSorted(([a], [b]) => (a < b ? -1 : 1))
          .map(([each, item]) => [each, each, item]);
    for (const [key, each, item] of inside) add([...keys, key], [...names, each], item);
    if (inside.length === 0)
      places.set(JSON.stringify(keys), { names, value: typeof value === 'string' ? value : JSON.stringify(value) });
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
  // Certificates are told by their names, as people know them.
  for (const part of certificates) add(['certificates', part.id], ['certificates', part.name], part.settings);
  return places;
}

export interface Difference {
  key: string;
  names: string[];
  before: string | undefined;
  now: string | undefined;
}

// differencesOf compares two versions. Without an older one all is new. A setting is
// told by its names in the newer version, where it still is.
export function differencesOf(before: Content | undefined, now: Content): Difference[] {
  const lists = new Map<string, string[]>();
  const old = before === undefined ? new Map<string, Setting>() : placesOf(before, undefined, lists);
  const latest = placesOf(now, (path, items) => pairedKeys(itemNames(items), lists.get(JSON.stringify(path)) ?? []));
  const parts = [
    'name',
    'tags',
    'listeners',
    'certificates',
    'certs',
    'records',
    'ledger',
    'exporters',
    'telemetry',
    'specChecks',
  ];
  // The first name of a setting is its section.
  const partOf = (key: string): number => parts.indexOf((latest.get(key) ?? old.get(key))?.names[0] ?? '');
  return [...new Set([...latest.keys(), ...old.keys()])]
    .toSorted((a, b) => partOf(a) - partOf(b))
    .map((key) => {
      const [was, is] = [old.get(key), latest.get(key)];
      return { key, names: is?.names ?? was?.names ?? [], before: was?.value, now: is?.value };
    })
    .filter((each) => each.before !== each.now);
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
