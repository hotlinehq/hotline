// The form of a proxy config, and the review before it goes to proxies. A new one and one
// that changes both use it.
import { useCallback, useState } from 'react';
import type { JSX, ReactNode } from 'react';
import { Refused, createProxyConfig, allProxies, listProxyConfigs, messageOf } from './api.ts';
import { Link, go } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { Field, Icon, Note, Table, Title, focusHere } from './parts.tsx';
import type { Place } from './place.ts';
import type { NewProxyConfig, ProxyConfig, Tags } from './read.ts';
import {
  WrongLine,
  differencesOf,
  isAmongOthers,
  newExporter,
  newListener,
  newSettings,
  nextKey,
  reachOf,
  settingLinesOf,
  settingsIn,
} from './settings.ts';
import type { CertLine, Difference, ExporterLine, HeaderLine, ListenerLine } from './settings.ts';
import { TagFields, linesOf, repeated, tagsIn } from './tagfields.tsx';

export function AddProxyConfig({ place }: { place: Place }): JSX.Element {
  return (
    <>
      <div className="head">
        <Title>Add a proxy config</Title>
        <Link to={place.of('proxy-configs')} className="button flat">
          Close
        </Link>
      </div>
      <ProxyConfigEditor
        place={place}
        save={async (config) => {
          const { id } = await createProxyConfig(place.organization.id, config);
          go(place.of(`proxy-configs/${id}`));
        }}
      />
    </>
  );
}

interface EditorProps {
  place: Place;
  // before is the version that changes, none for a new proxy config.
  before?: ProxyConfig;
  // back is an older version whose content comes back.
  back?: ProxyConfig | undefined;
  save: (config: NewProxyConfig) => Promise<void>;
}

// ProxyConfigEditor sends nothing before the user saw what changes, and where.
export function ProxyConfigEditor({ place, before, back, save }: EditorProps): JSX.Element {
  const from = back ?? before;
  const [name, setName] = useState(from?.name ?? '');
  const [tags, setTags] = useState(() => linesOf(from?.tags ?? {}));
  const [lines, setLines] = useState(() => (from === undefined ? newSettings : settingLinesOf(from)));
  const [reviewed, setReviewed] = useState<NewProxyConfig | undefined>(
    back === undefined ? undefined : contentOf(back),
  );
  const [wrong, setWrong] = useState('');
  const { busy, error, run } = useAction();

  if (reviewed !== undefined) {
    return (
      <Review
        place={place}
        before={before}
        now={reviewed}
        busy={busy}
        edit={() => {
          setReviewed(undefined);
        }}
        send={() => {
          run(async () => {
            try {
              await save(contentOf(reviewed));
            } catch (failure) {
              setReviewed(undefined);
              throw failure;
            }
          });
        }}
      />
    );
  }
  const review = (): void => {
    try {
      setReviewed({ name: name.trim(), tags: tagsIn(tags), ...settingsIn(lines) });
      setWrong('');
    } catch (failure) {
      if (!(failure instanceof WrongLine)) throw failure;
      setWrong(failure.message);
    }
  };
  const wrongTags = repeated(tags);
  return (
    <form
      className="card"
      onSubmit={(event) => {
        event.preventDefault();
        if (wrongTags === '') review();
      }}
    >
      {error !== undefined && <Problems error={error} />}
      <Field
        label="Name"
        hint="Such as prod, or prod checkout."
        value={name}
        maxLength={100}
        required
        onChange={(event) => {
          setName(event.target.value);
        }}
      />
      <TagFields
        legend="Which proxies get it?"
        hint="Those that have all these tags. Without tags it is for every proxy that no other proxy config is for. When several are for one proxy, it gets the one with the most tags."
        wrong={wrongTags}
        lines={tags}
        setLines={setTags}
      />
      <Listeners
        lines={lines.listeners}
        certs={lines.certs}
        setLines={(listeners) => {
          setLines({ ...lines, listeners });
        }}
      />
      <Certs
        lines={lines.certs}
        setLines={(certs) => {
          setLines({ ...lines, certs });
        }}
      />
      <Exporters
        lines={lines.exporters}
        setLines={(exporters) => {
          setLines({ ...lines, exporters });
        }}
      />
      {wrong !== '' && <Note kind="failed">{wrong}</Note>}
      <div className="acts end">
        <button type="submit" className="go">
          Review
        </button>
      </div>
    </form>
  );
}

