import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { Refused, getObservabilitySource, isRefused, messageOf, saveObservabilitySource } from './api.ts';
import { useAction, useAsked } from './asking.ts';
import { Copied, Field, Note, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { NewObservabilitySource, ObservabilitySource, ObservabilitySourcePart } from './read.ts';

type PartName = 'metrics' | 'logs' | 'traces';

// parts are what a source holds, each read back by the control plane as the
// backend says.
const parts: readonly { name: PartName; title: string; backend: string; example: string }[] = [
  { name: 'metrics', title: 'Metrics', backend: 'Prometheus or Mimir', example: 'https://prometheus.acme.example' },
  { name: 'logs', title: 'Logs', backend: 'Loki', example: 'https://loki.acme.example' },
  { name: 'traces', title: 'Traces', backend: 'Tempo', example: 'https://tempo.acme.example' },
];

// ObservabilitySourcePage is where the organization's proxies send their
// records, traces and metrics, and where the control plane reads them back for
// its charts. An admin sets it up by hand.
export function ObservabilitySourcePage({ place }: { place: Place }): JSX.Element {
  const { organization } = place;
  const {
    answer: source,
    error,
    again,
  } = useAsked(
    useCallback(() => getObservabilitySource(organization.id), [organization.id]),
    30,
  );
  const [isOpen, setIsOpen] = useState(false);
  const isNone = isRefused(error, 404);
  return (
    <>
      <Title>Observability source</Title>
      <p className="soft">
        Where the proxies of {organization.name} send their records, traces and metrics, and where Hotline reads them
        back to show how much each proxy does.
      </p>
      {error !== undefined && !isNone && <Note kind="failed">{messageOf(error)}</Note>}
      {isNone && (
        <div className="card">
          <h2>No observability source yet</h2>
          <p className="soft">{place.isAdmin ? 'Set one up below.' : 'An admin of the organization can set one up.'}</p>
        </div>
      )}
      {source !== undefined && !isNone && <Current source={source} />}
      {place.isAdmin &&
        (isOpen || isNone ? (
          <Form
            place={place}
            before={source?.inMemory === false && !isNone ? source : undefined}
            saved={() => {
              setIsOpen(false);
              again();
            }}
          />
        ) : (
          source !== undefined && (
            <div className="acts start">
              <button
                type="button"
                onClick={() => {
                  setIsOpen(true);
                }}
              >
                {source.inMemory ? 'Set up your own' : 'Change it'}
              </button>
            </div>
          )
        ))}
    </>
  );
}

function Current({ source }: { source: ObservabilitySource }): JSX.Element {
  if (source.inMemory)
    return (
      <div className="card">
        <h2>Kept in memory</h2>
        <p>
          This Hotline keeps what proxies send in memory, for a demo or tests only. It is gone when Hotline stops. The
          proxies send to this address:
        </p>
        <Copied label="the push address" text={source.pushAddress} />
      </div>
    );
  return (
    <div className="card">
      <h2>Your proxies send here</h2>
      <Copied label="the push address" text={source.pushAddress} />
      <dl>
        {parts.map(({ name, title }) => (
          <div key={name}>
            <dt>{title}</dt>
            <dd>
              <PartOf part={source[name]} />
            </dd>
          </div>
        ))}
        {source.savedAt !== undefined && (
          <div>
            <dt>Saved</dt>
            <dd>{new Date(source.savedAt).toLocaleString()}</dd>
          </div>
        )}
      </dl>
    </div>
  );
}

function PartOf({ part }: { part: ObservabilitySourcePart }): JSX.Element {
  return (
    <>
      <code>{part.address}</code>
      <br />
      <small className="soft">{part.user === '' ? 'With the token alone' : `As user ${part.user}`}</small>
    </>
  );
}

interface FormProps {
  place: Place;
  before: ObservabilitySource | undefined;
  saved: () => void;
}

const noPart: ObservabilitySourcePart = { address: '', user: '' };

function Form({ place, before, saved }: FormProps): JSX.Element {
  const [source, setSource] = useState<NewObservabilitySource>({
    pushAddress: before?.pushAddress ?? '',
    metrics: before?.metrics ?? noPart,
    logs: before?.logs ?? noPart,
    traces: before?.traces ?? noPart,
    token: '',
  });
  const { busy, error, run } = useAction();
  const wrong = (field: string): string => (error instanceof Refused ? error.of(`body.${field}`) : '');
  const fields = ['pushAddress', 'token', ...parts.flatMap(({ name }) => [`${name}.address`, `${name}.user`])];
  const isShown = fields.some((field) => wrong(field) !== '');
  const setPart = (name: PartName, changed: Partial<ObservabilitySourcePart>): void => {
    setSource({ ...source, [name]: { ...source[name], ...changed } });
  };
  return (
    <form
      className="card"
      onSubmit={(event) => {
        event.preventDefault();
        run(async () => {
          await saveObservabilitySource(place.organization.id, source);
          saved();
        });
      }}
    >
      <h2>Set it up by hand</h2>
      <p className="soft">
        For a backend of your own, such as Prometheus or Mimir, Loki and Tempo. Hotline asks each part a small question
        before it saves them.
      </p>
      <Field
        label="Push address"
        hint="Where the proxies' OTLP exporter sends records, traces and metrics."
        wrong={wrong('pushAddress')}
        type="url"
        value={source.pushAddress}
        maxLength={500}
        required
        onChange={(event) => {
          setSource({ ...source, pushAddress: event.target.value.trim() });
        }}
      />
      {parts.map(({ name, title, backend, example }) => (
        <fieldset key={name} className="part">
          <legend>{title}</legend>
          <Field
            label={`${title} address`}
            hint={`Where Hotline reads them, as ${backend} answers, such as ${example}`}
            wrong={wrong(`${name}.address`)}
            type="url"
            value={source[name].address}
            maxLength={500}
            required
            onChange={(event) => {
              setPart(name, { address: event.target.value.trim() });
            }}
          />
          <Field
            label={`${title} user`}
            hint="Leave it empty to log in with the token alone."
            wrong={wrong(`${name}.user`)}
            value={source[name].user}
            maxLength={100}
            autoComplete="off"
            onChange={(event) => {
              setPart(name, { user: event.target.value.trim() });
            }}
          />
        </fieldset>
      ))}
      <Field
        label="Token"
        hint="Hotline reads all three with it. It is kept encrypted, and never shown again."
        wrong={wrong('token')}
        type="password"
        value={source.token}
        maxLength={10_000}
        autoComplete="off"
        required
        onChange={(event) => {
          setSource({ ...source, token: event.target.value.trim() });
        }}
      />
      {error !== undefined && !isShown && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts end">
        <button type="submit" className="go" disabled={busy}>
          Test and save
        </button>
      </div>
    </form>
  );
}
