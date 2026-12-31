// The page of one proxy config: what it says, what proxies did with it, and its versions.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import {
  changeProxyConfig,
  createProxyConfig,
  deleteProxyConfig,
  getProxyConfigRollout,
  isRefused,
  listProxyConfigs,
  listProxyConfigVersions,
  messageOf,
} from './api.ts';
import { Link, go } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { ConfigFile } from './configfile.tsx';
import { Confirm } from './confirm.tsx';
import { NoPage } from './nopage.tsx';
import { Field, Icon, Note, Table, TagList, Title, focusHere, focusTitle } from './parts.tsx';
import type { Place } from './place.ts';
import { Differences, ProxyConfigEditor, Problems, contentOf } from './proxyconfigform.tsx';
import type { ProxyConfig, Tags } from './read.ts';
import { differencesOf, placesOf } from './settings.ts';
import { TagFields, linesOf, repeated, tagsIn } from './tagfields.tsx';

// Changing is the version that changes, as it was when the form opened, and the older
// one that comes back, if it is about that.
interface Changing {
  before: ProxyConfig;
  back?: ProxyConfig;
}

export function ProxyConfigPage({ place, id }: { place: Place; id: string }): JSX.Element | null {
  const organization = place.organization.id;
  const {
    answer: versions,
    error,
    got,
  } = useAsked(
    useCallback(() => listProxyConfigVersions(organization, id), [organization, id]),
    30,
  );
  const [changing, setChanging] = useState<Changing>();
  const [cloning, setCloning] = useState(false);
  const close = (): void => {
    setChanging(undefined);
    focusTitle();
  };
  const newest = versions?.[0];
  // It may have been deleted in the meantime.
  if (isRefused(error, 404) || isRefused(error, 400)) return <NoPage />;
  if (versions === undefined || newest === undefined) {
    if (error === undefined) return null;
    return (
      <>
        <Title>Proxy config</Title>
        <Note kind="failed">{messageOf(error)}</Note>
      </>
    );
  }
  if (changing !== undefined) {
    const { before, back } = changing;
    return (
      <>
        <div className="head">
          <Title>{back === undefined ? `Change ${before.name}` : `Go back to version ${back.version}`}</Title>
          <button type="button" className="flat" onClick={close}>
            Close
          </button>
        </div>
        {newest.version > before.version && (
          <Note kind="refused">
            Somebody saved version {newest.version} while this was open, so it cannot be saved any more. Close it and
            change that version.
          </Note>
        )}
        <ProxyConfigEditor
          place={place}
          before={before}
          back={back}
          save={async (content) => {
            got([await changeProxyConfig(organization, id, { ...content, version: before.version }), ...versions]);
            close();
          }}
        />
      </>
    );
  }
  return (
    <>
      <div className="head">
        <Title>{newest.name}</Title>
        {place.isAdmin && (
          <div className="acts">
            <button
              type="button"
              onClick={() => {
                setCloning(true);
              }}
            >
              Clone
            </button>
            <button
              type="button"
              onClick={() => {
                setChanging({ before: newest });
              }}
            >
              Change
            </button>
          </div>
        )}
      </div>
      {cloning && (
        <Clone
          place={place}
          of={newest}
          close={() => {
            setCloning(false);
          }}
        />
      )}
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      <dl>
        <div>
          <dt>For proxies with</dt>
          <dd>
            <TagList tags={newest.tags} none="Any tags" />
          </dd>
        </div>
        <div>
          <dt>Version</dt>
          <dd>{`${newest.version}, saved ${new Date(newest.savedAt).toLocaleString()}`}</dd>
        </div>
      </dl>
      <Rollout place={place} config={newest} />
      <h2>What a call goes through</h2>
      <Pipeline place={place} config={newest} />
      <Certificates place={place} config={newest} />
      <details className="as-file">
        <summary>As the config file</summary>
        <ConfigFile config={newest} />
      </details>
      <p className="soft">
        Each proxy also gets the <Link to={place.of('apis')}>apis</Link> of its integrations, and answers health checks
        on port 8081.
      </p>
      <h2>Versions</h2>
      <Table of="editions" names={{ Version: '', Saved: '', Changes: '' }}>
        {versions.map((version, at) => (
          <Version
            key={version.version}
            version={version}
            older={versions[at + 1]}
            goBack={
              place.isAdmin && at > 0
                ? () => {
                    setChanging({ before: newest, back: version });
                  }
                : undefined
            }
          />
        ))}
      </Table>
      {place.isAdmin && (
        <div>
          <Confirm
            label="Delete"
            question={`Delete “${newest.name}”?`}
            yes="Delete the proxy config"
            run={async () => {
              await deleteProxyConfig(organization, id);
              go(place.of('proxy-configs'));
            }}
          >
            All its versions go. A proxy that runs it gets another proxy config that is for it, or keeps what it has.
          </Confirm>
        </div>
      )}
    </>
  );
}

