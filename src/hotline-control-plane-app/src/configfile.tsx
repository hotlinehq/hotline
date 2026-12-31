// The config file as a proxy gets it, with colours and one comment per stage, so that
// who knows the proxy's own file can read what a proxy config says.
import type { JSX, ReactNode } from 'react';
import type { ProxyConfig } from './read.ts';

type Values = Record<string, unknown>;

const isValues = (value: unknown): value is Values =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

// connection are the settings of an OTel storage that say how to reach it, which the
// telemetry section takes from the OTel storage that gets the proxy's own numbers.
const connection = ['endpoint', 'headers', 'tls', 'compression', 'h2c'];

// fileOf is what the control plane sends: the OTel storages after the exporters, each
// certificate in certs under its id, and the endpoint and headers of the OTel storage that
// gets the proxy's own numbers in telemetry. The apis are added for each proxy.
export function fileOf(config: ProxyConfig): Values {
  const certs = { ...config.certs };
  for (const { id, settings } of config.certificates ?? []) certs[id] = settings;
  const to = config.otelStorages?.find(({ id }) => id === config.telemetryOtelStorageId);
  let { telemetry } = config;
  if (to !== undefined) {
    const own = isValues(telemetry?.['otlp']) ? telemetry['otlp'] : {};
    const otlp = Object.fromEntries(Object.entries(own).filter(([name]) => !connection.includes(name)));
    for (const name of connection) if (to.settings[name] !== undefined) otlp[name] = to.settings[name];
    telemetry = { ...telemetry, otlp };
  }
  return {
    listeners: config.listeners,
    ...(Object.keys(certs).length === 0 ? {} : { certs }),
    ...(config.records === undefined ? {} : { records: config.records }),
    ...(config.ledger === undefined ? {} : { ledger: config.ledger }),
    ...(config.specChecks === undefined ? {} : { specChecks: config.specChecks }),
    exporters: [...config.exporters, ...(config.otelStorages ?? []).map(({ settings }) => ({ otlp: settings }))],
    ...(telemetry === undefined ? {} : { telemetry }),
  };
}

const comments: Record<string, string> = {
  listeners: '1. Ingresses: where apps reach the proxy',
  certs: 'Certificates, each shared one under its id',
  records: '3. Processing and signing: labels on every record',
  ledger: '3. Processing and signing: how batches of records are signed',
  exporters: '4. Records go to: OTel storages',
  telemetry: "The proxy's own health numbers",
};

export function ConfigFile({ config }: { config: ProxyConfig }): JSX.Element {
  const file = fileOf(config);
  const names = new Map<string, string>();
  for (const { id, name } of config.certificates ?? []) names.set(id, name);
  const lines: ReactNode[] = [];
  const say = (indent: number, ...parts: ReactNode[]): void => {
    lines.push(
      <span key={lines.length} className="line">
        {'  '.repeat(indent)}
        {parts}
        {'\n'}
      </span>,
    );
  };
  // Checks, stage 2, have no section: they come after the ingresses and their certificates.
  let checksSaid = false;
  for (const [section, value] of Object.entries(file)) {
    if (!checksSaid && section !== 'listeners' && section !== 'certs') {
      say(
        0,
        <span className="comment"># 2. Checks are set for you: each proxy gets the apis of its integrations.</span>,
      );
      checksSaid = true;
    }
    const comment = comments[section];
    if (comment !== undefined) say(0, <span className="comment"># {comment}</span>);
    write(section, value, 0, say, names);
  }
  return (
    <pre className="file" aria-label="As the config file">
      <code>{lines}</code>
    </pre>
  );
}

type Say = (indent: number, ...parts: ReactNode[]) => void;

function write(key: string | undefined, value: unknown, indent: number, say: Say, names: Map<string, string>): void {
  const head =
    key === undefined
      ? []
      : [
          <span key="k" className="key">
            {written(key)}
          </span>,
          ': ',
        ];
  const named = typeof key === 'string' ? names.get(key) : undefined;
  const note = named === undefined ? [] : [<span key="n" className="comment">{` # ${named}`}</span>];
  if (Array.isArray(value) && value.length > 0) {
    say(indent, ...head);
    for (const item of value) {
      const entries = isValues(item) ? Object.entries(item) : [];
      const [first, ...rest] = entries;
      if (first === undefined) say(indent + 1, '- ', scalar(item));
      else writeItem(first, rest, indent + 1, say, names);
    }
  } else if (isValues(value) && Object.keys(value).length > 0) {
    say(indent, ...head, ...note);
    for (const [inner, item] of Object.entries(value)) write(inner, item, indent + 1, say, names);
  } else {
    say(indent, ...head, scalar(value), ...note);
  }
}

// writeItem writes an object in a list, its first field after the dash.
function writeItem(
  [key, value]: [string, unknown],
  rest: [string, unknown][],
  indent: number,
  say: Say,
  names: Map<string, string>,
): void {
  const lines: { inner: number; parts: ReactNode[] }[] = [];
  write(key, value, 0, (inner, ...parts) => lines.push({ inner, parts }), names);
  lines.forEach(({ inner, parts }, at) => {
    say(indent + inner, at === 0 ? '- ' : '  ', ...parts);
  });
  for (const [other, item] of rest) write(other, item, indent + 1, say, names);
}

// written is a text as YAML reads it back: as it is when nothing in it means more,
// in quotes otherwise. A colon before a space, or a colon at the end, would start a
// key, and a space before # a comment.
const written = (text: string): string =>
  /^[\w./:@-][\w ./:@-]*$/.test(text) && !/^(true|false|null|~|[\d.+-].*)$/.test(text) && !/: |:$| #/.test(text)
    ? text
    : JSON.stringify(text);

function scalar(value: unknown): JSX.Element {
  if (typeof value === 'string') {
    return (
      <span key="v" className="text">
        {written(value)}
      </span>
    );
  }
  return (
    <span key="v" className="value">
      {JSON.stringify(value)}
    </span>
  );
}
