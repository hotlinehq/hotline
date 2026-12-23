// The first page: the customers of the organization, each with the apis of
// vendors it uses.
import { useCallback, useEffect, useState } from 'react';
import type { JSX } from 'react';
import { listApis, listIntegrations, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAsked } from './asking.ts';
import { Note, Table, TagList, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { Api } from './read.ts';

// atOnce is how many more to show each time, and most is what the control
// plane gives in one answer. There may be hundreds of thousands: those are for
// the search.
const atOnce = 100;
const most = 1000;

// useSettled is a value once it stays the same for a moment, so that not every
// letter of a search is a call.
function useSettled(value: string): string {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = window.setTimeout(() => {
      setSettled(value);
    }, 250);
    return () => {
      window.clearTimeout(timer);
    };
  }, [value]);
  return settled;
}

export function Integrations({ place }: { place: Place }): JSX.Element {
  const { organization } = place;
  const [find, setFind] = useState('');
  const [picked, setApi] = useState('');
  const [limit, setLimit] = useState(atOnce);
  const search = useSettled(find.trim());
  const { answer: apis, error: noApis } = useAsked(
    useCallback(() => listApis(organization.id), [organization.id]),
    30,
  );
  // An api that is gone in the meantime is not picked any more.
  const api = apis === undefined || apis.some((each) => each.id === picked) ? picked : '';
  const { answer: page, error } = useAsked(
    useCallback(
      () => listIntegrations(organization.id, { search, apiId: api, limit }),
      [organization.id, search, api, limit],
    ),
    30,
  );
  const isSearch = search !== '' || api !== '';
  return (
    <>
      <div className="head">
        <Title>Integrations</Title>
        {place.isAdmin && (
          <Link to={place.of('integrations/add')} className="button go">
            Add an integration
          </Link>
        )}
      </div>
      <p className="soft">
        An integration is one of your customers with the vendors’ apis it uses. A proxy asks about one the first time an
        app sends its ID.
      </p>
      <div className="search">
        <label className="field">
          Find by name or ID
          <input
            type="search"
            value={find}
            maxLength={100}
            onChange={(event) => {
              setFind(event.target.value);
              setLimit(atOnce);
            }}
          />
        </label>
        <label className="field">
          Api
          <select
            value={api}
            onChange={(event) => {
              setApi(event.target.value);
              setLimit(atOnce);
            }}
          >
            <option value="">All</option>
            {apis?.map((each) => (
              <option key={each.id} value={each.id}>
                {each.name}
              </option>
            ))}
          </select>
        </label>
      </div>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {error === undefined && noApis !== undefined && <Note kind="failed">{messageOf(noApis)}</Note>}
      {page !== undefined && (
        <Table of="integrations" names={{ Name: '', Apis: '', Tags: 'below', 'Integration ID': 'wide' }}>
          {page.integrations.map((each) => (
            <li key={each.id}>
              <Link to={place.of(`integrations/${each.id}`)} className="row">
                <b>{each.name}</b>
                <span>{namesOf(each.apiIds, apis)}</span>
                <span className="below">
                  <TagList tags={each.tags} none="Any proxy" />
                </span>
                <code className="soft wide">{each.id}</code>
              </Link>
            </li>
          ))}
          {page.integrations.length === 0 && (
            <li className="none">{isSearch ? 'No integration fits.' : 'No integrations yet.'}</li>
          )}
        </Table>
      )}
      {page?.next !== undefined && limit < most && (
        <div>
          <button
            type="button"
            onClick={() => {
              setLimit(limit + atOnce);
            }}
          >
            Show more
          </button>
        </div>
      )}
      {page?.next !== undefined && limit >= most && (
        <p className="soft">These are the first {most.toLocaleString()}. Search to find others.</p>
      )}
    </>
  );
}

// namesOf are the names of apis, in order.
function namesOf(ids: readonly string[], apis: readonly Api[] | undefined): string {
  if (apis === undefined) return '';
  return apis
    .filter((api) => ids.includes(api.id))
    .map((api) => api.name)
    .join(', ');
}
