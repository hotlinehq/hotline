// The form of an integration. A new one and one that changes both use it.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { Refused, createIntegration, isRefused, listApis, messageOf } from './api.ts';
import { Link, go } from './address.tsx';
import { oldForm, useAction, useAsked, useIsOld } from './asking.ts';
import { Field, Note, Table, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { NewIntegration } from './read.ts';
import { TagFields, linesOf, repeated, tagsIn } from './tagfields.tsx';

export function AddIntegration({ place }: { place: Place }): JSX.Element {
  return (
    <>
      <div className="head">
        <Title>Add an integration</Title>
        <Link to={place.of('integrations')} className="button flat">
          Close
        </Link>
      </div>
      <div className="card">
        <IntegrationForm
          place={place}
          label="Add the integration"
          save={async (integration) => {
            const { id } = await createIntegration(place.organization.id, integration);
            go(place.of(`integrations/${id}`));
          }}
        />
      </div>
    </>
  );
}

interface IntegrationFormProps {
  place: Place;
  // before is what the form starts with, empty for a new integration.
  before?: NewIntegration;
  label: string;
  save: (integration: NewIntegration) => Promise<void>;
}

// sentOf is the part of an integration that the form changes.
const sentOf = ({ name, apiIds, tags }: NewIntegration): string => JSON.stringify([name, apiIds, tags]);

const nothing: NewIntegration = { name: '', apiIds: [] };

export function IntegrationForm({ place, before = nothing, label, save }: IntegrationFormProps): JSX.Element {
  const { answer: apis, error: noApis } = useAsked(
    useCallback(() => listApis(place.organization.id), [place.organization.id]),
    30,
  );
  const isOld = useIsOld(sentOf(before));
  const [name, setName] = useState(before.name);
  const [picked, setPicked] = useState<readonly string[]>(before.apiIds);
  // One that is gone in the meantime has no box any more to take it out.
  const chosen = apis === undefined ? picked : picked.filter((id) => apis.some((api) => api.id === id));
  const [lines, setLines] = useState(() => linesOf(before.tags ?? {}));
  const { busy, error, run } = useAction();

  const refused = error instanceof Refused ? error : undefined;
  const wrongName = isRefused(error, 409) ? messageOf(error) : (refused?.of('body.name') ?? '');
  const wrongApis = refused?.of('body.apiIds') ?? '';
  const twice = repeated(lines);
  const wrongTags = twice === '' ? (refused?.of('body.tags') ?? '') : twice;
  if (apis?.length === 0) {
    return (
      <>
        <p>An integration needs an api first: the host names of a vendor, and its spec.</p>
        <div className="acts start">
          <Link to={place.of('apis/add')} className="button go">
            Add an api
          </Link>
        </div>
      </>
    );
  }
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        run(() => save({ name, apiIds: [...chosen], tags: tagsIn(lines) }));
      }}
    >
      <Field
        label="Name"
        hint="For you to read, such as the customer and the vendor: Local Hobby Inc, Adyen."
        wrong={wrongName}
        value={name}
        maxLength={100}
        required
        onChange={(event) => {
          setName(event.target.value);
        }}
      />
      {noApis !== undefined && <Note kind="failed">{messageOf(noApis)}</Note>}
      <fieldset>
        <legend>Which apis does it use?</legend>
        <Table of="picks" names={{ '': '', Name: '', Hosts: '' }}>
          {apis?.map((api) => (
            <li key={api.id}>
              <label className="row pick">
                <input
                  type="checkbox"
                  checked={chosen.includes(api.id)}
                  onChange={(event) => {
                    setPicked(event.target.checked ? [...chosen, api.id] : chosen.filter((id) => id !== api.id));
                  }}
                />
                <b>{api.name}</b>
                <span>{api.hosts.join(', ')}</span>
              </label>
            </li>
          ))}
        </Table>
        {wrongApis !== '' && (
          <small className="wrong" role="alert">
            {wrongApis}
          </small>
        )}
      </fieldset>
      <TagFields
        legend="Which proxies know it?"
        hint="Only proxies that have all these tags. With none, every proxy of the organization."
        wrong={wrongTags}
        lines={lines}
        setLines={setLines}
      />
      {isOld && <Note kind="info">{oldForm}</Note>}
      {error !== undefined && wrongName === '' && wrongApis === '' && wrongTags === '' && (
        <Note kind="failed">{messageOf(error)}</Note>
      )}
      <div className="acts end">
        <button type="submit" className="go" disabled={busy || twice !== '' || chosen.length === 0}>
          {label}
        </button>
      </div>
    </form>
  );
}
