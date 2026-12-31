// What a proxy config says, as a form shows it and as two versions are compared.
import type { NewProxyConfig, Proxy, ProxyConfig, Tags } from './read.ts';

// A version saved before a telemetry section was needed has none.
type Settings = Pick<NewProxyConfig, 'listeners' | 'certs' | 'exporters'> &
  Partial<Pick<NewProxyConfig, 'telemetry' | 'records' | 'ledger' | 'specChecks'>>;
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
  // name is for people only: the control plane never sends it to a proxy.
  name: string;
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

export interface SettingLines {
  listeners: ListenerLine[];
  certs: CertLine[];
  exporters: ExporterLine[];
  // telemetry holds what the telemetry section says besides the collector
  // the form sends the proxy's own numbers to, so that none of it gets lost.
  telemetry: Values;
  // kept are the sections the form has no fields for yet, sent back as they
  // came: records, ledger and specChecks.
  kept: Pick<Settings, 'records' | 'ledger' | 'specChecks'>;
}

export const nextKey = (lines: readonly { key: number }[]): number => Math.max(-1, ...lines.map(({ key }) => key)) + 1;

export const newExporter = (key: number): ExporterLine => ({
  key,
  kind: 'otlp',
  name: '',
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
  exporters: [{ ...newExporter(0), sendsTelemetry: true }],
  telemetry: {},
  kept: {},
};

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
}: Settings): SettingLines {
  const lines = exporters.map(exporterLineOf);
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
    ...telemetryLinesOf(lines, telemetry),
    kept: {
      ...(records === undefined ? {} : { records }),
      ...(ledger === undefined ? {} : { ledger }),
      ...(specChecks === undefined ? {} : { specChecks }),
    },
  };
}

// telemetryLinesOf ticks the collector that the telemetry section sends to,
// at the same address, a slash at the end aside, with the same headers. A
// section that sends elsewhere stays as it is.
function telemetryLinesOf(lines: ExporterLine[], telemetry: Values): { exporters: ExporterLine[]; telemetry: Values } {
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
  if (at === -1) return { exporters: lines, telemetry };
  return {
    exporters: lines.map((line, n) =>
      n === at ? { ...line, sendsTelemetry: true, metricInterval: textOf(texts['metricInterval']) } : line,
    ),
    telemetry: Object.keys(rest).length === 0 ? others : { ...others, otlp: rest },
  };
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

function exporterLineOf({ name, ...exporter }: Values, key: number): ExporterLine {
  const [kind, ...others] = Object.keys(exporter);
  if ((name !== undefined && typeof name !== 'string') || others.length > 0 || kind !== 'otlp')
    return { ...newExporter(key), kind: 'other', more: jsonOf(name === undefined ? exporter : { name, ...exporter }) };
  const { texts, rest } = taken(exporter[kind], ['endpoint', 'queueFolder', 'queueDisk']);
  const headers = isValues(rest['headers']) ? headerLinesOf(rest['headers']) : undefined;
  if (headers !== undefined) delete rest['headers'];
  return {
    key,
    kind,
    name: textOf(name),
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
function named<T extends { name: string }>(lines: readonly T[], what: string, read: (line: T) => Values): Values {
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
  telemetry,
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
    exporters: exporters.map((line, at) => exporterIn(line, `the place for records ${at + 1}`)),
    ...telemetryIn(exporters, telemetry),
    ...kept,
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

function exporterIn({ kind, name, endpoint, headers, queueFolder, queueDisk, more }: ExporterLine, of: string): Values {
  const rest = valuesIn(more, of);
  if (kind === 'other') return rest;
  const typed = { endpoint: endpoint.trim(), queueFolder: queueFolder.trim(), queueDisk: queueDisk.trim() };
  const otlp = joined(rest, { ...typed, ...(headers.length === 0 ? {} : { headers: headersIn(headers) }) }, of);
  return { ...(name.trim() === '' ? {} : { name: name.trim() }), otlp };
}

type Content = Settings & { name: string; tags?: Tags };

// placesOf gives each single setting with its place, in an order that stays the same.
export function placesOf({
  name,
  tags = {},
  listeners,
  certs = {},
  exporters,
  telemetry = {},
  records = {},
  ledger = {},
  specChecks = {},
}: Content): Map<string, string> {
  const places = new Map([['name', name]]);
  const add = (place: string, value: unknown): void => {
    const inside: readonly [string, unknown][] = Array.isArray(value)
      ? value.map((item: unknown, at) => [`${place}[${at + 1}]`, item])
      : Object.entries(isValues(value) ? value : {})
          .toSorted(([a], [b]) => (a < b ? -1 : 1))
          .map(([each, item]) => [`${place}.${each}`, item]);
    for (const [at, item] of inside) add(at, item);
    if (inside.length === 0) places.set(place, typeof value === 'string' ? value : JSON.stringify(value));
  };
  for (const [place, value] of Object.entries({
    tags,
    listeners,
    certs,
    exporters,
    telemetry,
    records,
    ledger,
    specChecks,
  })) {
    if (Object.keys(value).length > 0) add(place, value);
  }
  return places;
}

export interface Difference {
  place: string;
  before: string | undefined;
  now: string | undefined;
}

// differencesOf compares two versions. Without an older one all is new.
export function differencesOf(before: Content | undefined, now: Content): Difference[] {
  const [old, latest] = [before === undefined ? new Map<string, string>() : placesOf(before), placesOf(now)];
  const parts = ['name', 'tags', 'listeners', 'certs', 'exporters', 'telemetry'];
  const partOf = (place: string): number => parts.indexOf(/^\w+/.exec(place)?.[0] ?? '');
  return [...new Set([...latest.keys(), ...old.keys()])]
    .toSorted((a, b) => partOf(a) - partOf(b))
    .map((place) => ({ place, before: old.get(place), now: latest.get(place) }))
    .filter((each) => each.before !== each.now);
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