// contentOf leaves out what only a saved version has. A version saved before
// a telemetry section was needed has none, which the control plane refuses
// with why.
const contentOf = ({
  name,
  tags = {},
  listeners,
  certs,
  exporters,
  telemetry = {},
}: Omit<NewProxyConfig, 'telemetry'> & Partial<Pick<NewProxyConfig, 'telemetry'>>): NewProxyConfig => ({
  name,
  tags,
  listeners,
  ...(certs === undefined ? {} : { certs }),
  exporters,
  telemetry,
});

// Problems are all that a proxy would say about the settings, as they may be many.
function Problems({ error }: { error: unknown }): JSX.Element {
  const problems = error instanceof Refused ? error.errors.map(({ detail }) => detail) : [];
  if (problems.length < 2) return <Note kind="failed">{messageOf(error)}</Note>;
  return (
    <Note kind="failed">
      <b>A proxy could not use this</b>
      <ul className="lines">
        {problems.map((problem) => (
          <li key={problem}>{problem}</li>
        ))}
      </ul>
    </Note>
  );
}

interface LinesProps<T> {
  lines: T[];
  setLines: (lines: T[]) => void;
}

const changed = <T extends { key: number }>(lines: readonly T[], key: number, part: Partial<T>): T[] =>
  lines.map((line) => (line.key === key ? { ...line, ...part } : line));

function Listeners({ lines, certs, setLines }: LinesProps<ListenerLine> & { certs: CertLine[] }): JSX.Element {
  return (
    <Section
      legend="Where do apps reach the proxy?"
      hint="Each listener is one port or one socket file."
      add="Add a listener"
      onAdd={() => {
        setLines([...lines, newListener(nextKey(lines))]);
      }}
    >
      {lines.map((line) => {
        const change = (part: Partial<ListenerLine>): void => {
          setLines(changed(lines, line.key, part));
        };
        return (
          <Block
            key={line.key}
            label={`Listener ${line.name}`}
            remove={() => {
              setLines(lines.filter(({ key }) => key !== line.key));
            }}
          >
            <div className="fields">
              <Field
                label="Listener"
                value={line.name}
                placeholder="apps"
                required
                onChange={(event) => {
                  change({ name: event.target.value });
                }}
              />
              <Field
                label="Address"
                value={line.address}
                placeholder="tcp://:8080"
                required={!isAmongOthers('address', line.more)}
                onChange={(event) => {
                  change({ address: event.target.value });
                }}
              />
              <label className="field">
                Calls with https
                <select
                  value={line.authority}
                  onChange={(event) => {
                    change({ authority: event.target.value });
                  }}
                >
                  <option value="">Not here</option>
                  {[...new Set([line.authority, ...certs.map(({ name }) => name.trim())])]
                    .filter((name) => name !== '')
                    .map((name) => (
                      <option key={name} value={name}>
                        Read with “{name}”
                      </option>
                    ))}
                </select>
                <small className="soft">
                  To read them, the proxy needs a certificate authority that the apps trust. Add it below.
                </small>
              </label>
            </div>
            <More
              of={line.more}
              change={(more) => {
                change({ more });
              }}
            />
          </Block>
        );
      })}
    </Section>
  );
}

