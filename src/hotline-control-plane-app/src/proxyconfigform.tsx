// The form of a proxy config, and the review before it goes to proxies. A new one and one
// that changes both use it.
import { useCallback, useEffect, useState } from 'react';
import type { JSX } from 'react';
import {
  Refused,
  createProxyConfig,
  allProxies,
  listCertificates,
  allIntegrations,
  listProxyConfigs,
  messageOf,
} from './api.ts';
import { Link, go } from './address.tsx';
import { draftKey, keepDraft, readDraft } from './draft.ts';
import { useAction, useAsked } from './asking.ts';
import { Card, Fold, Pairs, SettingField, Stage, countSet } from './fields.tsx';
import type { Option } from './fields.tsx';
import { Field, Icon, Note, Path, Table, Title, focusHere } from './parts.tsx';
import type { Place } from './place.ts';
import type { Certificate, NewProxyConfig, ProxyConfig, Tags } from './read.ts';
import {
  WrongLine,
  addressOf,
  differencesOf,
  hourlyKeyTypes,
  ingressOf,
  ingresses,
  isValues,
  newExporter,
  newListener,
  newSettings,
  nextKey,
  ownMetrics,
  partOf,
  reachOf,
  referenceOf,
  settingLinesOf,
  settingsIn,
  valueAt,
  withValue,
} from './settings.ts';
import type { Difference, ExporterLine, PartLine, SettingLines, Values } from './settings.ts';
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
  // round starts the fields afresh when a draft is thrown away.
  const [round, setRound] = useState(0);
  const throwAway = (): void => {
    setRound(round + 1);
    setName(pristine.name);
    setTags(pristine.tags);
    setLines(pristine.lines);
    setDraft(undefined);
    keepDraft(key, undefined);
  };
  const { answer: certificates = [], error: noCertificates } = useAsked(
    useCallback(() => listCertificates(organization), [organization]),
    30,
  );
  const { answer: allOfThem = [] } = useAsked(
    useCallback(() => allIntegrations(organization), [organization]),
    30,
  );
  const integrations = allOfThem.map(({ id, name: label }) => ({ value: id, label }));
  const [reviewed, setReviewed] = useState<NewProxyConfig | undefined>(
    back === undefined ? undefined : contentOf(back),
  );
  const [wrong, setWrong] = useState('');
  const { busy, error, run } = useAction();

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
  const certOptions: Option[] = [
    ...certificates.map(({ id, name: label }) => ({ value: id, label })),
    ...lines.certs.map(({ name: written }) => ({ value: written.trim(), label: written.trim() })),
  ].filter(({ value }) => value !== '');
  return (
    <>
      {reviewed !== undefined && (
        <Review
          place={place}
          before={before}
          now={reviewed}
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
      )}
      {/* The form stays while the review shows, hidden, so each field keeps what it was typed as. */}
      <form
        key={round}
        hidden={reviewed !== undefined}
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
        {noCertificates !== undefined && <Note kind="failed">{messageOf(noCertificates)}</Note>}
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
          lines={lines}
          certs={certOptions}
          integrations={integrations}
          change={(part) => {
            setLines({ ...lines, ...part });
          }}
        />
        <Checks
          lines={lines}
          place={place}
          change={(part) => {
            setLines({ ...lines, ...part });
          }}
        />
        <Processing
          lines={lines}
          certs={certOptions}
          change={(part) => {
            setLines({ ...lines, ...part });
          }}
        />
        <Exporters
          lines={lines}
          change={(part) => {
            setLines({ ...lines, ...part });
          }}
        />
        <Certs
          lines={lines}
          place={place}
          change={(part) => {
            setLines({ ...lines, ...part });
          }}
        />
        {wrong !== '' && <Note kind="failed">{wrong}</Note>}
        <div className="acts end">
          <button type="submit" className="go">
            Review
          </button>
        </div>
      </form>
    </>
  );
}

