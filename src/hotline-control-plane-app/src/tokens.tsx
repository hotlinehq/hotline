import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { deleteProxyToken, listProxies, listProxyTokens, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { Note, TagList, focusHere, Title } from './parts.tsx';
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
        <ul className="list">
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
        </ul>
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
  const [asking, setAsking] = useState<boolean>();
  const { busy, error, run } = useAction();
  return (
    <li>
      <div className="row two">
        <div>
          <b>{token.name}</b>
          <br />
          <small className="soft">
            Made {new Date(token.createdAt).toLocaleDateString(undefined, { dateStyle: 'medium' })}
            {used !== undefined && `, ${used} connected`}
          </small>
        </div>
        {place.isAdmin && asking !== true && (
          <button
            type="button"
            className="flat bad"
            ref={asking === false ? focusHere : undefined}
            aria-label={`Delete ${token.name}`}
            onClick={() => {
              setAsking(true);
            }}
          >
            Delete
          </button>
        )}
        <TagList tags={token.tags} none="Any tags" />
      </div>
      {asking === true && (
        <div className="more">
          <Note kind="failed">
            <b>Delete “{token.name}”?</b>
            <p>
              Its proxies lose the connection within 10 seconds. They keep running on their last config, and cannot
              connect again with this token.
            </p>
            {error !== undefined && <p>{messageOf(error)}</p>}
            <div className="acts start">
              <button
                type="button"
                className="bad"
                disabled={busy}
                onClick={() => {
                  run(async () => {
                    await deleteProxyToken(place.organization.id, token.id);
                    deleted();
                  });
                }}
              >
                Delete the token
              </button>
              <button
                type="button"
                ref={focusHere}
                onClick={() => {
                  setAsking(false);
                }}
              >
                Keep it
              </button>
            </div>
          </Note>
        </div>
      )}
    </li>
  );
}