function Certs({ lines, setLines }: LinesProps<CertLine>): JSX.Element {
  return (
    <Section
      legend="Certificates"
      hint="The files stay on the machine of the proxy. Here is only where it finds them."
      add="Add a certificate"
      onAdd={() => {
        setLines([...lines, { key: nextKey(lines), name: '', cert: '', keyFile: '', more: '' }]);
      }}
    >
      {lines.map((line) => {
        const change = (part: Partial<CertLine>): void => {
          setLines(changed(lines, line.key, part));
        };
        return (
          <Block
            key={line.key}
            label={`Certificate ${line.name}`}
            remove={() => {
              setLines(lines.filter(({ key }) => key !== line.key));
            }}
          >
            <div className="fields">
              <Field
                label="Certificate"
                value={line.name}
                placeholder="our-authority"
                required
                onChange={(event) => {
                  change({ name: event.target.value });
                }}
              />
              <Field
                label="File of the certificate"
                value={line.cert}
                placeholder="/etc/hotline/ca.pem"
                required={!isAmongOthers('cert', line.more)}
                onChange={(event) => {
                  change({ cert: event.target.value });
                }}
              />
              <Field
                label="File of its key"
                value={line.keyFile}
                placeholder="/etc/hotline/ca-key.pem"
                required={!isAmongOthers('key', line.more)}
                onChange={(event) => {
                  change({ keyFile: event.target.value });
                }}
              />
            </div>
            <More
              of={line.more}
              example='{ "key": { "env": "KEY_FILE" } }'
              change={(more) => {
                change({ more });
              }}
            />
          </Block>
        );
      })}
    </Section>
  );
}

const kinds: readonly { kind: ExporterLine['kind']; title: string }[] = [
  { kind: 'otlp', title: 'An OpenTelemetry collector' },
  { kind: 'console', title: 'The output of the proxy' },
  { kind: 'other', title: 'Another place' },
];

function Exporters({ lines, setLines }: LinesProps<ExporterLine>): JSX.Element {
  return (
    <Section
      legend="Where do records go?"
      hint="A record says what one call was. Each place gets all of them."
      add="Add a place"
      onAdd={() => {
        setLines([...lines, newExporter(nextKey(lines))]);
      }}
    >
      {lines.map((line, at) => {
        const change = (part: Partial<ExporterLine>): void => {
          setLines(changed(lines, line.key, part));
        };
        return (
          <Block
            key={line.key}
            label={`Place ${at + 1}`}
            remove={() => {
              setLines(lines.filter(({ key }) => key !== line.key));
            }}
          >
            <div className="fields">
              <label className="field">
                Records go to
                <select
                  value={line.kind}
                  onChange={(event) => {
                    const chosen = kinds.find(({ kind }) => kind === event.target.value);
                    if (chosen !== undefined) change({ kind: chosen.kind });
                  }}
                >
                  {kinds.map(({ kind, title }) => (
                    <option key={kind} value={kind}>
                      {title}
                    </option>
                  ))}
                </select>
              </label>
              {line.kind === 'otlp' && <Collector line={line} change={change} />}
            </div>
            {line.kind === 'otlp' && (
              <Headers
                lines={line.headers}
                setLines={(headers) => {
                  change({ headers });
                }}
              />
            )}
            {line.kind === 'otlp' && (
              <TelemetryTick
                line={line}
                change={(part) => {
                  // The proxy sends its own numbers to one place only.
                  setLines(
                    lines.map((other) =>
                      other.key === line.key
                        ? { ...other, ...part }
                        : part.sendsTelemetry === true
                          ? { ...other, sendsTelemetry: false }
                          : other,
                    ),
                  );
                }}
              />
            )}
            <More
              of={line.more}
              open={line.kind === 'other'}
              change={(more) => {
                change({ more });
              }}
            />
          </Block>
        );
      })}
    </Section>
  );
}

