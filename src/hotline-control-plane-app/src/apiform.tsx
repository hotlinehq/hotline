// The form of an api of a vendor. A new one and one that changes both use it.
import { useCallback, useId, useState } from 'react';
import type { JSX } from 'react';
import { Refused, createApi, listSpecVersions, listSpecs, messageOf } from './api.ts';
import { Link, go } from './address.tsx';
import { oldForm, useAction, useAsked, useIsOld } from './asking.ts';
import { Field, Note, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { Api, NewApi } from './read.ts';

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

type BeforeApi = Pick<Api, 'name' | 'hosts' | 'specId' | 'specVersionId'>;

interface ApiFormProps {
  place: Place;
  // before is what the form starts with, empty for a new api.
  before?: BeforeApi;
  label: string;
  save: (api: NewApi) => Promise<void>;
}

// sentOf is the part of an api that the form changes.
const sentOf = ({ name, hosts, specVersionId }: NewApi): string => JSON.stringify([name, hosts, specVersionId]);

const nothing: BeforeApi = { name: '', hosts: [], specId: '', specVersionId: '' };

export function ApiForm({ place, before = nothing, label, save }: ApiFormProps): JSX.Element {
  const { answer: specs, error: noSpecs } = useAsked(
    useCallback(() => listSpecs(place.organization.id), [place.organization.id]),
    30,
  );
  const isOld = useIsOld(sentOf(before));
  const [name, setName] = useState(before.name);
  const [hosts, setHosts] = useState(before.hosts.join('\n'));
  const [spec, setSpec] = useState(before.specId);
  const { answer: versions, error: noVersions } = useAsked(
    useCallback(
      async () => (spec === '' ? [] : await listSpecVersions(place.organization.id, spec)),
      [place.organization.id, spec],
    ),
    30,
  );
  // The answer may still be about the spec chosen before.
  const ready = versions?.filter((each) => each.specId === spec && each.state === 'ready');
  // Without a choice it is the newest version.
  const [chosen, setChosen] = useState(before.specVersionId);
  const version = ready?.find((each) => each.id === chosen) ?? ready?.[0];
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
        if (version !== undefined) run(() => save({ name, hosts: names, specVersionId: version.id }));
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
      {(noSpecs ?? noVersions) !== undefined && <Note kind="failed">{messageOf(noSpecs ?? noVersions)}</Note>}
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
      <label className="field">
        Version
        <select
          value={version?.id ?? ''}
          required
          onChange={(event) => {
            setChosen(event.target.value);
          }}
        >
          {version === undefined && <option value="">None is ready</option>}
          {ready?.map((each) => (
            <option key={each.id} value={each.id}>
              {`${each.number}, of ${new Date(each.createdAt).toLocaleDateString()}`}
            </option>
          ))}
        </select>
        <small className="soft">Proxies check calls with this version until another one is chosen here.</small>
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
