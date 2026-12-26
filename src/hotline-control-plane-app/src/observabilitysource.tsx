import { useCallback, useEffect, useRef, useState } from 'react';
import type { JSX } from 'react';
import {
  Refused,
  getObservabilitySource,
  isRefused,
  lookUpGrafanaCloudStack,
  messageOf,
  saveObservabilitySource,
} from './api.ts';
import { useAction, useAsked } from './asking.ts';
import { Copied, Field, Note, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { NewObservabilitySource, ObservabilitySource, ObservabilitySourcePart, StackSource } from './read.ts';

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
// its charts. An admin sets it up from a stack of Grafana Cloud, or by hand.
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
          <SetUp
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

interface SetUpProps {
  place: Place;
  before: ObservabilitySource | undefined;
  saved: () => void;
}

const noPart: ObservabilitySourcePart = { address: '', user: '' };

// SetUp starts from a tile (Q74): Grafana Cloud fills in the form from a
// stack's name and a token, and by hand starts from the source before. Either
// way the admin sees every address before it is tested and saved.
function SetUp({ place, before, saved }: SetUpProps): JSX.Element {
  const [isByHand, setIsByHand] = useState(before !== undefined);
  const [stack, setStack] = useState('');
  const [source, setSource] = useState<NewObservabilitySource>({
    pushAddress: before?.pushAddress ?? '',
    metrics: before?.metrics ?? noPart,
    logs: before?.logs ?? noPart,
    traces: before?.traces ?? noPart,
    token: '',
  });
  return (
    <>
      <fieldset>
        <legend>How do you set it up?</legend>
        <label className="choice">
          <input
            type="radio"
            name="way"
            checked={!isByHand}
            onChange={() => {
              setIsByHand(false);
            }}
          />
          <span>
            From Grafana Cloud
            <br />
            <small className="soft">Hotline fills in every address from the name of your stack</small>
          </span>
        </label>
        <label className="choice">
          <input
            type="radio"
            name="way"
            checked={isByHand}
            onChange={() => {
              setIsByHand(true);
            }}
          />
          <span>
            By hand
            <br />
            <small className="soft">For a backend of your own, such as Prometheus or Mimir, Loki and Tempo</small>
          </span>
        </label>
      </fieldset>
      {isByHand ? (
        <Form place={place} source={source} setSource={setSource} saved={saved} />
      ) : (
        <GrafanaCloudForm
          place={place}
          stack={stack}
          setStack={setStack}
          token={source.token}
          setToken={(token) => {
            setSource({ ...source, token });
          }}
          filled={(found, token) => {
            setSource({ ...found, token });
            setIsByHand(true);
          }}
        />
      )}
    </>
  );
}

interface GrafanaCloudFormProps {
  place: Place;
  stack: string;
  setStack: (stack: string) => void;
  token: string;
  setToken: (token: string) => void;
  // filled takes the source found and the token that found it.
  filled: (source: StackSource, token: string) => void;
}

// GrafanaCloudForm asks Grafana Cloud for the source of a stack. The token
// needs the scope stacks:read for that, and the scopes to read metrics, logs
// and traces to be saved with the source, so it is the source's token.
function GrafanaCloudForm({ place, stack, setStack, token, setToken, filled }: GrafanaCloudFormProps): JSX.Element {
  const { busy, error, run } = useAction();
  const wrong = (field: string): string => (error instanceof Refused ? error.of(`body.${field}`) : '');
  const isWrongShown = wrong('stack') !== '' || wrong('token') !== '';
  const isOpen = useRef(true);
  useEffect(() => {
    isOpen.current = true;
    return () => {
      isOpen.current = false;
    };
  }, []);
  return (
    <form
      className="card"
      onSubmit={(event) => {
        event.preventDefault();
        run(async () => {
          const found = await lookUpGrafanaCloudStack(place.organization.id, stack, token);
          // An answer that comes after the admin went to the other tile would
          // replace what they typed there.
          if (isOpen.current) filled(found, token);
        });
      }}
    >
      <h2>From Grafana Cloud</h2>
      <p className="soft">
        Hotline asks Grafana Cloud where the stack&apos;s metrics, logs and traces are. You see them all before you
        save.
      </p>
      <Field
        label="Stack"
        hint="The part of its address before .grafana.net, such as acme for acme.grafana.net."
        wrong={wrong('stack')}
        value={stack}
        maxLength={63}
        autoComplete="off"
        required
        disabled={busy}
        onChange={(event) => {
          setStack(event.target.value.trim());
        }}
      />
      <Field
        label="Grafana Cloud token"
        hint="A token of an access policy that may read stacks, metrics, logs and traces (stacks:read, metrics:read, logs:read, traces:read). Hotline keeps it with the source."
        wrong={wrong('token')}
        type="password"
        value={token}
        maxLength={10_000}
        autoComplete="off"
        required
        disabled={busy}
        onChange={(event) => {
          setToken(event.target.value.trim());
        }}
      />
      {error !== undefined && !isWrongShown && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts end">
        <button type="submit" className="go" disabled={busy}>
          Fill in from Grafana Cloud
        </button>
      </div>
    </form>
  );
}

interface FormProps {
  place: Place;
  source: NewObservabilitySource;
  setSource: (source: NewObservabilitySource) => void;
  saved: () => void;
}

function Form({ place, source, setSource, saved }: FormProps): JSX.Element {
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
      <h2>Where each part is</h2>
      <p className="soft">Hotline asks each part a small question before it saves them.</p>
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