// TelemetryTick sends the proxy's own numbers to the collector too, so its
// details can show them (Q79, Q98).
function TelemetryTick({
  line,
  change,
}: {
  line: ExporterLine;
  change: (part: Partial<ExporterLine>) => void;
}): JSX.Element {
  return (
    <div className="fields">
      <label className="pick">
        <input
          type="checkbox"
          checked={line.sendsTelemetry}
          onChange={(event) => {
            change({ sendsTelemetry: event.target.checked });
          }}
        />
        Also send the proxy&apos;s own health numbers here
      </label>
      {line.sendsTelemetry && (
        <Field
          label="How often"
          hint="Such as 30s or 2m. Every minute when empty."
          value={line.metricInterval}
          placeholder="1m"
          onChange={(event) => {
            change({ metricInterval: event.target.value });
          }}
        />
      )}
    </div>
  );
}

function Collector({
  line,
  change,
}: {
  line: ExporterLine;
  change: (part: Partial<ExporterLine>) => void;
}): JSX.Element {
  return (
    <>
      <Field
        label="Address of the collector"
        value={line.endpoint}
        placeholder="https://collector.acme.example:4318"
        required={!isAmongOthers('endpoint', line.more)}
        onChange={(event) => {
          change({ endpoint: event.target.value });
        }}
      />
      <Field
        label="Folder for records that wait"
        hint="On the machine of the proxy, one for each place. Records wait there while the collector is away."
        value={line.queueFolder}
        onChange={(event) => {
          change({ queueFolder: event.target.value });
        }}
      />
      <Field
        label="Size of that folder"
        hint="At most, such as 1GiB. At least 64MiB."
        value={line.queueDisk}
        onChange={(event) => {
          change({ queueDisk: event.target.value });
        }}
      />
    </>
  );
}

function Headers({ lines, setLines }: LinesProps<HeaderLine>): JSX.Element {
  return (
    <div className="field">
      {lines.length > 0 && <span>Headers</span>}
      {lines.map((line) => {
        const change = (part: Partial<HeaderLine>): void => {
          setLines(changed(lines, line.key, part));
        };
        return (
          <div key={line.key} className="pair header">
            <input
              aria-label="Header"
              placeholder="Authorization"
              value={line.name}
              required
              onChange={(event) => {
                change({ name: event.target.value });
              }}
            />
            <select
              aria-label="Where its value is"
              value={line.from}
              onChange={(event) => {
                change({ from: event.target.value === 'file' ? 'file' : 'env' });
              }}
            >
              <option value="env">is in the variable</option>
              <option value="file">is in the file</option>
            </select>
            <input
              aria-label="Name of the variable or the file"
              placeholder={line.from === 'env' ? 'OTLP_AUTHORIZATION' : '/etc/hotline/authorization'}
              value={line.where}
              required
              onChange={(event) => {
                change({ where: event.target.value });
              }}
            />
            <button
              type="button"
              aria-label="Remove the header"
              onClick={() => {
                setLines(lines.filter(({ key }) => key !== line.key));
              }}
            >
              <Icon of="close" />
            </button>
          </div>
        );
      })}
      {lines.length > 0 && (
        <small className="soft">
          The value is a secret, so it is not here: each proxy reads it from a variable or a file on its own machine.
        </small>
      )}
      <div>
        <button
          type="button"
          onClick={() => {
            setLines([...lines, { key: nextKey(lines), name: '', from: 'env', where: '' }]);
          }}
        >
          Add a header, such as a login
        </button>
      </div>
    </div>
  );
}

interface SectionProps {
  legend: string;
  hint: string;
  add: string;
  onAdd: () => void;
  children: ReactNode;
}

function Section({ legend, hint, add, onAdd, children }: SectionProps): JSX.Element {
  return (
    <fieldset>
      <legend>{legend}</legend>
      <small className="soft">{hint}</small>
      {children}
      <div>
        <button type="button" onClick={onAdd}>
          {add}
        </button>
      </div>
    </fieldset>
  );
}

