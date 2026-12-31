// Adding an API key: say what it may do, and then copy it, as it is shown once.
import { useState } from 'react';
import type { JSX } from 'react';
import { Refused, createApiKey, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAction } from './asking.ts';
import { callCommand } from './command.ts';
import { Copied, Field, Note, Table, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { Capability, CreatedApiKey } from './read.ts';

const verbs = ['Read', 'Write', 'Delete'] as const;

// things are what a key may be for, by the first word of their capabilities,
// each with a capability for each verb there is, and the path a program reads
// them at with a GET, if it does.
const things: readonly { name: string; thing: string; can: readonly Capability[]; readAt?: string }[] = [
  {
    name: 'Integrations',
    thing: 'integrations',
    readAt: 'integrations',
    can: ['integrations:read', 'integrations:write', 'integrations:delete'],
  },
  { name: 'Apis', thing: 'apis', can: ['apis:read', 'apis:write', 'apis:delete'], readAt: 'apis' },
  { name: 'Specs', thing: 'specs', can: ['specs:read', 'specs:write'], readAt: 'specs' },
  { name: 'Proxies', thing: 'proxies', can: ['proxies:read'], readAt: 'proxies' },
  {
    name: 'Proxy configs',
    thing: 'proxy-configs',
    readAt: 'proxy-configs',
    can: ['proxy-configs:read', 'proxy-configs:write', 'proxy-configs:delete'],
  },
  {
    name: 'OTel storages',
    thing: 'OTel storages',
    readAt: 'otel-storages',
    can: ['otel-storages:read', 'otel-storages:write', 'otel-storages:delete'],
  },
  {
    name: 'Certificates',
    thing: 'certificates',
    readAt: 'certificates',
    can: ['certificates:read', 'certificates:write', 'certificates:delete'],
  },
  { name: 'Metrics', thing: 'metrics', can: ['metrics:read'] },
];

export function AddApiKey({ place }: { place: Place }): JSX.Element {
  const [made, setMade] = useState<CreatedApiKey>();
  return (
    <>
      <div className="head">
        <Title>Add an API key</Title>
        <Link to={place.of('api-keys')} className="button flat">
          Close
        </Link>
      </div>
      <div className="card">
        {made === undefined ? <Choose place={place} made={setMade} /> : <Made place={place} made={made} />}
      </div>
    </>
  );
}

// endOf is the last second of a day where the user is, as they count on that day.
const endOf = (day: string): string | undefined => (day === '' ? undefined : new Date(`${day}T23:59:59`).toISOString());

function Choose({ place, made }: { place: Place; made: (key: CreatedApiKey) => void }): JSX.Element {
  const [name, setName] = useState('');
  const [chosen, setChosen] = useState<readonly Capability[]>([]);
  const [day, setDay] = useState('');
  const { busy, error, run } = useAction();
  const refused = error instanceof Refused ? error : undefined;
  const wrongName = refused?.status === 409 ? messageOf(refused) : (refused?.of('body.name') ?? '');
  const wrongDay = refused?.of('body.endsAt') ?? '';
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        run(async () => {
          made(await createApiKey(place.organization.id, name, chosen, endOf(day)));
        });
      }}
    >
      <Field
        label="Name"
        hint="Such as the program that calls with it."
        wrong={wrongName}
        value={name}
        maxLength={100}
        required
        onChange={(event) => {
          setName(event.target.value);
        }}
      />
      <fieldset>
        <legend>What may it do?</legend>
        <Table of="capabilities" names={{ 'In this organization': '', Read: '', Write: '', Delete: '' }}>
          {things.map((thing) => (
            <li key={thing.thing}>
              <div className="row">
                <b>{thing.name}</b>
                {verbs.map((verb, at) => {
                  const capability = thing.can[at];
                  if (capability === undefined) return <span key={verb} />;
                  return (
                    <label key={verb}>
                      <input
                        type="checkbox"
                        aria-label={`${verb} ${thing.thing}`}
                        checked={chosen.includes(capability)}
                        onChange={(event) => {
                          setChosen(
                            event.target.checked
                              ? [...chosen, capability]
                              : chosen.filter((other) => other !== capability),
                          );
                        }}
                      />
                    </label>
                  );
                })}
              </div>
            </li>
          ))}
        </Table>
        <small className="soft">
          None includes another: a program that writes and reads needs both. No key can see or change users, proxy
          tokens or API keys.
        </small>
      </fieldset>
      <Field
        label="Last day it works"
        hint="Leave it empty for a key that works until you delete it."
        wrong={wrongDay}
        type="date"
        // The API has no year of five digits, not even where it is a day later.
        max="9998-12-31"
        value={day}
        onChange={(event) => {
          setDay(event.target.value);
        }}
      />
      {error !== undefined && wrongName === '' && wrongDay === '' && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts end">
        <button type="submit" className="go" disabled={busy || chosen.length === 0}>
          Make the API key
        </button>
      </div>
    </form>
  );
}

function Made({ place, made }: { place: Place; made: CreatedApiKey }): JSX.Element {
  const address = `${window.location.origin}/api/v1`;
  const readable = things.find(
    ({ readAt, can: [read] }) => readAt !== undefined && read !== undefined && made.apiKey.capabilities.includes(read),
  );
  return (
    <>
      <Note kind="refused">
        <b>Copy the key now.</b> It is shown only this once. If you lose it, make another.
      </Note>
      <h2>Save this key in a file named “api-key”</h2>
      <Copied label="the key" text={made.key} />
      <h2>Your program calls addresses that begin with this one</h2>
      <Copied label="the address" text={`${address}/`} />
      <small className="soft">
        It sends the key in a header: <code>Authorization: Bearer</code> and the key.
      </small>
      {readable !== undefined && (
        <>
          <h2>Try it beside that file</h2>
          <Copied label="the command" text={callCommand(`${address}/${readable.readAt ?? ''}`)} />
        </>
      )}
      <div className="acts end">
        <Link to={place.of('api-keys')} className="button go">
          I saved it
        </Link>
      </div>
    </>
  );
}
