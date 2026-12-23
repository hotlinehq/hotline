// The form of an api of a vendor. A new one and one that changes both use it.
import { useCallback, useId, useState } from 'react';
import type { JSX } from 'react';
import { Refused, createApi, listSpecs, messageOf } from './api.ts';
import { Link, go } from './address.tsx';
import { oldForm, useAction, useAsked, useIsOld } from './asking.ts';
import { Field, Note, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { NewApi } from './read.ts';

export function AddApi({ place }: { place: Place }): JSX.Element {
  return (
    <>
      <div className="head">
        <Title>Add an api</Title>
        <Link to={place.of('apis')} className="button flat">
          Close
        </Link>
      </div>
      <div className="card">
        <ApiForm
          place={place}
          label="Add the api"
          save={async (api) => {
            const { id } = await createApi(place.organization.id, api);
            go(place.of(`apis/${id}`));
          }}
        />
      </div>
    </>
  );
}

const nameRule = 'Lower-case letters, digits, dots, dashes and underscores.';

interface ApiFormProps {
  place: Place;
  // before is what the form starts with, empty for a new api.
  before?: NewApi;
  label: string;
  save: (api: NewApi) => Promise<void>;
}

// sentOf is the part of an api that the form changes.
const sentOf = ({ name, hosts, specId }: NewApi): string => JSON.stringify([name, hosts, specId]);

const nothing: NewApi = { name: '', hosts: [], specId: '' };

export function ApiForm({ place, before = nothing, label, save }: ApiFormProps): JSX.Element {
  const { answer: specs, error: noSpecs } = useAsked(
    useCallback(() => listSpecs(place.organization.id), [place.organization.id]),
    30,
  );
  const isOld = useIsOld(sentOf(before));
  const [name, setName] = useState(before.name);
  const [hosts, setHosts] = useState(before.hosts.join('\n'));
  const [spec, setSpec] = useState(before.specId);
  const { busy, error, run } = useAction();
  const hostsId = useId();

  if (specs?.length === 0) {
    return (
      <>
        <p>An api needs a spec first: the file that describes what the vendor’s API can do.</p>
        <div className="acts start">
          <Link to={place.of('specs/add')} className="button go">
            Add a spec
          </Link>
        </div>
      </>
    );
  }
  const refused = error instanceof Refused ? error : undefined;
  const wrongName =
    refused === undefined || refused.of('body.name') === '' ? '' : `Begin with a letter or a digit. ${nameRule}`;
  const wrongHosts = refused?.of('body.hosts') ?? '';
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        const names = hosts.split(/[\s,]+/).filter((host) => host !== '');
        run(() => save({ name, hosts: names, specId: spec }));
      }}
    >
      <Field
        label="Name"
        hint={`Such as adyen-checkout. ${nameRule}`}
        wrong={wrongName}
        value={name}
        maxLength={100}
        autoCapitalize="none"
        spellCheck={false}
        required
        onChange={(event) => {
          setName(event.target.value);
        }}
      />
      <div className="field">
        <label htmlFor={hostsId}>Host names</label>
        <textarea
          id={hostsId}
          rows={3}
          autoCapitalize="none"
          spellCheck={false}
          required
          placeholder="checkout-live.adyenpayments.com"
          aria-invalid={wrongHosts !== ''}
          aria-describedby={`${hostsId}-more`}
          value={hosts}
          onChange={(event) => {
            setHosts(event.target.value);
          }}
        />
        <small id={`${hostsId}-more`} aria-live="polite" className={wrongHosts === '' ? 'soft' : 'wrong'}>
          {wrongHosts === '' ? 'One on each line, without https:// and without a port.' : wrongHosts}
        </small>
      </div>
      {noSpecs !== undefined && <Note kind="failed">{messageOf(noSpecs)}</Note>}
      <label className="field">
        Spec
        <select
          value={spec}
          required
          onChange={(event) => {
            setSpec(event.target.value);
          }}
        >
          <option value="">Choose one</option>
          {specs?.map((each) => (
            <option key={each.specId} value={each.specId}>
              {each.specName}
            </option>
          ))}
        </select>
      </label>
      {isOld && <Note kind="info">{oldForm}</Note>}
      {error !== undefined && wrongName === '' && wrongHosts === '' && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts end">
        <button type="submit" className="go" disabled={busy}>
          {label}
        </button>
      </div>
    </form>
  );
}