function Block({ label, remove, children }: { label: string; remove: () => void; children: ReactNode }): JSX.Element {
  return (
    <fieldset className="block" aria-label={label}>
      <div>{children}</div>
      <button type="button" className="flat" aria-label={`Remove: ${label}`} onClick={remove}>
        <Icon of="close" />
      </button>
    </fieldset>
  );
}

// More is for the settings that have no field, as they stand in a proxy's config file.
function More({
  of,
  example = '{ "socks5": {} }',
  open = false,
  change,
}: {
  of: string;
  example?: string;
  open?: boolean;
  change: (more: string) => void;
}): JSX.Element {
  const [first] = useState(of !== '');
  return (
    <details open={open || first}>
      <summary>Other settings</summary>
      <textarea
        aria-label="Other settings, as JSON"
        rows={4}
        spellCheck={false}
        placeholder={example}
        value={of}
        onChange={(event) => {
          change(event.target.value);
        }}
      />
      <small className="soft">As JSON, with the names they have in the config file of a proxy.</small>
    </details>
  );
}

interface ReviewProps {
  place: Place;
  before: ProxyConfig | undefined;
  now: NewProxyConfig;
  busy: boolean;
  edit: () => void;
  send: () => void;
}

function Review({ place, before, now, busy, edit, send }: ReviewProps): JSX.Element {
  const differences = differencesOf(before, now);
  return (
    <div className="card" tabIndex={-1} ref={focusHere}>
      <h2>{before === undefined ? 'What proxies get' : 'What changes'}</h2>
      {differences.length === 0 ? (
        <p>Nothing changes. Each proxy loads it again, also one that could not use it before.</p>
      ) : (
        <Differences of={differences} />
      )}
      <Reach place={place} id={before?.id ?? ''} tags={now.tags ?? {}} />
      <div className="acts">
        <button type="button" disabled={busy} onClick={edit}>
          Edit
        </button>
        <button type="button" className="go" disabled={busy} onClick={send}>
          {differences.length === 0 ? 'Send again' : 'Send to proxies'}
        </button>
      </div>
    </div>
  );
}

export function Differences({ of }: { of: Difference[] }): JSX.Element {
  return (
    <Table of="settings" names={{ Setting: '', Before: '', Now: '' }}>
      {of.map(({ place, before, now }) => (
        <li key={place} className="row">
          <b>{place}</b>
          <span className="value">{before ?? <span className="soft">None</span>}</span>
          <span className="value">{now ?? <span className="soft">None</span>}</span>
        </li>
      ))}
    </Table>
  );
}

const proxiesIn = (count: number): string =>
  count === 1 ? '1 connected proxy' : `${count.toLocaleString()} connected proxies`;

// Reach says to how many proxies it goes, before it does.
function Reach({ place, id, tags }: { place: Place; id: string; tags: Tags }): JSX.Element | null {
  const organization = place.organization.id;
  const { answer: proxies, error: noProxies } = useAsked(
    useCallback(() => allProxies(organization), [organization]),
    5,
  );
  const { answer: configs, error: noConfigs } = useAsked(
    useCallback(() => listProxyConfigs(organization), [organization]),
    5,
  );
  if (proxies === undefined || configs === undefined) {
    const error = noProxies ?? noConfigs;
    return error === undefined ? null : <Note kind="failed">{messageOf(error)}</Note>;
  }
  const { get, lose } = reachOf({ id, tags }, configs, proxies);
  return (
    <Note kind={lose > 0 ? 'refused' : 'info'}>
      <p>
        {get === 0
          ? 'No connected proxy gets it now. One that connects later with its tags does.'
          : `It goes at once to ${proxiesIn(get)}.`}
      </p>
      {lose > 0 && (
        <p>
          {proxiesIn(lose)} will not get it any more, as the tags changed. Each gets another proxy config that is for
          it, or keeps what it has.
        </p>
      )}
    </Note>
  );
}
