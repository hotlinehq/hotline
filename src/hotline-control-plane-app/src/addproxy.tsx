// Adding a proxy in three steps: choose a token, start the proxy with it, and
// see it connect.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { Refused, createProxyToken, getOpampServer, listProxies, listProxyTokens, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { keepServerAddress, serverAddress, startCommand } from './command.ts';
import { Copied, Field, Icon, Note, Table, TagList, Title, focusHere } from './parts.tsx';
import type { Place } from './place.ts';
import { Explained } from './proxies.tsx';
import type { ProxyToken } from './read.ts';
import { TagFields, linesOf, repeated, tagsIn } from './tagfields.tsx';

interface Chosen {
  token: ProxyToken;
  // secret is what the proxy connects with. The control plane shows it only
  // when it makes the token, so there is none for an older token.
  secret: string | undefined;
  // server is where proxies connect, empty when the control plane was not told.
  server: string;
  // before are the proxies that were there before this one started.
  before: ReadonlySet<string>;
}

type Step = { name: 'choose' } | { name: 'start'; chosen: Chosen } | { name: 'connect'; chosen: Chosen };

const steps = [
  { name: 'choose', title: 'Choose a token' },
  { name: 'start', title: 'Start the proxy' },
  { name: 'connect', title: 'See it connect' },
] as const;

export function AddProxy({ place }: { place: Place }): JSX.Element {
  const [step, setStep] = useState<Step>({ name: 'choose' });
  const at = steps.findIndex((each) => each.name === step.name);
  return (
    <>
      <div className="head">
        <Title>Add a proxy</Title>
        <Link to={place.of('proxies')} className="button flat">
          Close
        </Link>
      </div>
      <ol className="steps">
        {steps.map((each, n) => (
          <li key={each.name} className={n <= at ? 'reached' : ''} aria-current={n === at ? 'step' : undefined}>
            {each.title}
          </li>
        ))}
      </ol>
      <div key={step.name} className="card" tabIndex={-1} ref={focusHere}>
        {step.name === 'choose' && (
          <Choose
            place={place}
            chose={(chosen) => {
              setStep({ name: 'start', chosen });
            }}
          />
        )}
        {step.name === 'start' && (
          <Start
            chosen={step.chosen}
            started={() => {
              setStep({ name: 'connect', chosen: step.chosen });
            }}
          />
        )}
        {step.name === 'connect' && (
          <Connect
            place={place}
            chosen={step.chosen}
            back={() => {
              setStep({ name: 'start', chosen: step.chosen });
            }}
            another={() => {
              setStep({ name: 'choose' });
            }}
          />
        )}
      </div>
    </>
  );
}

function Choose({ place, chose }: { place: Place; chose: (chosen: Chosen) => void }): JSX.Element {
  const { organization } = place;
  const { answer: tokens, error: noTokens } = useAsked(
    useCallback(() => listProxyTokens(organization.id), [organization.id]),
    30,
  );
  const [isNew, setIsNew] = useState(true);
  const [use, setUse] = useState<ProxyToken>();
  const [name, setName] = useState('');
  const [tags, setTags] = useState(() => linesOf({}));
  const { busy, error, run } = useAction();

  const next = async (): Promise<void> => {
    const [{ url: server }, there] = await Promise.all([getOpampServer(), listProxies(organization.id)]);
    const before = new Set(there.map((proxy) => proxy.id));
    if (!isNew) {
      // The form asks for one.
      if (use === undefined) return;
      chose({ token: use, secret: undefined, server, before });
      return;
    }
    const made = await createProxyToken(organization.id, name, tagsIn(tags));
    chose({ token: made.proxyToken, secret: made.token, server, before });
  };
  const refused = error instanceof Refused ? error : undefined;
  const wrongName = refused?.status === 409 ? messageOf(refused) : (refused?.of('body.name') ?? '');
  const twice = repeated(tags);
  const wrongTags = twice === '' ? (refused?.of('body.tags') ?? '') : twice;

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        run(next);
      }}
    >
      {noTokens !== undefined && <Note kind="failed">{messageOf(noTokens)}</Note>}
      {/* Without a token there is nothing to choose: the first proxy gets a new one. */}
      {tokens !== undefined && tokens.length > 0 && (
        <fieldset>
          <legend>Which token does it connect with?</legend>
          <label className="choice">
            <input
              type="radio"
              name="kind"
              checked={isNew}
              onChange={() => {
                setIsNew(true);
              }}
            />
            <span>
              Make a new token
              <br />
              <small className="soft">For another service or team</small>
            </span>
          </label>
          <label className="choice">
            <input
              type="radio"
              name="kind"
              checked={!isNew}
              onChange={() => {
                setIsNew(false);
              }}
            />
            <span>
              Use a token you have
              <br />
              <small className="soft">
                For one more proxy of the same kind. You need the text you saved when it was made.
              </small>
            </span>
          </label>
        </fieldset>
      )}
      {!isNew && (
        <fieldset>
          <legend>Your tokens</legend>
          <Table of="picks" names={{ '': '', Name: '', 'Tags it asks for': '' }}>
            {tokens?.map((token) => (
              <li key={token.id}>
                <label className="row pick">
                  <input
                    type="radio"
                    name="token"
                    required
                    checked={use?.id === token.id}
                    onChange={() => {
                      setUse(token);
                    }}
                  />
                  <b>{token.name}</b>
                  <TagList tags={token.tags} none="Any tags" />
                </label>
              </li>
            ))}
          </Table>
        </fieldset>
      )}
      {isNew && (
        <>
          <Field
            label="Name of the token"
            hint="Such as the service or the team its proxies are for."
            wrong={wrongName}
            value={name}
            maxLength={100}
            required
            onChange={(event) => {
              setName(event.target.value);
            }}
          />
          <TagFields
            legend="Tags its proxies must have"
            hint="Tags, such as env and prod, will decide which config a proxy gets. With none, any proxy may use the token."
            wrong={wrongTags}
            lines={tags}
            setLines={setTags}
          />
        </>
      )}
      {error !== undefined && wrongName === '' && wrongTags === '' && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts end">
        <button type="submit" className="go" disabled={busy || (isNew && twice !== '')}>
          {isNew ? 'Make the token' : 'Next'}
        </button>
      </div>
    </form>
  );
}

