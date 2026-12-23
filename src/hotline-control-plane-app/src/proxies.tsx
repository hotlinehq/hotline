import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { listProxies, listProxyConfigs, listProxyTokens, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAsked } from './asking.ts';
import type { Place } from './place.ts';
import { Icon, Note, StateOf, Table, TagList, Title, inOrder } from './parts.tsx';
import type { Proxy, ProxyConfig, ProxyToken } from './read.ts';

const views = [
  { name: 'All', has: () => true },
  { name: 'Need attention', has: needsAttention },
  { name: 'Connected', has: (proxy: Proxy) => proxy.connected },
  { name: 'Not connected', has: (proxy: Proxy) => !proxy.connected },
] as const;

function needsAttention(proxy: Proxy): boolean {
  return proxy.connected && ['failed', 'refused', 'orphaned'].includes(proxy.state);
}

// urgency puts those that need somebody first, and those that are gone last.
function urgency(proxy: Proxy): number {
  if (needsAttention(proxy)) return 0;
  return proxy.connected ? 1 : 2;
}

function fits(proxy: Proxy, words: string[]): boolean {
  const said = [proxy.id, ...inOrder(proxy.tags)].join(' ').toLowerCase();
  return words.every((word) => said.includes(word));
}

// An organization may have 10,000 proxies, too many for one page.
const atOnce = 100;

export function Proxies({ place }: { place: Place }): JSX.Element {
  const { organization } = place;
  const { answer: proxies, error } = useAsked(
    useCallback(() => listProxies(organization.id), [organization.id]),
    5,
  );
  const { answer: tokens } = useAsked(
    useCallback(() => listProxyTokens(organization.id), [organization.id]),
    5,
  );
  const { answer: configs } = useAsked(
    useCallback(() => listProxyConfigs(organization.id), [organization.id]),
    30,
  );
  const [view, setView] = useState<(typeof views)[number]>(views[0]);
  const [find, setFind] = useState('');
  const [most, setMost] = useState(atOnce);
  const [open, setOpen] = useState('');

  const words = find.toLowerCase().split(/\s+/);
  const found = (proxies ?? [])
    .filter((proxy) => view.has(proxy) && fits(proxy, words))
    .toSorted((a, b) => urgency(a) - urgency(b));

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
      {proxies !== undefined && proxies.length === 0 && (
        <div className="card">
          <h2>No proxies yet</h2>
          <p className="soft">
            {place.isAdmin ? 'Add the first one: it takes three steps.' : 'An admin of the organization can add one.'}
          </p>
        </div>
      )}
      {proxies !== undefined && proxies.length > 0 && (
        <>
          <fieldset className="tally" aria-label="Which proxies to show">
            {views.map((each) => {
              const count = proxies.filter((proxy) => each.has(proxy)).length;
              return (
                <button
                  key={each.name}
                  type="button"
                  aria-pressed={view === each}
                  className={each.has === needsAttention && count > 0 ? 'bad' : ''}
                  onClick={() => {
                    setView(each);
                    setMost(atOnce);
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
              placeholder="env=prod"
              value={find}
              onChange={(event) => {
                setFind(event.target.value);
                setMost(atOnce);
              }}
            />
          </label>
          <Table of="proxies" names={{ Tags: '', ID: 'wide', State: '' }}>
            {found.slice(0, most).map((proxy) => (
              <Row
                key={proxy.id}
                proxy={proxy}
                token={tokens?.find((token) => token.id === proxy.proxyTokenId)}
                tokenName={tokenName(proxy, tokens)}
                config={<ConfigOf place={place} proxy={proxy} configs={configs} />}
                isOpen={open === proxy.id}
                turn={() => {
                  setOpen(open === proxy.id ? '' : proxy.id);
                }}
              />
            ))}
            {found.length === 0 && <li className="none">No proxy fits.</li>}
          </Table>
          {found.length > most && (
            <button
              type="button"
              onClick={() => {
                setMost(most + atOnce);
              }}
            >
              Show more of the {found.length} proxies
            </button>
          )}
        </>
      )}
    </>
  );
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
  proxy: Proxy;
  token: ProxyToken | undefined;
  tokenName: string;
  config: JSX.Element;
  isOpen: boolean;
  turn: () => void;
}

function Row({ proxy, token, tokenName: name, config, isOpen, turn }: RowProps): JSX.Element {
  return (
    <li>
      <button type="button" className="row" aria-expanded={isOpen} onClick={turn}>
        <TagList tags={proxy.tags} none="No tags" />
        <code className="soft wide">{proxy.id.slice(-12)}</code>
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
              <dd>{proxy.version === '' ? 'Not said' : proxy.version}</dd>
            </div>
            <div>
              <dt>Last seen</dt>
              <dd>{proxy.connected ? 'Now' : new Date(proxy.lastSeenAt).toLocaleString()}</dd>
            </div>
          </dl>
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
