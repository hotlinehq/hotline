// The certificates of a proxy config: where each comes from, what it is used for, and
// what follows when one gets another name.
import { ingressOf, ingresses, isValues, nextKey, referenceOf, titleOf, valueAt, withValue } from './settings.ts';
import type { PartLine, Reference, SettingLines, Values } from './settings.ts';

// Place is where a certificate is chosen: an element of the form, and what people call it.
export interface Place {
  id: string;
  title: string;
}

// Use is one thing a certificate is used for, and whether it signs others there.
export interface Use {
  at: Place;
  what: string;
  signs: boolean;
}

export const certId = ({ key }: { key: number }): string => `cert-${key.toString()}`;
export const signing: Place = { id: 'signing', title: 'Signing of records' };
export const ownNumbers: Place = { id: 'own-numbers', title: "The proxy's own health numbers" };

// listenerAt and collectorAt are the cards of an ingress and a collector, titled by
// what they are.
export function listenerAt({ key, value }: PartLine): Place {
  const name = ingresses.find(({ kind }) => kind === ingressOf(value))?.name ?? '';
  return { id: `listener-${key.toString()}`, title: `${name} at ${titleOf(value['address'])}` };
}

export function collectorAt({ key, value }: { key: number; value: Values }): Place {
  const title = titleOf(value['endpoint']);
  const isTyped = referenceOf(value['endpoint']) === undefined;
  return {
    id: `collector-${key.toString()}`,
    title: title === '' ? 'A new collector' : isTyped ? title : `Collector at ${title}`,
  };
}

// readers are the parts of a listener that read calls with a certificate. All but tls
// sign one with it for each site, and so does tls when its mode says so.
const readers = ['tls', 'connect', 'transparent', 'capture', 'socks5'];
const signsIn = (listener: Values, part: string): boolean =>
  part in listener && (part !== 'tls' || valueAt(listener, ['tls', 'mode']) === 'sign');

// usesOf are all the things a certificate is used for.
export function usesOf(name: string, { listeners, ledger, exporters, telemetry, certs }: SettingLines): Use[] {
  const inListeners = listeners.flatMap((line) => {
    const at = listenerAt(line);
    const { value } = line;
    const uses = readers
      .filter((part) => valueAt(value, [part, 'cert']) === name)
      .map((part) => ({ at, what: part === 'tls' ? 'https' : 'sites the apps call', signs: signsIn(value, part) }));
    return value['cert'] === name
      ? [...uses, { at, what: 'every part of an ingress', signs: readers.some((part) => signsIn(value, part)) }]
      : uses;
  });
  return [
    ...inListeners,
    ...(valueAt(ledger, ['signing', 'cert']) === name
      ? [{ at: signing, what: 'signing of records', signs: true }]
      : []),
    ...exporters
      .filter(({ value }) => valueAt(value, ['tls', 'cert']) === name)
      .map((line) => ({
        at: collectorAt(line),
        what: `the collector ${titleOf(line.value['endpoint'])}`,
        signs: false,
      })),
    ...(valueAt(telemetry, ['otlp', 'tls', 'cert']) === name
      ? [{ at: ownNumbers, what: 'health numbers', signs: false }]
      : []),
    ...certs
      .filter(({ value }) => value['fallback'] === name)
      .map((line) => ({ at: { id: certId(line), title: line.name }, what: `backup of ${line.name}`, signs: true })),
  ];
}

// renamed gives a certificate another name, wherever it is named.
export function renamed(lines: SettingLines, key: number, name: string): Partial<SettingLines> {
  const before = lines.certs.find((line) => line.key === key)?.name;
  const at = (value: Values, ...path: string[]): Values =>
    valueAt(value, path) === before ? withValue(value, path, name) : value;
  return {
    certs: lines.certs.map((line) =>
      line.key === key ? { ...line, name } : { ...line, value: at(line.value, 'fallback') },
    ),
    listeners: lines.listeners.map((line) => ({
      ...line,
      value: readers.reduce((value, part) => at(value, part, 'cert'), at(line.value, 'cert')),
    })),
    ledger: at(lines.ledger, 'signing', 'cert'),
    exporters: lines.exporters.map((line) => ({ ...line, value: at(line.value, 'tls', 'cert') })),
    telemetry: at(lines.telemetry, 'otlp', 'tls', 'cert'),
  };
}