function Start({ chosen, started }: { chosen: Chosen; started: () => void }): JSX.Element {
  const asks = chosen.server === '';
  const [server, setServer] = useState(asks ? serverAddress : chosen.server);
  return (
    <>
      {chosen.secret === undefined ? (
        <p>
          Put the text of the token “{chosen.token.name}” in a file named <code>token</code>.
        </p>
      ) : (
        <>
          <Note kind="refused">
            <b>Copy the token now.</b> It is shown only this once. If you lose it, make another.
          </Note>
          <h2>Save this token in a file named “token”</h2>
          <Copied label="the token" text={chosen.secret} />
        </>
      )}
      {asks && (
        <Field
          label="Where proxies connect"
          hint="This is a guess. Whoever runs the control plane can set it for everybody with --opamp-url."
          value={server}
          onChange={(event) => {
            setServer(event.target.value);
          }}
        />
      )}
      <h2>Start the proxy beside that file</h2>
      <Copied label="the command" text={startCommand(server.trim(), chosen.token.tags)} />
      <small className="soft">
        It may have more tags: add <code>--opamp-tag name=value</code> for each.
      </small>
      <div className="acts end">
        <button
          type="button"
          className="go"
          onClick={() => {
            if (asks) keepServerAddress(server.trim());
            started();
          }}
        >
          I started it
        </button>
      </div>
    </>
  );
}

interface ConnectProps {
  place: Place;
  chosen: Chosen;
  back: () => void;
  another: () => void;
}

function Connect({ place, chosen, back, another }: ConnectProps): JSX.Element {
  const { organization } = place;
  const { answer: proxies, error } = useAsked(
    useCallback(() => listProxies(organization.id), [organization.id]),
    2,
  );
  const proxy = proxies?.findLast((each) => each.proxyTokenId === chosen.token.id && !chosen.before.has(each.id));
  if (proxy === undefined || (proxy.connected && proxy.state === 'sent')) {
    return (
      <>
        <div aria-live="polite" className="wait">
          <Icon of="waiting" className="turn" />
          <h2>{proxy === undefined ? 'Waiting for your proxy' : 'It is connected, and gets its config'}</h2>
          <p className="soft">
            It shows up here within a few seconds. If not, its log says why: often an address it cannot reach, or a
            token file with something else in it.
          </p>
        </div>
        {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
        <div className="acts">
          <button type="button" onClick={back}>
            Back
          </button>
        </div>
      </>
    );
  }
  const works = proxy.connected && proxy.state === 'idle';
  return (
    <>
      {works ? (
        <div aria-live="polite" className="wait">
          <Icon of="done" className="fine" />
          <h2>Your proxy is connected</h2>
          <TagList tags={proxy.tags} none="It has no tags" />
          <p className="soft">It takes no calls until a config is made for its tags.</p>
        </div>
      ) : (
        <Explained proxy={proxy} token={chosen.token} />
      )}
      <div className="acts">
        {works ? (
          <button type="button" onClick={another}>
            Add another
          </button>
        ) : (
          <button type="button" onClick={back}>
            Back
          </button>
        )}
        <Link to={place.of('proxies')} className="button go">
          See all proxies
        </Link>
      </div>
    </>
  );
}
