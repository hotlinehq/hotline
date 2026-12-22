import { useCallback } from 'react';
import type { JSX } from 'react';
import { deleteProxyToken, listProxies, listProxyTokens, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { Note, Table, TagList, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { ProxyToken } from './read.ts';

export function Tokens({ place }: { place: Place }): JSX.Element {
  const { organization } = place;
  const {
    answer: tokens,
    error,
    again,
  } = useAsked(
    useCallback(() => listProxyTokens(organization.id), [organization.id]),
    30,
  );
  const { answer: proxies } = useAsked(
    useCallback(() => listProxies(organization.id), [organization.id]),
    30,
  );
  return (
    <>
      <div className="head">
        <Title>Proxy tokens</Title>
        {place.isAdmin && (
          <Link to={place.of('proxies/add')} className="button go">
            Add a proxy
          </Link>
        )}
      </div>
      <p className="soft">Proxies connect with a token. Many proxies may share one, such as all copies of a service.</p>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {tokens !== undefined && (
        <Table of="tokens" names={{ Name: '', 'Tags it asks for': 'below', Made: 'below', Connected: 'below' }}>
          {tokens.map((token) => (
            <Token
              key={token.id}
              token={token}
              used={proxies?.filter((proxy) => proxy.connected && proxy.proxyTokenId === token.id).length}
              place={place}
              deleted={again}
            />
          ))}
          {tokens.length === 0 && <li className="none">No tokens yet. Adding a proxy makes one.</li>}
        </Table>
      )}
    </>
  );
}

interface TokenProps {
  token: ProxyToken;
  used: number | undefined;
  place: Place;
  deleted: () => void;
}

function Token({ token, used, place, deleted }: TokenProps): JSX.Element {
  return (
    <li>
      <div className="row">
        <b>{token.name}</b>
        <span className="below">
          <TagList tags={token.tags} none="Any tags" />
        </span>
        <span className="below" data-name="Made">
          {new Date(token.createdAt).toLocaleDateString(undefined, { dateStyle: 'medium' })}
        </span>
        <span className="below" data-name="Connected">
          {used}
        </span>
        {place.isAdmin && (
          <Confirm
            label="Delete"
            about={token.name}
            question={`Delete “${token.name}”?`}
            yes="Delete the token"
            run={async () => {
              await deleteProxyToken(place.organization.id, token.id);
              deleted();
            }}
          >
            Its proxies lose the connection within 10 seconds. They keep running on their last config, and cannot
            connect again with this token.
          </Confirm>
        )}
      </div>
    </li>
  );
}