// Rollout counts how far the newest version reached the proxies it is for. There can
// be thousands, so it is counts, never a list (Q6).
function Rollout({ place, config }: { place: Place; config: ProxyConfig }): JSX.Element | null {
  const organization = place.organization.id;
  const {
    answer: counted,
    error,
    again,
  } = useAsked(
    useCallback(async () => {
      const rollout = await getProxyConfigRollout(organization, config.id);
      return { rollout, at: new Date().toLocaleTimeString() };
    }, [organization, config.id]),
    10,
  );
  if (counted === undefined) return error === undefined ? null : <Note kind="failed">{messageOf(error)}</Note>;
  const { rollout: answer, at } = counted;
  const failed = answer.failed.reduce((sum, { proxies }) => sum + proxies, 0);
  const counts = [
    { label: `On version ${answer.version}`, count: answer.onVersion, kind: 'applied' },
    { label: 'Taking it now', count: answer.taking, kind: 'sent' },
    { label: 'Not connected', count: answer.notConnected, kind: 'away' },
    { label: 'Could not use it', count: failed, kind: 'failed' },
  ] as const;
  return (
    <section className="rollout" aria-label="Proxies using it">
      <div className="head">
        <h2>Proxies using it</h2>
        <button type="button" className="flat" aria-label="Count again" onClick={again}>
          <Icon of="again" />
        </button>
        <small className="soft">{at === '' ? '' : `Counted at ${at}`}</small>
      </div>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {failed > 0 && (
        <Note kind="failed">
          {`${proxiesIn(failed)} could not use version ${answer.version}, for ${answer.failed.length === 1 ? '1 reason' : `${answer.failed.length} reasons`}.`}
        </Note>
      )}
      <ul className="counts">
        {counts.map(({ label, count, kind }) => (
          <li key={label} className={count > 0 ? kind : 'none'}>
            <b>{count.toLocaleString()}</b>
            <span>{label}</span>
          </li>
        ))}
      </ul>
      {answer.failed.length > 0 && (
        <ul className="lines" aria-label="Why they could not use it">
          {answer.failed.map(({ problem, proxies }) => (
            <li key={problem}>
              <b>{proxiesIn(proxies)}</b>: <span className="said">{problem}</span>
            </li>
          ))}
        </ul>
      )}
      {answer.failed.length > 0 && (
        <p className="soft">
          Each goes on with what it ran before. They are among those to look at on the page{' '}
          <Link to={place.of('proxies')}>Proxies</Link>.
        </p>
      )}
      <p className="soft">
        {answer.programs.length === 0
          ? 'No proxy has it yet.'
          : `They run ${answer.programs.map(({ version, proxies }) => `${version === '' ? 'a version they did not say' : version} (${proxies.toLocaleString()})`).join(', ')}. Sent ${new Date(answer.savedAt).toLocaleString()}.`}
      </p>
    </section>
  );
}

const proxiesIn = (count: number): string => (count === 1 ? '1 proxy' : `${count.toLocaleString()} proxies`);