// usedCertificates are the ids of the shared certificates that the listeners or the
// signing name, wherever they name them.
function usedCertificates(lines: SettingLines, certificates: readonly Certificate[]): string[] {
  const written = JSON.stringify([lines.listeners, lines.ledger]);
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
  certificateIds,
  ...saved
}: Omit<NewProxyConfig, 'telemetry'> &
  Partial<Pick<NewProxyConfig, 'telemetry'>> &
  Partial<Pick<ProxyConfig, 'certificates'>>): NewProxyConfig => {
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
    ...(certificates.length === 0 ? {} : { certificateIds: certificates }),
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

const changed = <T extends { key: number }>(lines: readonly T[], key: number, part: Partial<T>): T[] =>
  lines.map((line) => (line.key === key ? { ...line, ...part } : line));

interface StageProps {
  lines: SettingLines;
  change: (part: Partial<SettingLines>) => void;
}

// put gives what changes one setting of a part, kept at path. keep says how many keys
// of path stay when the setting goes, such as the kind of a listener.
const put =
  (value: Values, set: (value: Values) => void, path: readonly string[], keep = 0) =>
  (now: unknown): void => {
    set(withValue(value, path, now, keep));
  };

// titleOf says what an address is, as people say it, also when the proxy reads it on
// its machine.
function titleOf(address: unknown): string {
  const reference = referenceOf(address);
  if (reference !== undefined)
    return reference.from === 'env'
      ? `the address in the variable ${reference.where}`
      : `the address in the file ${reference.where}`;
  return typeof address === 'string' ? addressOf(address) : '';
}

const counted = (count: number, one: string, many: string): string =>
  count === 1 ? `1 ${one}` : `${count.toLocaleString()} ${many}`;

interface ListenersProps extends StageProps {
  certs: Option[];
  integrations: Option[];
}

// Listeners is stage 1: the ingresses, each a card of its kind (UX review, Q2).
function Listeners({ lines, certs, integrations, change }: ListenersProps): JSX.Element {
  const [adding, setAdding] = useState(false);
  const listeners = lines.listeners;
  return (
    <Stage
      legend="1. Calls come in at"
      hint="Where apps reach the proxy. Each ingress is one port or one socket file."
      status={
        listeners.length === 0
          ? { done: false, says: 'Needs one ingress' }
          : { done: true, says: `Done, ${counted(listeners.length, 'ingress', 'ingresses')}` }
      }
    >
      {listeners.map((line) => (
        <ListenerCard
          key={line.key}
          line={line}
          certs={certs}
          integrations={integrations}
          set={(value) => {
            change({ listeners: changed(listeners, line.key, { value }) });
          }}
          remove={() => {
            change({ listeners: listeners.filter(({ key }) => key !== line.key) });
          }}
        />
      ))}
      <div className="adding">
        <button
          type="button"
          aria-expanded={adding}
          onClick={() => {
            setAdding(!adding);
          }}
        >
          Add an ingress <Icon of="down" />
        </button>
        {adding && (
          <div className="menu kinds" aria-label="Kinds of ingress">
            {ingresses.map(({ kind, name, says }) => (
              <button
                key={kind}
                type="button"
                onClick={() => {
                  setAdding(false);
                  change({ listeners: [...listeners, newListener(kind, listeners)] });
                }}
              >
                <b>{name}</b>
                <small className="soft">{says}</small>
              </button>
            ))}
          </div>
        )}
      </div>
    </Stage>
  );
}

const signs = 'Signs a certificate for each site the apps call. Apps must trust it.';

function ListenerCard({
  line,
  certs,
  integrations,
  set,
  remove,
}: {
  line: PartLine;
  certs: Option[];
  integrations: Option[];
  set: (value: Values) => void;
  remove: () => void;
}): JSX.Element {
  const { value } = line;
  const kind = ingressOf(value);
  const part = partOf(kind);
  const at = (...path: string[]): unknown => valueAt(value, path);
  const to = (...path: string[]): ((now: unknown) => void) => put(value, set, path, 1);
  const name = ingresses.find((each) => each.kind === kind)?.name ?? '';
  const readsNothing = at('protocol') === 'tcp';
  const address = (
    <SettingField
      label="Address"
      hint={
        kind === 'capture'
          ? 'A socket file, such as unix:///var/run/hotline/capture.sock.'
          : 'Such as tcp://:8080, or a socket file such as unix:///run/hotline.sock.'
      }
      expects="Expects an address such as tcp://:8080."
      kind={{ is: 'text', example: ingresses.find((each) => each.kind === kind)?.address ?? '' }}
      value={at('address')}
      required
      change={to('address')}
    />
  );
  const authority = (label: string): JSX.Element => (
    <SettingField
      label={label}
      hint={signs}
      expects="Expects the name of a certificate authority."
      kind={{ is: 'choice', options: certs, byDefault: 'None' }}
      value={at(part, 'cert')}
      change={to(part, 'cert')}
    />
  );
  const integration = (
    <SettingField
      label="Integration for calls of no other"
      hint="Calls that name no integration are read as this one's."
      expects="Expects the id of an integration."
      kind={{ is: 'choice', options: integrations, byDefault: 'None' }}
      value={at(part, 'integration')}
      change={to(part, 'integration')}
    />
  );
  const passthrough = (
    <SettingField
      label="Sites relayed untouched"
      hint="The proxy does not read calls to these hosts, such as those of a bank."
      expects="Expects a list of host names."
      kind={{ is: 'chips', example: 'Add a host, such as *.bank.example' }}
      value={at(part, 'passthrough')}
      change={to(part, 'passthrough')}
    />
  );
  const ports = (
    <SettingField
      label="Ports read as calls"
      hint="The proxy reads calls to these ports. Others it relays as they are. Without a list it reads 80 and 443."
      expects="Expects a list of ports."
      kind={{ is: 'chips', example: 'Add a port', numbers: true, byDefault: '80, 443' }}
      value={at(part, 'ports')}
      change={(now) => {
        // An empty list reads no port, unlike no list, which reads 80 and 443: so it stays.
        if (Array.isArray(now) && now.length === 0) {
          set({ ...value, [part]: { ...(isValues(value[part]) ? value[part] : {}), ports: [] } });
        } else {
          to(part, 'ports')(now);
        }
      }}
    />
  );
  const readNothing = (
    <SettingField
      label="Read nothing, only relay the bytes"
      hint="Then there is nothing to sign, so the certificate and the lists go."
      expects="Expects tcp or http."
      kind={{ is: 'tick', on: 'tcp' }}
      value={at('protocol')}
      change={(now) => {
        // With protocol tcp the proxy refuses the settings that read calls: the
        // certificates, the ports and the lists. The integration and the mode stay.
        const inner = isValues(value[part]) ? value[part] : {};
        const kept =
          now === 'tcp'
            ? Object.fromEntries(Object.entries(inner).filter(([each]) => each === 'integration' || each === 'mode'))
            : inner;
        const { protocol: _protocol, cert: _cert, [part]: _part, ...rest } = value;
        const listenerCert = now === 'tcp' || value['cert'] === undefined ? {} : { cert: value['cert'] };
        set({ ...rest, ...listenerCert, [part]: kept, ...(now === undefined ? {} : { protocol: now }) });
      }}
    />
  );
  // A certificate written for the whole listener holds for each of its parts.
  const listenerCert = 'cert' in value && (
    <div className="fields">
      <SettingField
        label="Certificate for every part"
        hint="Written for the whole listener: each part that has none of its own uses it."
        expects="Expects the name of a certificate."
        kind={{ is: 'choice', options: certs, byDefault: 'None' }}
        value={at('cert')}
        change={to('cert')}
      />
    </div>
  );
  return (
    <Card title={`${name} at ${titleOf(at('address'))}`} remove={remove}>
      {listenerCert}
      {kind === 'plain' && <div className="fields">{address}</div>}
      {kind === 'https' && (
        <div className="fields">
          {address}
          <HttpsFields value={value} certs={certs} to={to} />
        </div>
      )}
      {kind === 'tunnels' && (
        <>
          <div className="fields">
            {address}
            {authority('Certificate for signing')}
          </div>
          <label className="pick tick">
            <input
              type="checkbox"
              checked={'tls' in value}
              onChange={(event) => {
                const { tls: _tls, ...rest } = value;
                set(event.target.checked ? { ...value, tls: {} } : rest);
              }}
            />
            Also take calls with https directly
          </label>
          {'tls' in value && (
            <div className="fields">
              <HttpsFields value={value} certs={certs} to={to} />
            </div>
          )}
          <Fold set={countSet(at(part, 'passthrough'))}>{passthrough}</Fold>
        </>
      )}
      {kind === 'firewall' && (
        <>
          <div className="fields">
            {address}
            {integration}
            {!readsNothing && authority('Certificate for signing')}
          </div>
          <Fold set={countSet(at('protocol'), at(part, 'passthrough'), at(part, 'ech', 'relay'))}>
            {readNothing}
            {!readsNothing && passthrough}
            {!readsNothing && (
              <SettingField
                label="Hidden names relayed (ECH)"
                hint="Calls that hide which site they are for behind one of these names are relayed untouched."
                expects="Expects a list of host names."
                kind={{ is: 'chips', example: 'Add a host' }}
                value={at(part, 'ech', 'relay')}
                change={to(part, 'ech', 'relay')}
              />
            )}
          </Fold>
        </>
      )}
      {kind === 'capture' && (
        <>
          <div className="fields">
            {address}
            {!readsNothing && authority('Certificate for signing')}
          </div>
          <Fold set={countSet(at('protocol'), at(part, 'ports'), at(part, 'passthrough'))}>
            {readNothing}
            {!readsNothing && ports}
            {!readsNothing && passthrough}
          </Fold>
        </>
      )}
      {kind === 'socks5' && (
        <>
          <div className="fields">
            {address}
            {authority('Certificate for signing')}
            {integration}
          </div>
          <Fold set={countSet(at(part, 'ports'), at(part, 'passthrough'))}>
            {ports}
            {passthrough}
          </Fold>
        </>
      )}
    </Card>
  );
}

// HttpsFields are those of calls that apps make with https to the proxy itself.
function HttpsFields({
  value,
  certs,
  to,
}: {
  value: Values;
  certs: Option[];
  to: (...path: string[]) => (now: unknown) => void;
}): JSX.Element {
  return (
    <>
      <SettingField
        label="Certificate for https"
        hint="The certificate apps see, or the authority that signs one for each name."
        expects="Expects the name of a certificate."
        kind={{ is: 'choice', options: certs, byDefault: 'None' }}
        value={valueAt(value, ['tls', 'cert'])}
        change={to('tls', 'cert')}
      />
      <SettingField
        label="Apps are shown"
        hint=""
        expects="Expects serve or sign."
        kind={{
          is: 'choice',
          options: [{ value: 'sign', label: 'A certificate signed for each name' }],
          byDefault: 'The certificate as it is',
        }}
        value={valueAt(value, ['tls', 'mode']) === 'serve' ? undefined : valueAt(value, ['tls', 'mode'])}
        change={to('tls', 'mode')}
      />
    </>
  );
}

// Checks is stage 2: set for you, from the apis of the proxy's integrations.
function Checks({ place, lines, change }: StageProps & { place: Place }): JSX.Element {
  const { specChecks } = lines;
  const to = (name: string): ((now: unknown) => void) =>
    put(
      specChecks,
      (value) => {
        change({ specChecks: value });
      },
      [name],
    );
  return (
    <Stage legend="2. Checks" status={{ done: true, says: 'Done' }}>
      <div className="item line">
        <span>
          Set for you. Each call is checked against the spec of its api: a proxy gets the{' '}
          <Link to={place.of('apis')}>apis</Link> of its integrations.
        </span>
        <Fold set={countSet(specChecks['queueMemory'], specChecks['maxRecordedErrors'])}>
          <SettingField
            label="Memory for calls waiting to be checked"
            hint="At most. Calls past it are not checked."
            expects="Expects a size such as 64MiB."
            kind={{ is: 'size', byDefault: '64MiB' }}
            value={specChecks['queueMemory']}
            change={to('queueMemory')}
          />
          <SettingField
            label="Problems listed in a record at most"
            hint="Of each side of a call, from 1 to 1,000."
            expects="Expects a whole number."
            kind={{ is: 'number', byDefault: 20 }}
            value={specChecks['maxRecordedErrors']}
            change={to('maxRecordedErrors')}
          />
        </Fold>
      </div>
    </Stage>
  );
}

// Processing is stage 3: labels on every record, and how batches of records are signed.
function Processing({ lines, certs, change }: StageProps & { certs: Option[] }): JSX.Element {
  const { ledger } = lines;
  const to = (...path: string[]): ((now: unknown) => void) =>
    put(
      ledger,
      (value) => {
        change({ ledger: value });
      },
      path,
    );
  return (
    <Stage
      legend="3. Processing and signing"
      hint="Labels go on every record, trace and metric. Records are signed in batches, so that nobody can change them unseen."
      status={{ done: true, says: 'Done' }}
    >
      <div className="item">
        <Pairs
          label="Labels on every record"
          name={{ label: 'Label', example: 'service.name' }}
          value={{ label: 'Its value', example: 'invoices-proxy' }}
          add="Add a label"
          rows={lines.labels}
          change={(labels) => {
            change({ labels });
          }}
        />
        <div className="fields">
          <SettingField
            label="A batch closes every"
            hint="Or sooner, when it is full."
            expects="Expects a duration such as 10s."
            kind={{ is: 'duration', byDefault: '10s' }}
            value={valueAt(ledger, ['batch', 'every'])}
            change={to('batch', 'every')}
          />
          <SettingField
            label="or at this many records"
            hint=""
            expects="Expects a whole number."
            kind={{ is: 'number', byDefault: 65_536 }}
            value={valueAt(ledger, ['batch', 'maxRecords'])}
            change={to('batch', 'maxRecords')}
          />
          <SettingField
            label="Key of each hour"
            hint="The strongest first."
            expects="Expects a key type such as ml-dsa-87."
            kind={{
              is: 'choice',
              options: hourlyKeyTypes.slice(1).map((type) => ({ value: type, label: type })),
              byDefault: `${hourlyKeyTypes[0] ?? ''}, the default`,
            }}
            value={valueAt(ledger, ['signing', 'hourlyKeyType'])}
            change={to('signing', 'hourlyKeyType')}
          />
          <SettingField
            label="Signed under"
            hint="A certificate authority that whoever checks the records trusts."
            expects="Expects the name of a certificate authority."
            kind={{ is: 'choice', options: certs, byDefault: 'Nothing: each batch signs itself' }}
            value={valueAt(ledger, ['signing', 'cert'])}
            change={to('signing', 'cert')}
          />
        </div>
      </div>
    </Stage>
  );
}

const signals: readonly Option[] = [
  { value: 'logs', label: 'Records' },
  { value: 'traces', label: 'Traces' },
  { value: 'metrics', label: 'Metrics' },
];

// Exporters is stage 4: the OpenTelemetry collectors, each a card titled by its address.
function Exporters({ lines, change }: StageProps): JSX.Element {
  const { exporters, telemetry } = lines;
  const ticked = exporters.some(({ sendsTelemetry }) => sendsTelemetry);
  const elsewhere = valueAt(telemetry, ['otlp', 'endpoint']);
  return (
    <Stage
      legend="4. Records go to"
      hint="OpenTelemetry collectors. Each gets all records. The one ticked also gets the proxy's own health numbers, for the organization's observability source."
      status={
        exporters.length === 0
          ? { done: false, says: 'Needs a collector' }
          : ticked
            ? { done: true, says: `Done, ${counted(exporters.length, 'collector', 'collectors')}` }
            : { done: false, says: 'Needs a collector for health numbers' }
      }
    >
      {!ticked && elsewhere !== undefined && (
        <Note kind="info">
          {exporters.some(({ value }) => JSON.stringify(value['endpoint']) === JSON.stringify(elsewhere))
            ? `The proxy's own health numbers go to ${titleOf(elsewhere)} with other connection settings than its collector here. Tick that collector to use its settings.`
            : `The proxy's own health numbers go to ${titleOf(elsewhere)}, where none of these collectors is. Tick one to send them there instead.`}
        </Note>
      )}
      {!ticked && (Object.keys(telemetry).length > 0 || lines.resource.length > 0) && (
        <fieldset className="item" aria-label="The proxy's own health numbers">
          <div className="title">
            <h3>The proxy&apos;s own health numbers</h3>
          </div>
          <div className="fields">
            <SettingField
              label="Health numbers every"
              expects="Expects a duration such as 1m."
              kind={{ is: 'duration', byDefault: '1m' }}
              value={valueAt(telemetry, ['otlp', 'metricInterval'])}
              change={put(
                telemetry,
                (now) => {
                  change({ telemetry: now });
                },
                ['otlp', 'metricInterval'],
              )}
            />
            <OwnNumbers lines={lines} change={change} />
          </div>
        </fieldset>
      )}
      {exporters.length === 0 && <p className="soft">Nowhere yet: add the collector of the observability source.</p>}
      {exporters.map((line) => (
        <Collector
          key={line.key}
          line={line}
          lines={lines}
          change={change}
          remove={() => {
            change({ exporters: exporters.filter(({ key }) => key !== line.key) });
          }}
        />
      ))}
      <div>
        <button
          type="button"
          onClick={() => {
            change({ exporters: [...exporters, newExporter(nextKey(exporters))] });
          }}
        >
          Add a collector
        </button>
      </div>
    </Stage>
  );
}

function Collector({
  line,
  lines,
  change,
  remove,
}: StageProps & { line: ExporterLine; remove: () => void }): JSX.Element {
  const { value } = line;
  const set = (part: Partial<ExporterLine>): void => {
    change({ exporters: changed(lines.exporters, line.key, part) });
  };
  const at = (...path: string[]): unknown => valueAt(value, path);
  const to = (...path: string[]): ((now: unknown) => void) =>
    put(
      value,
      (now) => {
        set({ value: now });
      },
      path,
    );
  const own = (...path: string[]): ((now: unknown) => void) =>
    put(
      lines.telemetry,
      (telemetry) => {
        change({ telemetry });
      },
      ['otlp', ...path],
    );
  const disabled = valueAt(lines.telemetry, ['disable']);
  const address = titleOf(at('endpoint'));
  return (
    <Card
      title={
        address === ''
          ? 'A new collector'
          : referenceOf(at('endpoint')) === undefined
            ? address
            : `Collector at ${address}`
      }
      remove={remove}
    >
      <label className="pick tick sends-own">
        <input
          type="radio"
          name="health"
          checked={line.sendsTelemetry}
          onChange={() => {
            // The proxy sends its own numbers to one place only (Q79, Q98).
            change({
              exporters: lines.exporters.map((other) => ({ ...other, sendsTelemetry: other.key === line.key })),
            });
          }}
        />
        Also gets the proxy&apos;s own health numbers
      </label>
      <div className="fields">
        <SettingField
          label="Address of the collector"
          hint="Such as https://collector.acme.example:4318."
          expects="Expects an address such as https://collector:4318."
          kind={{ is: 'text', example: 'https://collector.acme.example:4318' }}
          value={at('endpoint')}
          required
          change={to('endpoint')}
        />
        {line.sendsTelemetry && (
          <SettingField
            label="Health numbers every"
            hint=""
            expects="Expects a duration such as 1m."
            kind={{ is: 'duration', byDefault: '1m' }}
            value={valueAt(lines.telemetry, ['otlp', 'metricInterval'])}
            change={own('metricInterval')}
          />
        )}
      </div>
      <Pairs
        label="Headers"
        name={{ label: 'Header', example: 'Authorization' }}
        value={{ label: 'Its value', example: 'OTLP_AUTHORIZATION' }}
        add="Add a header, such as a login"
        secret
        rows={line.headers}
        change={(headers) => {
          set({ headers });
        }}
      />
      <div className="fields">
        <SettingField
          label="Folder for records that wait"
          hint="On the machine of the proxy, one for each collector. Records wait there while the collector is away."
          expects="Expects the path of a folder."
          kind={{ is: 'text', example: '/var/lib/hotline/queue' }}
          value={at('queueFolder')}
          change={to('queueFolder')}
        />
        <SettingField
          label="Size of that folder"
          hint="At most. At least 64MiB."
          expects="Expects a size such as 1GiB."
          kind={{ is: 'size' }}
          value={at('queueDisk')}
          change={to('queueDisk')}
        />
      </div>
      <Fold
        set={countSet(
          at('tls'),
          at('signals'),
          at('compression'),
          at('h2c'),
          at('queueSize'),
          at('logInterval'),
          at('traceInterval'),
          at('metricInterval'),
          at('temporality'),
          at('dropIdleSeriesAfter'),
          at('maxSeriesPerMetric'),
          ...(line.sendsTelemetry ? [lines.resource.length === 0 ? undefined : lines.resource, disabled] : []),
        )}
      >
        <h4>Sending</h4>
        <SettingField
          label="Sends"
          hint="All three when all are ticked."
          expects="Expects a list of logs, traces and metrics."
          kind={{ is: 'ticks', options: signals }}
          value={at('signals')}
          change={to('signals')}
        />
        <SettingField
          label="Compression"
          expects="Expects gzip or none."
          kind={{ is: 'choice', options: [{ value: 'none', label: 'None' }], byDefault: 'gzip, the default' }}
          value={at('compression')}
          change={to('compression')}
        />
        <SettingField
          label="HTTP/2 without TLS"
          hint="Only for an http:// address."
          expects="Expects true or false."
          kind={{ is: 'tick', on: 'true' }}
          value={at('h2c')}
          change={to('h2c')}
        />
        <SettingField
          label="Records waiting in memory"
          hint="At most, before they wait in the folder."
          expects="Expects a whole number."
          kind={{ is: 'number', byDefault: 10_000 }}
          value={at('queueSize')}
          change={to('queueSize')}
        />
        <h4>Security</h4>
        <label className="pick tick">
          <input
            type="checkbox"
            checked={'tls' in value}
            onChange={(event) => {
              const { tls: _tls, ...rest } = value;
              set({ value: event.target.checked ? { ...value, tls: {} } : rest });
            }}
          />
          Uses TLS files of its own
        </label>
        {'tls' in value && (
          <>
            <SettingField
              label="Certificate authority file"
              hint="To trust the collector's certificate."
              expects="Expects the path of a file."
              kind={{ is: 'text', example: '/etc/hotline/collector-ca.pem' }}
              value={at('tls', 'ca')}
              change={put(
                value,
                (now) => {
                  set({ value: now });
                },
                ['tls', 'ca'],
                1,
              )}
            />
            <SettingField
              label="Client certificate file"
              expects="Expects the path of a file."
              kind={{ is: 'text', example: '/etc/hotline/client.pem' }}
              value={at('tls', 'cert')}
              change={put(
                value,
                (now) => {
                  set({ value: now });
                },
                ['tls', 'cert'],
                1,
              )}
            />
            <SettingField
              label="Its key file"
              expects="Expects the path of a file."
              kind={{ is: 'text', example: '/etc/hotline/client-key.pem' }}
              value={at('tls', 'key')}
              change={put(
                value,
                (now) => {
                  set({ value: now });
                },
                ['tls', 'key'],
                1,
              )}
            />
          </>
        )}
        <h4>Timing</h4>
        <SettingField
          label="Records go every"
          expects="Expects a duration such as 15s."
          kind={{ is: 'duration', byDefault: '15s' }}
          value={at('logInterval')}
          change={to('logInterval')}
        />
        <SettingField
          label="Traces go every"
          expects="Expects a duration such as 15s."
          kind={{ is: 'duration', byDefault: '15s' }}
          value={at('traceInterval')}
          change={to('traceInterval')}
        />
        <SettingField
          label="Call metrics go every"
          expects="Expects a duration such as 1m."
          kind={{ is: 'duration', byDefault: '1m' }}
          value={at('metricInterval')}
          change={to('metricInterval')}
        />
        <SettingField
          label="Metrics count"
          expects="Expects cumulative or delta."
          kind={{
            is: 'choice',
            options: [{ value: 'delta', label: 'Since the last send' }],
            byDefault: 'Since the start, the default',
          }}
          value={at('temporality')}
          change={to('temporality')}
        />
        <SettingField
          label="Forget a quiet series after"
          hint="Longer than how often call metrics go."
          expects="Expects a duration such as 10m."
          kind={{ is: 'duration', byDefault: '10m' }}
          value={at('dropIdleSeriesAfter')}
          change={to('dropIdleSeriesAfter')}
        />
        <SettingField
          label="Series per metric at most"
          expects="Expects a whole number."
          kind={{ is: 'number', byDefault: 2000 }}
          value={at('maxSeriesPerMetric')}
          change={to('maxSeriesPerMetric')}
        />
        {line.sendsTelemetry && (
          <>
            <h4>The proxy&apos;s own health numbers</h4>
            <OwnNumbers lines={lines} change={change} />
          </>
        )}
      </Fold>
    </Card>
  );
}

// Certs are the certificates written in the config itself, at the end of the form
// behind a quiet link, as shared certificates have their own page.
function Certs({ place, lines, change }: StageProps & { place: Place }): JSX.Element {
  const { certs } = lines;
  return (
    <details className="written">
      <summary>{`Certificates written in this config (${certs.length.toLocaleString()})`}</summary>
      <small className="soft">
        Certificates are shared by proxy configs: add or change them on the page{' '}
        <Link to={place.of('certificates')}>Certificates</Link>. These are written in this config only. The files stay
        on the machine of the proxy; here is only where it finds them.
      </small>
      {certs.map((line) => {
        const set = (part: Partial<PartLine>): void => {
          change({ certs: changed(certs, line.key, part) });
        };
        const to = (name: string): ((now: unknown) => void) =>
          put(
            line.value,
            (value) => {
              set({ value });
            },
            [name],
          );
        return (
          <Card
            key={line.key}
            title={`Certificate ${line.name}`}
            remove={() => {
              change({ certs: certs.filter(({ key }) => key !== line.key) });
            }}
          >
            <div className="fields">
              <Field
                label="Name"
                value={line.name}
                placeholder="our-authority"
                required
                onChange={(event) => {
                  set({ name: event.target.value });
                }}
              />
              <SettingField
                label="File of the certificate"
                expects="Expects the path of a file."
                kind={{ is: 'text', example: '/etc/hotline/ca.pem' }}
                value={line.value['cert']}
                required
                change={to('cert')}
              />
              <SettingField
                label="File of its key"
                expects="Expects the path of a file."
                kind={{ is: 'text', example: '/etc/hotline/ca-key.pem' }}
                value={line.value['key']}
                required
                change={to('key')}
              />
            </div>
          </Card>
        );
      })}
      <div>
        <button
          type="button"
          onClick={() => {
            change({ certs: [...certs, { key: nextKey(certs), name: '', value: {} }] });
          }}
        >
          Add a certificate
        </button>
      </div>
    </details>
  );
}

interface ReviewProps {
  place: Place;
  before: ProxyConfig | undefined;
  now: NewProxyConfig;
  certificates: readonly Certificate[];
  busy: boolean;
  edit: () => void;
  send: () => void;
}

function Review({ place, before, now, certificates, busy, edit, send }: ReviewProps): JSX.Element {
  // The review tells the shared ones by their names, as they are now.
  const withCopies = {
    ...now,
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

// OwnNumbers are the settings of the proxy's own health numbers besides where they go:
// labels of where the proxy runs, and the numbers not sent.
function OwnNumbers({ lines, change }: StageProps): JSX.Element {
  return (
    <>
      <Pairs
        label="Labels of where the proxy runs"
        name={{ label: 'Label', example: 'deployment.environment' }}
        value={{ label: 'Its value', example: 'prod' }}
        add="Add a label"
        rows={lines.resource}
        change={(resource) => {
          change({ resource });
        }}
      />
      <SettingField
        label="Numbers not sent"
        expects="Expects a list of the names of metrics."
        kind={{
          is: 'checklist',
          options: ownMetrics,
          says: (count) => (count === 0 ? 'All are sent.' : `${count.toLocaleString()} not sent.`),
        }}
        value={valueAt(lines.telemetry, ['disable'])}
        change={put(
          lines.telemetry,
          (telemetry) => {
            change({ telemetry });
          },
          ['disable'],
        )}
      />
    </>
  );
}
