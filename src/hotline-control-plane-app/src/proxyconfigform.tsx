// The form of a proxy config, and the review before it goes to proxies. A new one and one
// that changes both use it.
import { useCallback, useEffect, useState } from 'react';
import type { JSX, ReactNode } from 'react';
import {
  Refused,
  createProxyConfig,
  allProxies,
  listCertificates,
  listOtelStorages,
  listProxyConfigs,
  messageOf,
} from './api.ts';
import { Link, go } from './address.tsx';
import { draftKey, keepDraft, readDraft } from './draft.ts';
import { useAction, useAsked } from './asking.ts';
import { Field, Icon, Note, Path, Table, Title, focusHere } from './parts.tsx';
import type { Place } from './place.ts';
import type { Certificate, OtelStorage, NewProxyConfig, ProxyConfig, Tags } from './read.ts';
import {
  WrongLine,
  otelStorageLineOf,
  differencesOf,
  hourlyKeyTypes,
  isAmongOthers,
  newExporter,
  newListener,
  newSettings,
  nextKey,
  reachOf,
  settingLinesOf,
  settingsIn,
} from './settings.ts';
import type { CertLine, Difference, ExporterLine, HeaderLine, ListenerLine, SettingLines } from './settings.ts';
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
// Its sections are the stages a call goes through in the proxy (Q6).
export function ProxyConfigEditor({ place, before, back, save }: EditorProps): JSX.Element {
  const organization = place.organization.id;
  const from = back ?? before;
  const key = draftKey(organization, before?.id);
  // A draft comes back, unless an older version is coming back instead.
  const [draft, setDraft] = useState(() => (back === undefined ? readDraft(key) : undefined));
  const [pristine] = useState(() => ({
    name: from?.name ?? '',
    tags: linesOf(from?.tags ?? {}),
    lines: from === undefined ? newSettings : settingLinesOf(from),
  }));
  const [name, setName] = useState(draft?.name ?? pristine.name);
  const [tags, setTags] = useState(draft?.tags ?? pristine.tags);
  const [lines, setLines] = useState(draft?.lines ?? pristine.lines);
  useEffect(() => {
    if (back !== undefined) return;
    const now = JSON.stringify({ name, tags, lines });
    // A draft that came back keeps the version it was started from, and its time
    // while it is as it came back.
    const asItCame =
      draft !== undefined && now === JSON.stringify({ name: draft.name, tags: draft.tags, lines: draft.lines });
    if (now === JSON.stringify(pristine)) keepDraft(key, undefined);
    else
      keepDraft(key, {
        name,
        tags,
        lines,
        version: draft?.version ?? before?.version ?? 0,
        at: asItCame ? draft.at : new Date().toISOString(),
      });
  }, [back, before?.version, draft, key, lines, name, pristine, tags]);
  const throwAway = (): void => {
    setName(pristine.name);
    setTags(pristine.tags);
    setLines(pristine.lines);
    setDraft(undefined);
    keepDraft(key, undefined);
  };
  const { answer: otelStorages = [], error: noOtelStorages } = useAsked(
    useCallback(() => listOtelStorages(organization), [organization]),
    30,
  );
  const { answer: certificates = [], error: noCertificates } = useAsked(
    useCallback(() => listCertificates(organization), [organization]),
    30,
  );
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
        otelStorages={otelStorages}
        certificates={certificates}
        busy={busy}
        edit={() => {
          setReviewed(undefined);
        }}
        send={() => {
          run(async () => {
            try {
              await save(contentOf(reviewed));
              // Going back to an older version leaves a draft of the newest as it is.
              if (back === undefined) keepDraft(key, undefined);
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
      const used = { ...lines, certificates: usedCertificates(lines, certificates) };
      setReviewed({ name: name.trim(), tags: tagsIn(tags), ...settingsIn(used) });
      setWrong('');
    } catch (failure) {
      if (!(failure instanceof WrongLine)) throw failure;
      setWrong(failure.message);
    }
  };
  const wrongTags = repeated(tags);
  const certOptions = [
    ...certificates.map(({ id, name: label }) => ({ value: id, label })),
    ...lines.certs.map(({ name: written }) => ({ value: written.trim(), label: written.trim() })),
  ].filter(({ value }) => value !== '');
  return (
    <form
      className="card"
      onSubmit={(event) => {
        event.preventDefault();
        if (wrongTags === '') review();
      }}
    >
      {error !== undefined && <Problems error={error} />}
      {draft !== undefined && (
        <Note kind="info">
          <p>
            {`Your draft from ${new Date(draft.at).toLocaleString()} is back. It stays in this browser until you send it.`}
            {before !== undefined &&
              draft.version !== before.version &&
              ` It was started on version ${draft.version}, and version ${before.version} was saved since: the review shows what it changes in that one.`}
          </p>
          <button type="button" onClick={throwAway}>
            Throw the draft away
          </button>
        </Note>
      )}
      {(noOtelStorages ?? noCertificates) !== undefined && (
        <Note kind="failed">{messageOf(noOtelStorages ?? noCertificates)}</Note>
      )}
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
        certs={certOptions}
        setLines={(listeners) => {
          setLines({ ...lines, listeners });
        }}
      />
      <fieldset className="stage">
        <legend>2. Checks</legend>
        <small className="soft">
          Set for you. Each call is checked against the spec of its api: a proxy gets the{' '}
          <Link to={place.of('apis')}>apis</Link> of its integrations.
        </small>
      </fieldset>
      <Processing
        lines={lines}
        certs={certOptions}
        change={(part) => {
          setLines({ ...lines, ...part });
        }}
      />
      <OtelStorages
        place={place}
        lines={lines}
        saved={otelStorages}
        change={(part) => {
          setLines({ ...lines, ...part });
        }}
      />
      {lines.exporters.length > 0 && (
        <Exporters
          lines={lines.exporters}
          setLines={(exporters) => {
            setLines({ ...lines, exporters });
          }}
        />
      )}
      {lines.certs.length > 0 && (
        <Certs
          lines={lines.certs}
          setLines={(certs) => {
            setLines({ ...lines, certs });
          }}
        />
      )}
      <p className="soft">
        Certificates are shared by proxy configs: add or change them on the page{' '}
        <Link to={place.of('certificates')}>Certificates</Link>.
      </p>
      {wrong !== '' && <Note kind="failed">{wrong}</Note>}
      <div className="acts end">
        <button type="submit" className="go">
          Review
        </button>
      </div>
    </form>
  );
}

// usedCertificates are the ids of the shared certificates that the listeners or the
// signing name, wherever they name them.
function usedCertificates(lines: SettingLines, certificates: readonly Certificate[]): string[] {
  const written = JSON.stringify([lines.listeners, lines.signingCert]);
  return certificates.filter(({ id }) => written.includes(id)).map(({ id }) => id);
}

// contentOf leaves out what only a saved version has. A version saved before
// a telemetry section was needed has none, which the control plane refuses
// with why.
export const contentOf = ({
  name,
  tags = {},
  listeners,
  certs,
  exporters,
  telemetry = {},
  records,
  ledger,
  specChecks,
  otelStorageIds,
  certificateIds,
  telemetryOtelStorageId,
  ...saved
}: Omit<NewProxyConfig, 'telemetry'> &
  Partial<Pick<NewProxyConfig, 'telemetry'>> &
  Partial<Pick<ProxyConfig, 'otelStorages' | 'certificates'>>): NewProxyConfig => {
  const otelStorages = otelStorageIds ?? saved.otelStorages?.map(({ id }) => id) ?? [];
  const certificates = certificateIds ?? saved.certificates?.map(({ id }) => id) ?? [];
  return {
    name,
    tags,
    listeners,
    ...(certs === undefined ? {} : { certs }),
    exporters,
    telemetry,
    ...(records === undefined ? {} : { records }),
    ...(ledger === undefined ? {} : { ledger }),
    ...(specChecks === undefined ? {} : { specChecks }),
    ...(otelStorages.length === 0 ? {} : { otelStorageIds: otelStorages }),
    ...(certificates.length === 0 ? {} : { certificateIds: certificates }),
    ...(telemetryOtelStorageId === undefined ? {} : { telemetryOtelStorageId }),
  };
};

// Problems are all that a proxy would say about the settings, as they may be many.
export function Problems({ error }: { error: unknown }): JSX.Element {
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

interface CertOption {
  value: string;
  label: string;
}

function Listeners({ lines, certs, setLines }: LinesProps<ListenerLine> & { certs: CertOption[] }): JSX.Element {
  return (
    <Section
      legend="1. Ingresses"
      hint="Where apps reach the proxy. Each listener is one port or one socket file."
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
                  {withChosen(certs, line.authority).map(({ value, label }) => (
                    <option key={value} value={value}>
                      Read with “{label}”
                    </option>
                  ))}
                </select>
                <small className="soft">
                  To read them, the proxy needs a certificate authority that the apps trust.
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

// withChosen adds what is chosen to the options, when it is none of them.
const withChosen = (options: readonly CertOption[], chosen: string): CertOption[] =>
  chosen === '' || options.some(({ value }) => value === chosen)
    ? [...options]
    : [...options, { value: chosen, label: chosen }];

function Certs({ lines, setLines }: LinesProps<CertLine>): JSX.Element {
  return (
    <Section
      legend="Certificates written in this config"
      hint="From before certificates were shared. The files stay on the machine of the proxy. Here is only where it finds them."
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

function Exporters({ lines, setLines }: LinesProps<ExporterLine>): JSX.Element {
  return (
    <Section
      legend="OTel storages written in this config"
      hint="From before OTel storages were shared. Each gets all records too."
      add="Add one here"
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
            label={`OTel storage ${at + 1}`}
            remove={() => {
              setLines(lines.filter(({ key }) => key !== line.key));
            }}
          >
            <div className="fields">{line.kind === 'otlp' && <OtelStorage line={line} change={change} />}</div>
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

// TelemetryTick sends the proxy's own numbers to the OTel storage too, so its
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

// OtelStorageFields are the settings of one OpenTelemetry collector, with its headers.
export function OtelStorageFields({
  line,
  change,
}: {
  line: ExporterLine;
  change: (part: Partial<ExporterLine>) => void;
}): JSX.Element {
  return (
    <>
      <div className="fields">
        <OtelStorage line={line} change={change} />
      </div>
      <Headers
        lines={line.headers}
        setLines={(headers) => {
          change({ headers });
        }}
      />
      <More
        of={line.more}
        example='{ "compression": "gzip" }'
        change={(more) => {
          change({ more });
        }}
      />
    </>
  );
}

interface StageProps {
  lines: SettingLines;
  change: (part: Partial<SettingLines>) => void;
}

// Processing is stage 3: labels on every record, and how batches of records are signed.
function Processing({ lines, certs, change }: StageProps & { certs: CertOption[] }): JSX.Element {
  return (
    <Section
      legend="3. Processing and signing"
      hint="Labels go on every record, trace and metric. Records are signed in batches, so that nobody can change them unseen."
      add="Add a label"
      onAdd={() => {
        change({ labels: [...lines.labels, { key: nextKey(lines.labels), name: '', value: '' }] });
      }}
    >
      {lines.labels.map((label) => (
        <div key={label.key} className="pair">
          <input
            aria-label="Label"
            placeholder="service.name"
            value={label.name}
            required
            onChange={(event) => {
              change({ labels: changed(lines.labels, label.key, { name: event.target.value }) });
            }}
          />
          <input
            aria-label="Its value"
            placeholder="invoices-proxy"
            value={label.value}
            onChange={(event) => {
              change({ labels: changed(lines.labels, label.key, { value: event.target.value }) });
            }}
          />
          <button
            type="button"
            aria-label={`Remove the label ${label.name}`}
            onClick={() => {
              change({ labels: lines.labels.filter(({ key }) => key !== label.key) });
            }}
          >
            <Icon of="close" />
          </button>
        </div>
      ))}
      <div className="fields">
        <label className="field">
          Key of each hour
          <select
            value={lines.hourlyKeyType}
            onChange={(event) => {
              change({ hourlyKeyType: event.target.value });
            }}
          >
            <option value="">As the proxy picks</option>
            {hourlyKeyTypes.map((type) => (
              <option key={type} value={type}>
                {type}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          Signed under
          <select
            value={lines.signingCert}
            onChange={(event) => {
              change({ signingCert: event.target.value });
            }}
          >
            <option value="">Nothing: each batch signs itself</option>
            {withChosen(certs, lines.signingCert).map(({ value, label }) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </select>
          <small className="soft">A certificate authority that whoever checks the records trusts.</small>
        </label>
      </div>
    </Section>
  );
}

// OtelStorages is stage 4: the shared OTel storages that get the records, and the one that
// gets the proxy's own health numbers.
function OtelStorages({
  place,
  lines,
  saved,
  change,
}: StageProps & { place: Place; saved: OtelStorage[] }): JSX.Element {
  const chosen = saved.filter(({ id }) => lines.otelStorages.includes(id));
  return (
    <fieldset>
      <legend>4. Records go to</legend>
      <small className="soft">
        OTel storages, such as OpenTelemetry collectors. Each gets all records. Add or change them on the page{' '}
        <Link to={place.of('otel-storages')}>OTel storage</Link>.
      </small>
      {saved.map((otelStorage) => (
        <label key={otelStorage.id} className="pick">
          <input
            type="checkbox"
            checked={lines.otelStorages.includes(otelStorage.id)}
            onChange={(event) => {
              const otelStorages = event.target.checked
                ? [...lines.otelStorages, otelStorage.id]
                : lines.otelStorages.filter((id) => id !== otelStorage.id);
              change({ otelStorages, ...(otelStorages.includes(lines.telemetryTo) ? {} : { telemetryTo: '' }) });
            }}
          />
          {otelStorage.name} <span className="soft">{otelStorageLineOf(otelStorage.settings).endpoint}</span>
        </label>
      ))}
      {saved.length === 0 && <p className="soft">No OTel storage yet.</p>}
      <div className="fields">
        <label className="field">
          The proxy&apos;s own health numbers go to
          <select
            value={lines.telemetryTo}
            onChange={(event) => {
              change({ telemetryTo: event.target.value });
            }}
          >
            <option value="">
              {lines.exporters.some(({ sendsTelemetry }) => sendsTelemetry)
                ? 'An OTel storage written in this config'
                : 'Pick one'}
            </option>
            {chosen.map(({ id, name }) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </select>
          <small className="soft">
            The organization&apos;s observability source, so that each proxy&apos;s details show them.
          </small>
        </label>
        {lines.telemetryTo !== '' && (
          <Field
            label="How often"
            hint="Such as 30s or 2m. Every minute when empty."
            value={lines.telemetryEvery}
            placeholder="1m"
            onChange={(event) => {
              change({ telemetryEvery: event.target.value });
            }}
          />
        )}
      </div>
    </fieldset>
  );
}

function OtelStorage({
  line,
  change,
}: {
  line: ExporterLine;
  change: (part: Partial<ExporterLine>) => void;
}): JSX.Element {
  return (
    <>
      <Field
        label="Address of the OTel storage"
        value={line.endpoint}
        placeholder="https://collector.acme.example:4318"
        required={!isAmongOthers('endpoint', line.more)}
        onChange={(event) => {
          change({ endpoint: event.target.value });
        }}
      />
      <Field
        label="Folder for records that wait"
        hint="On the machine of the proxy, one for each place. Records wait there while the OTel storage is away."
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
  otelStorages: readonly OtelStorage[];
  certificates: readonly Certificate[];
  busy: boolean;
  edit: () => void;
  send: () => void;
}

function Review({ place, before, now, otelStorages, certificates, busy, edit, send }: ReviewProps): JSX.Element {
  // The review tells the shared ones by their names, as they are now.
  const withCopies = {
    ...now,
    otelStorages: otelStorages.filter(({ id }) => now.otelStorageIds?.includes(id) ?? false),
    certificates: certificates.filter(({ id }) => now.certificateIds?.includes(id) ?? false),
  };
  // A listener and the signing name a certificate by its id: people know its name.
  const names = new Map([...(before?.certificates ?? []), ...certificates].map(({ id, name }) => [id, name]));
  const named = (value: string | undefined): string | undefined =>
    value === undefined ? undefined : (names.get(value) ?? value);
  const differences = differencesOf(before, withCopies)
    .map(({ key, names: where, before: was, now: is }) => ({ key, names: where, before: named(was), now: named(is) }))
    .filter((each) => each.before !== each.now);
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
      {of.map(({ key, names, before, now }) => (
        <li key={key} className="row">
          <Path names={names} />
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