// stages are the parts of a proxy config in the order a call goes through them,
// each with the sections of the config file it is made of.
const stages = [
  { title: '1. Ingresses', sections: ['listeners'], none: 'No listener' },
  { title: '2. Checks', sections: [], none: 'Set for you' },
  { title: '3. Processing and signing', sections: ['records', 'ledger', 'specChecks'], none: 'As the proxy does it' },
  { title: '4. Records go to', sections: ['collectors', 'exporters', 'telemetry'], none: 'Nowhere' },
] as const;

// Pipeline shows the stages side by side, and the settings of the one picked under them.
function Pipeline({ place, config }: { place: Place; config: ProxyConfig }): JSX.Element {
  const [open, setOpen] = useState<number>();
  const places = [...placesOf(config)];
  const summaries = [
    Object.keys(config.listeners).join(', '),
    'Spec of each api',
    labelsOf(config),
    [
      ...(config.collectors ?? []).map(({ name }) => name),
      ...config.exporters.map((_, at) => `collector ${at + 1} written here`),
    ].join(', '),
  ];
  const chosen = open === undefined ? undefined : stages[open];
  return (
    <>
      <ol className="lane">
        {stages.map((stage, at) => (
          <li key={stage.title}>
            <button
              type="button"
              className="stage"
              aria-expanded={open === at}
              onClick={() => {
                setOpen(open === at ? undefined : at);
              }}
            >
              <b>{stage.title}</b>
              <span className="soft">{summaries[at] === '' ? stage.none : summaries[at]}</span>
            </button>
          </li>
        ))}
      </ol>
      {chosen !== undefined && (
        <div className="panel" ref={focusHere} tabIndex={-1} aria-label={chosen.title}>
          {chosen.sections.length === 0 ? (
            <p>
              Each call is checked against the spec of its api. A proxy gets the <Link to={place.of('apis')}>apis</Link>{' '}
              of its integrations, so nothing is set here.
            </p>
          ) : (
            <Table of="said-settings" names={{ Setting: '', Value: '' }}>
              {places
                .filter(([at]) =>
                  chosen.sections.some(
                    (section) => at === section || at.startsWith(`${section}.`) || at.startsWith(`${section}[`),
                  ),
                )
                .map(([at, value]) => (
                  <li key={at} className="row">
                    <b>{at}</b>
                    <span className="value">{value}</span>
                  </li>
                ))}
              {!places.some(([at]) => chosen.sections.some((section) => at.startsWith(section))) && (
                <li className="none">{chosen.none}.</li>
              )}
            </Table>
          )}
        </div>
      )}
    </>
  );
}

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

// labelsOf names the labels the config puts on every record.
function labelsOf(config: ProxyConfig): string {
  const steps = Array.isArray(config.records?.['transform']) ? (config.records['transform'] as unknown[]) : [];
  const labels = steps.flatMap((step: unknown) => {
    const written = isObject(step) ? step['labels'] : undefined;
    return isObject(written) ? Object.entries(written).map(([label, value]) => `${label}=${String(value)}`) : [];
  });
  return labels.length === 0 ? '' : `Labels ${labels.join(', ')}`;
}

// Certificates are shared by the stages: the listeners read calls with them, and the
// ledger signs under one.
function Certificates({ place, config }: { place: Place; config: ProxyConfig }): JSX.Element | null {
  const shared = config.certificates ?? [];
  const written = Object.keys(config.certs ?? {});
  if (shared.length === 0 && written.length === 0) return null;
  const usedBy = (id: string): string => {
    const where = Object.entries(config.listeners)
      .filter(([, listener]) => JSON.stringify(listener).includes(`"${id}"`))
      .map(([name]) => `listener ${name}`);
    if (JSON.stringify(config.ledger ?? {}).includes(`"${id}"`)) where.push('signing');
    return where.length === 0 ? 'Not used' : `Used by ${where.join(', ')}`;
  };
  return (
    <section aria-label="Certificates">
      <h2>Certificates</h2>
      <ul className="parts">
        {shared.map(({ id, name, settings }) => (
          <li key={id} className="part">
            <div>
              <b>{name}</b>
              <span className="soft">{`${settings.cert}. ${usedBy(id)}.`}</span>
            </div>
          </li>
        ))}
        {written.map((name) => (
          <li key={name} className="part">
            <div>
              <b>{name}</b>
              <span className="soft">{`Written in this config. ${usedBy(name)}.`}</span>
            </div>
          </li>
        ))}
      </ul>
      <p className="soft">
        Change them on the page <Link to={place.of('collectors')}>Collectors and certificates</Link>.
      </p>
    </section>
  );
}