// CertKind is a certificate with its key, or one that a secret store issues.
export type CertKind = 'pair' | 'issued';

export const isIssued = ({ value }: PartLine): boolean => isValues(value['issued']);

// newCert is a certificate of a kind, with a name that no other one has. Its key is on
// the proxy's machine until somebody says otherwise, as that is always allowed.
export function newCert(kind: CertKind, certs: readonly PartLine[], store: string): PartLine {
  const base = kind === 'issued' ? 'issued' : 'certificate';
  let name = base;
  for (let count = 2; certs.some((line) => line.name === name); count++) name = `${base}-${count.toString()}`;
  return {
    key: nextKey(certs),
    name,
    value:
      kind === 'issued'
        ? { issued: { secretStore: store, pkiMount: 'pki', pkiRole: '' } }
        : { cert: { file: '' }, key: { file: '' } },
  };
}

// keyLeaves says whether the key of a certificate is read from a secret store. Such a
// one may not sign others (Peter, 2027-01-01, secret stores decision 3).
export const keyLeaves = ({ value }: PartLine): boolean => referenceOf(value['key'])?.from === 'secretStore';

// needs says whether a certificate cannot be had while a secret store is down.
export const needs = (line: PartLine, store: string): boolean =>
  valueAt(line.value, ['issued', 'secretStore']) === store ||
  ['cert', 'key'].some((part) => {
    const reference = referenceOf(line.value[part]);
    return reference?.from === 'secretStore' && reference.store === store;
  });

// sourceOf says in short where a certificate comes from.
export function sourceOf(line: PartLine, nameOf: (store: string) => string): string {
  const issuer = valueAt(line.value, ['issued', 'secretStore']);
  if (isIssued(line)) return `issued by ${typeof issuer === 'string' ? nameOf(issuer) : 'a secret store'}`;
  const reference = referenceOf(line.value['key']);
  if (reference?.from === 'secretStore') return `from ${nameOf(reference.store)}`;
  return reference?.from === 'env' ? 'from variables' : 'from files';
}

// isSameSource says whether a certificate and its key are read from one place: both
// from files, both from variables, or from one secret of a store.
export const isSameSource = (a: Reference, b: Reference): boolean =>
  a.from === 'secretStore' ? b.from === 'secretStore' && a.store === b.store && a.path === b.path : a.from === b.from;

// storesIn are the ids of those stores that the lines name anywhere. Where each proxy
// reads on its machine which store it is, those of before stay, as it is one of them.
export function storesIn(lines: SettingLines, stores: readonly { id: string }[]): string[] {
  const named = new Set<string>();
  const look = (value: unknown): void => {
    if (Array.isArray(value)) for (const each of value) look(each);
    else if (isValues(value))
      for (const [key, each] of Object.entries(value))
        if (key !== 'secretStore') look(each);
        else if (typeof each === 'string') named.add(each);
        else {
          for (const id of lines.secretStores) named.add(id);
          look(each);
        }
  };
  look(Object.values({ ...lines, secretStores: [] }));
  return stores.filter(({ id }) => named.has(id)).map(({ id }) => id);
}

// usesOfStore says what in a part of a config names a secret store, as people call it.
export function usesOfStore(
  config: { certs?: Values; exporters?: unknown; listeners?: unknown },
  store: string,
): string[] {
  const uses = new Set<string>();
  const look = (value: unknown, path: readonly string[]): void => {
    if (Array.isArray(value)) for (const each of value) look(each, path);
    if (!isValues(value)) return;
    if (value['secretStore'] === store) {
      const [section, name = ''] = path;
      const last = path.at(-1) ?? '';
      uses.add(
        section === 'certs' ? `certificate ${name}` : path.at(-2) === 'headers' ? `header ${last}` : `setting ${last}`,
      );
      return;
    }
    for (const [key, each] of Object.entries(value)) look(each, [...path, key]);
  };
  look(config, []);
  return [...uses];
}
