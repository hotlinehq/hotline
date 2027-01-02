import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { listProxies, listProxyConfigs, listProxyTokens, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAsked } from './asking.ts';
import type { Place } from './place.ts';
import { Health } from './health.tsx';
import { Rate, useRates } from './rates.tsx';
import { Icon, Note, StateOf, Table, TagList, Title } from './parts.tsx';
import type { Proxy, ProxyConfig, ProxyPage, ProxyToken, ProxyView } from './read.ts';

interface View {
  name: string;
  view: ProxyView | '';
}

const all: View = { name: 'All', view: '' };

const views: View[] = [
  all,
  { name: 'Need attention', view: 'attention' },
  { name: 'Connected', view: 'connected' },
  { name: 'Not connected', view: 'notConnected' },
];

function countOf(counts: ProxyPage['counts'], { view }: View): number {
  return counts[view === '' ? 'all' : view];
}

// An organization may have 10,000 proxies, too many for one page: the control
// plane gives them a page at a time.
const pageSize = 50;

export function Proxies({ place }: { place: Place }): JSX.Element {
  const { organization } = place;
  const [view, setView] = useState(all);
  const [find, setFind] = useState('');
  // before holds the after of each page before this one, to go back to.
  const [before, setBefore] = useState<string[]>([]);
  const after = before.at(-1) ?? '';
  // asked tells the questions apart, so that an answer to another one is not
  // shown.
  const asked = JSON.stringify([view.view, find, after]);
  const { answer, error } = useAsked(
    useCallback(
      async () => ({
        asked,
        page: await listProxies(organization.id, { view: view.view, search: find, after, limit: pageSize }),
      }),
      [organization.id, view, find, after, asked],
    ),
    5,
  );
  // The counts of any answer are shown, but not the proxies of an answer to
  // another view, search or page: its next would skip proxies of this one.
  const counts = answer?.page.counts;
  const page = answer?.asked === asked ? answer.page : undefined;
  const { answer: tokens } = useAsked(
    useCallback(() => listProxyTokens(organization.id), [organization.id]),
    5,
  );
  const { answer: configs } = useAsked(
    useCallback(() => listProxyConfigs(organization.id), [organization.id]),
    30,
  );
  const [open, setOpen] = useState('');
  const rates = useRates(
    organization.id,
    (page?.proxies ?? []).flatMap(({ serviceInstanceId }) => (serviceInstanceId === '' ? [] : [serviceInstanceId])),
  );

  return (
    <>
      <div className="head">
        <Title>Proxies</Title>
        {place.isAdmin && (
          <Link to={place.of('proxies/add')} className="button go">
            Add a proxy
          </Link>
        )}
      </div>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {counts !== undefined && counts.all === 0 && (
        <div className="card">
          <h2>No proxies yet</h2>
          <p className="soft">
            {place.isAdmin ? 'Add the first one: it takes three steps.' : 'An admin of the organization can add one.'}
          </p>
        </div>
      )}
      {counts !== undefined && counts.all > 0 && (
        <>
          <fieldset className="tally" aria-label="Which proxies to show">
            {views.map((each) => {
              const count = countOf(counts, each);
              return (
                <button
                  key={each.name}
                  type="button"
                  aria-pressed={view === each}
                  className={each.view === 'attention' && count > 0 ? 'bad' : ''}
                  onClick={() => {
                    setView(each);
                    setBefore([]);
                  }}
                >
                  <strong>{count}</strong>
                  <span>{each.name}</span>
                </button>
              );
            })}
          </fieldset>
          <label className="field">
            Find by tag or ID
            <input
              type="search"
              maxLength={200}
              placeholder="env=prod"
              value={find}
              onChange={(event) => {
                setFind(event.target.value);
                setBefore([]);
              }}
            />
          </label>
          {page !== undefined && (
            <>
              {rates !== undefined && rates.why !== '' && <Note kind="failed">{rates.why}</Note>}
              <Table
                of="proxies"
                names={{ Tags: '', ID: 'wide', Version: 'wide', 'Requests a second': 'below', State: '' }}
              >
                {page.proxies.map((proxy) => (
                  <Row
                    key={proxy.id}
                    organization={organization.id}
                    proxy={proxy}
                    token={tokens?.find((token) => token.id === proxy.proxyTokenId)}
                    tokenName={tokenName(proxy, tokens)}
                    config={<ConfigOf place={place} proxy={proxy} configs={configs} />}
                    rate={<Rate id={proxy.serviceInstanceId} rates={rates} />}
                    isOpen={open === proxy.id}
                    turn={() => {
                      setOpen(open === proxy.id ? '' : proxy.id);
                    }}
                  />
                ))}
                {page.proxies.length === 0 && <li className="none">No proxy fits.</li>}
              </Table>
              {(before.length > 0 || page.next !== undefined) && (
                <fieldset className="pages" aria-label="Pages of proxies">
                  <button
                    type="button"
                    disabled={before.length === 0}
                    onClick={() => {
                      setBefore(before.slice(0, -1));
                    }}
                  >
                    Previous
                  </button>
                  <button
                    type="button"
                    disabled={page.next === undefined}
                    onClick={() => {
                      if (page.next !== undefined) setBefore([...before, page.next]);
                    }}
                  >
                    Next
                  </button>
                </fieldset>
              )}
            </>
          )}
        </>
      )}
    </>
  );
}