// tieWith is the other proxy config that a proxy could match as well as one with these
// tags, as the control plane refuses to save two such.
function tieWith(tags: Tags, configs: readonly ProxyConfig[]): ProxyConfig | undefined {
  return configs.find(
    (other) =>
      Object.keys(other.tags).length === Object.keys(tags).length &&
      Object.entries(other.tags).every(([name, value]) => !(name in tags) || tags[name] === value),
  );
}

// Clone makes another proxy config with the same settings, for other proxies: its tags
// have to differ, so that no proxy could fit both with as many (Q6).
function Clone({ place, of, close }: { place: Place; of: ProxyConfig; close: () => void }): JSX.Element {
  const organization = place.organization.id;
  const [name, setName] = useState(`${of.name} copy`);
  const [tags, setTags] = useState(() => linesOf(of.tags));
  const { answer: configs = [] } = useAsked(
    useCallback(() => listProxyConfigs(organization), [organization]),
    30,
  );
  const { busy, error, run } = useAction();
  const wrongTags = repeated(tags);
  const tie = wrongTags === '' ? tieWith(tagsIn(tags), configs) : undefined;
  return (
    <form
      className="card"
      aria-label="Clone"
      ref={focusHere}
      tabIndex={-1}
      onSubmit={(event) => {
        event.preventDefault();
        run(async () => {
          const { id } = await createProxyConfig(organization, {
            ...contentOf(of),
            name: name.trim(),
            tags: tagsIn(tags),
          });
          go(place.of(`proxy-configs/${id}`));
        });
      }}
    >
      <h2>Clone {of.name}</h2>
      {error !== undefined && <Problems error={error} />}
      <Field
        label="Name"
        value={name}
        maxLength={100}
        required
        onChange={(event) => {
          setName(event.target.value);
        }}
      />
      <TagFields
        legend="Which proxies get it?"
        hint="Give it other tags than the original, so that no proxy could fit both."
        wrong={wrongTags}
        lines={tags}
        setLines={setTags}
      />
      {tie !== undefined && (
        <Note kind="refused">
          {`A proxy could fit “${tie.name}” too, which has as many tags. Change a tag, or add one.`}
        </Note>
      )}
      <div className="acts end">
        <button type="button" className="flat" onClick={close}>
          Cancel
        </button>
        <button type="submit" className="go" disabled={busy || tie !== undefined || wrongTags !== ''}>
          Clone
        </button>
      </div>
    </form>
  );
}

interface VersionProps {
  version: ProxyConfig;
  // older is the version before, none for the first one, or when it is not in the list.
  older: ProxyConfig | undefined;
  goBack: (() => void) | undefined;
}

function Version({ version, older, goBack }: VersionProps): JSX.Element {
  const [open, setOpen] = useState(false);
  const differences = older === undefined ? [] : differencesOf(older, version);
  const isFirst = version.version === 1;
  const count = differences.length === 1 ? '1 setting' : `${differences.length} settings`;
  return (
    <li>
      <button
        type="button"
        className="row"
        aria-expanded={open}
        onClick={() => {
          setOpen(!open);
        }}
      >
        <b>{version.version}</b>
        <span>{new Date(version.savedAt).toLocaleString()}</span>
        <span className="soft">{isFirst ? 'The first one' : older !== undefined && count}</span>
        <Icon of="down" />
      </button>
      {open && (
        <div className="more">
          <Differences of={differencesOf(older, version)} />
          {goBack !== undefined && (
            <div>
              <button type="button" onClick={goBack}>
                Go back to version {version.version}
              </button>
            </div>
          )}
        </div>
      )}
    </li>
  );
}
