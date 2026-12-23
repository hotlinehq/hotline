// The page of one proxy config: what it says, what proxies did with it, and its versions.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import {
  changeProxyConfig,
  deleteProxyConfig,
  isRefused,
  listProxies,
  listProxyConfigVersions,
  messageOf,
} from './api.ts';
import { Link, go } from './address.tsx';
import { useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { NoPage } from './nopage.tsx';
import { Icon, Note, StateOf, Table, TagList, Title, focusTitle } from './parts.tsx';
import type { Place } from './place.ts';
import { Differences, ProxyConfigEditor } from './proxyconfigform.tsx';
import type { Proxy, ProxyConfig } from './read.ts';
import { differencesOf, placesOf } from './settings.ts';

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
          <button
            type="button"
            onClick={() => {
              setChanging({ before: newest });
            }}
          >
            Change
          </button>
        )}
      </div>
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
      <ProxiesWith place={place} config={newest} />
      <h2>Settings</h2>
      <Table of="said-settings" names={{ Setting: '', Value: '' }}>
        {[...placesOf(newest)]
          .filter(([at]) => at !== 'name' && !at.startsWith('tags.'))
          .map(([at, value]) => (
            <li key={at} className="row">
              <b>{at}</b>
              <span className="value">{value}</span>
            </li>
          ))}
      </Table>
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

// An organization may have 10,000 proxies, too many for one page.
const atOnce = 100;

// order puts those that failed first, and then those that have not answered.
const order = ['failed', 'sent', 'applied'];

function ProxiesWith({ place, config }: { place: Place; config: ProxyConfig }): JSX.Element | null {
  const organization = place.organization.id;
  const { answer: proxies, error } = useAsked(
    useCallback(() => listProxies(organization), [organization]),
    5,
  );
  if (proxies === undefined) return error === undefined ? null : <Note kind="failed">{messageOf(error)}</Note>;
  const its = proxies
    .filter(({ connected, proxyConfigId }: Proxy) => connected && proxyConfigId === config.id)
    .toSorted((a, b) => order.indexOf(a.state) - order.indexOf(b.state));
  return (
    <>
      <h2>Connected proxies it is for</h2>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      <Table of="followers" names={{ Tags: '', ID: 'wide', Version: '', State: '' }}>
        {its.slice(0, atOnce).map((proxy) => (
          <li key={proxy.id} className="row">
            <TagList tags={proxy.tags} none="No tags" />
            <code className="soft wide">{proxy.id.slice(-12)}</code>
            <span>{proxy.proxyConfigVersion}</span>
            <StateOf proxy={proxy} />
            {proxy.problem !== '' && (
              <Note kind="failed">
                <p className="said">{proxy.problem}</p>
                <p>It goes on with what it ran before.</p>
              </Note>
            )}
          </li>
        ))}
        {its.length === 0 && <li className="none">None now.</li>}
      </Table>
      {its.length > atOnce && (
        <small className="soft">
          The first {atOnce} of {its.length.toLocaleString()}. All are on the page{' '}
          <Link to={place.of('proxies')}>Proxies</Link>.
        </small>
      )}
    </>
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
