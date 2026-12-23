import { useCallback } from 'react';
import type { JSX } from 'react';
import { deleteApiKey, listApiKeys, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { Note, Table, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { ApiKey } from './read.ts';

export function ApiKeys({ place }: { place: Place }): JSX.Element {
  const { organization } = place;
  const {
    answer: keys,
    error,
    again,
  } = useAsked(
    useCallback(() => listApiKeys(organization.id), [organization.id]),
    30,
  );
  return (
    <>
      <div className="head">
        <Title>API keys</Title>
        {place.isAdmin && (
          <Link to={place.of('api-keys/add')} className="button go">
            Add an API key
          </Link>
        )}
      </div>
      <p className="soft">
        Your programs call Hotline’s API with a key, such as to add an integration for a new customer.
      </p>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {keys !== undefined && (
        <Table
          of="keys"
          names={{ Name: '', 'What it may do': 'below', Ends: 'below', 'Last used': 'below', Made: 'below' }}
        >
          {keys.map((key) => (
            <Key key={key.id} apiKey={key} place={place} deleted={again} />
          ))}
          {keys.length === 0 && <li className="none">No API keys yet.</li>}
        </Table>
      )}
    </>
  );
}

const minute = (at: string): string =>
  new Date(at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });

const day = (at: string): string => new Date(at).toLocaleDateString(undefined, { dateStyle: 'medium' });

function ends(key: ApiKey): string {
  if (key.endsAt === undefined) return 'Never';
  return Date.parse(key.endsAt) <= Date.now() ? `Ended ${day(key.endsAt)}` : day(key.endsAt);
}

function Key({ apiKey, place, deleted }: { apiKey: ApiKey; place: Place; deleted: () => void }): JSX.Element {
  return (
    <li>
      <div className="row">
        <b>{apiKey.name}</b>
        <span className="below tags">
          {apiKey.capabilities.map((capability) => (
            <span key={capability} className="tag">
              {capability}
            </span>
          ))}
        </span>
        <span className="below" data-name="Ends">
          {ends(apiKey)}
        </span>
        <span className="below" data-name="Last used">
          {apiKey.lastUsedAt === undefined ? 'Never' : minute(apiKey.lastUsedAt)}
        </span>
        <span className="below" data-name="Made">
          {day(apiKey.createdAt)}
        </span>
        {place.isAdmin && (
          <Confirm
            label="Delete"
            about={apiKey.name}
            question={`Delete “${apiKey.name}”?`}
            yes="Delete the API key"
            run={async () => {
              await deleteApiKey(place.organization.id, apiKey.id);
              deleted();
            }}
          >
            Programs that call with it are refused at once. What they made stays.
          </Confirm>
        )}
      </div>
    </li>
  );
}