function versionOf(proxy: Proxy): string {
  return proxy.version === '' ? 'Not said' : proxy.version;
}

function tokenName(proxy: Proxy, tokens: ProxyToken[] | undefined): string {
  if (tokens === undefined) return 'Not known';
  return tokens.find((token) => token.id === proxy.proxyTokenId)?.name ?? 'Deleted';
}

function ConfigOf(props: { place: Place; proxy: Proxy; configs: ProxyConfig[] | undefined }): JSX.Element {
  const { place, proxy, configs } = props;
  if (proxy.proxyConfigId === undefined) return <>{proxy.state === 'orphaned' ? 'Deleted' : 'None'}</>;
  if (configs === undefined) return <>Not known</>;
  const version = `version ${proxy.proxyConfigVersion}`;
  const config = configs.find(({ id }) => id === proxy.proxyConfigId);
  if (config === undefined) return <>{`Deleted, ${version}`}</>;
  return <Link to={place.of(`proxy-configs/${config.id}`)}>{`${config.name}, ${version}`}</Link>;
}

interface RowProps {
  organization: string;
  proxy: Proxy;
  token: ProxyToken | undefined;
  tokenName: string;
  config: JSX.Element;
  rate: JSX.Element;
  isOpen: boolean;
  turn: () => void;
}

function Row({ organization, proxy, token, tokenName: name, config, rate, isOpen, turn }: RowProps): JSX.Element {
  return (
    <li>
      <button type="button" className="row" aria-expanded={isOpen} onClick={turn}>
        <TagList tags={proxy.tags} none="No tags" />
        <code className="soft wide">{proxy.id.slice(-12)}</code>
        <span className="soft wide">{versionOf(proxy)}</span>
        {rate}
        <StateOf proxy={proxy} />
        <Icon of="down" />
      </button>
      {isOpen && (
        <div className="more">
          <Explained proxy={proxy} token={token} />
          <dl>
            <div>
              <dt>ID</dt>
              <dd>
                <code>{proxy.id}</code>
              </dd>
            </div>
            <div>
              <dt>Token</dt>
              <dd>{name}</dd>
            </div>
            <div>
              <dt>Proxy config</dt>
              <dd>{config}</dd>
            </div>
            <div>
              <dt>Version</dt>
              <dd>{versionOf(proxy)}</dd>
            </div>
            <div>
              <dt>Built with</dt>
              <dd>{proxy.runtime === '' ? 'Not said' : proxy.runtime}</dd>
            </div>
            <div>
              <dt>In its telemetry</dt>
              <dd>
                {proxy.serviceInstanceId === '' ? (
                  'Not said'
                ) : (
                  <code>{`service.instance.id=${proxy.serviceInstanceId}`}</code>
                )}
              </dd>
            </div>
            <div>
              <dt>Last seen</dt>
              <dd>{proxy.connected ? 'Now' : new Date(proxy.lastSeenAt).toLocaleString()}</dd>
            </div>
          </dl>
          <Health organization={organization} proxy={proxy} />
        </div>
      )}
    </li>
  );
}

// Explained says what a proxy's state means, and what to do when it is bad.
export function Explained({ proxy, token }: { proxy: Proxy; token: ProxyToken | undefined }): JSX.Element {
  if (!proxy.connected) {
    return (
      <p className="soft">
        It stopped, or lost the connection. While it runs it keeps its last config. It leaves this list after 7 days.
      </p>
    );
  }
  switch (proxy.state) {
    case 'sent':
      return <p className="soft">It was sent its config and has not answered yet.</p>;
    case 'applied':
      return <p className="soft">It runs its proxy config.</p>;
    case 'orphaned':
      return (
        <Note kind="refused">
          <b>No proxy config is for its tags any more</b>
          <p>It goes on with the last one it took, and gets no changes. Make a proxy config for its tags.</p>
        </Note>
      );
    case 'idle':
      return <p className="soft">It is connected and takes no calls yet, as no proxy config is for its tags.</p>;
    case 'failed':
      return (
        <Note kind="failed">
          <b>It did not take its config</b>
          <p className="said">{proxy.problem}</p>
          <p>It goes on with what it ran before.</p>
          {/:8081\b.*in use/.test(proxy.problem) && (
            <p>
              A proxy answers health checks on port 8081, so two of them cannot run on one machine. Stop what uses the
              port, then start this proxy again.
            </p>
          )}
        </Note>
      );
    case 'refused':
      return (
        <Note kind="refused">
          <b>Its tags are not those its token asks for</b>
          <p className="said">{proxy.problem}</p>
          <p>Start it with the tags of the token, or with another token.</p>
          {token !== undefined && <TagList tags={token.tags} none="The token asks for no tags" />}
        </Note>
      );
  }
}
