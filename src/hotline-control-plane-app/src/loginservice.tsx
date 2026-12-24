import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import {
  Refused,
  createRecoveryCodes,
  getLoginService,
  messageOf,
  saveLoginService,
  switchOnLoginService,
  testLoginService,
} from './api.ts';
import { useAction, useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { Copied, Field, Note, Title, focusHere } from './parts.tsx';
import type { Place } from './place.ts';
import type { FinishedLogin, LoginService } from './read.ts';
import { finishedTest, forgetTest, keepLogin } from './keptlogin.ts';

export interface SwitchedOn {
  loginName: string;
  codes: string[];
}

const addressOf = (name: string): string => `${window.location.origin}/login/${name}`;

interface PageProps {
  place: Place;
  switchedOn: (done: SwitchedOn) => void;
}

// LoginServicePage is where an admin gives the organization a login service of
// its own: they save it, log in through it as a test, and switch it on.
export function LoginServicePage({ place, switchedOn }: PageProps): JSX.Element {
  const { organization } = place;
  const {
    answer: state,
    error,
    again,
  } = useAsked(
    useCallback(() => getLoginService(organization.id), [organization.id]),
    30,
  );
  const [tested, setTested] = useState(() => finishedTest(organization.id));
  const [isOpen, setIsOpen] = useState(false);
  const { current, untested } = state ?? {};
  return (
    <>
      <Title>Login service</Title>
      <p className="soft">
        Let the users of {organization.name} log in with a service of your own, such as Google, Microsoft Entra ID, Okta
        or Keycloak. It has to speak OpenID Connect.
      </p>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {current !== undefined && <Current place={place} service={current} left={state?.recoveryCodesLeft ?? 0} />}
      {untested !== undefined && (
        <Untested
          place={place}
          service={untested}
          tested={tested}
          over={() => {
            forgetTest();
            setTested(undefined);
          }}
          switchedOn={switchedOn}
        />
      )}
      {state !== undefined && !state.canSave && (
        <Note kind="info">
          This Hotline cannot keep the secret of a login service. Whoever runs it has to start it with a key for
          secrets, with the flag <code>--secrets-key-file</code>.
        </Note>
      )}
      {state?.canSave === true &&
        (isOpen || (current === undefined && untested === undefined) ? (
          <Form place={place} before={untested ?? current} isNamed={current !== undefined} saved={again} />
        ) : (
          <div className="acts start">
            <button
              type="button"
              onClick={() => {
                setIsOpen(true);
              }}
            >
              Use another login service
            </button>
          </div>
        ))}
    </>
  );
}

function About({ service }: { service: LoginService }): JSX.Element {
  return (
    <p>
      {service.provider}
      <br />
      <small className="soft">Client ID: {service.clientId}</small>
    </p>
  );
}

function Current({ place, service, left }: { place: Place; service: LoginService; left: number }): JSX.Element {
  const [codes, setCodes] = useState<string[]>();
  return (
    <div className="card">
      <h2>Your users log in here</h2>
      <Copied label="the login address" text={addressOf(service.name)} />
      <About service={service} />
      <p>
        {left === 1 ? '1 recovery code is' : `${left} recovery codes are`} left. An admin gets in with one when the
        login service is broken.
      </p>
      {codes !== undefined && <Codes codes={codes} />}
      <div className="acts start">
        <Confirm
          label="Make new recovery codes"
          question="Make ten new recovery codes?"
          yes="Make them"
          run={async () => {
            setCodes(await createRecoveryCodes(place.organization.id));
          }}
        >
          The codes from before stop working.
        </Confirm>
      </div>
    </div>
  );
}

function Codes({ codes }: { codes: string[] }): JSX.Element {
  return (
    <>
      <Note kind="refused">
        <b>Save these codes now.</b> They are shown only this once. Each lets an admin in once when the login service is
        broken.
      </Note>
      <Copied label="the recovery codes" text={codes.join('\n')} />
    </>
  );
}

interface UntestedProps {
  place: Place;
  service: LoginService;
  // tested is a login through the service that this tab came back from.
  tested: FinishedLogin | undefined;
  over: () => void;
  switchedOn: (done: SwitchedOn) => void;
}

// startTest leaves the app for the login service, which leads back here.
async function startTest(place: Place, name: string): Promise<void> {
  const { url, secret } = await testLoginService(place.organization.id);
  keepLogin({ name, secret, page: place.of('login-service'), test: place.organization.id });
  window.location.assign(url);
}

function Untested({ place, service, tested, over, switchedOn }: UntestedProps): JSX.Element {
  const { busy, error, run } = useAction();
  const test = (): void => {
    run(() => startTest(place, service.name));
  };
  return (
    <div className="card" tabIndex={-1} ref={tested === undefined ? undefined : focusHere}>
      <h2>{tested === undefined ? 'Not switched on yet' : 'Switch it on?'}</h2>
      <About service={service} />
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {tested === undefined ? (
        <>
          <p>Log in through it once, as a test. Until then your users log in as before.</p>
          <div className="acts end">
            <button type="button" className="go" disabled={busy} onClick={test}>
              Test it
            </button>
          </div>
        </>
      ) : (
        <>
          <p>
            You came back from the login service. From now on {place.organization.name} opens only with a login through
            it, for you too. Everybody has to log in again. You get recovery codes next.
          </p>
          <div className="acts end">
            <button
              type="button"
              className="go"
              disabled={busy}
              onClick={() => {
                run(async () => {
                  try {
                    const codes = await switchOnLoginService(place.organization.id, tested);
                    switchedOn({ loginName: service.name, codes });
                  } finally {
                    // A login works once, also when it was the wrong one.
                    over();
                  }
                });
              }}
            >
              Switch it on
            </button>
          </div>
        </>
      )}
    </div>
  );
}

interface FormProps {
  place: Place;
  before: LoginService | undefined;
  // isNamed says that users log in at the short name already, so it stays.
  isNamed: boolean;
  saved: () => void;
}

function Form({ place, before, isNamed, saved }: FormProps): JSX.Element {
  const [name, setName] = useState(before?.name ?? '');
  const [provider, setProvider] = useState(before?.provider ?? '');
  const [clientId, setClientId] = useState(before?.clientId ?? '');
  const [clientSecret, setClientSecret] = useState('');
  const { busy, error, run } = useAction();
  const wrong = (field: string): string => (error instanceof Refused ? error.of(`body.${field}`) : '');
  const isShown = ['name', 'provider', 'clientId', 'clientSecret'].some((field) => wrong(field) !== '');
  const returnAddress = `${addressOf(name === '' ? 'NAME' : name)}/callback`;
  return (
    <form
      className="card"
      onSubmit={(event) => {
        event.preventDefault();
        run(async () => {
          await saveLoginService(place.organization.id, { name, returnAddress, provider, clientId, clientSecret });
          saved();
          await startTest(place, name);
        });
      }}
    >
      <Field
        label="Short name"
        hint={`Your users will log in at ${addressOf(name === '' ? 'NAME' : name)}`}
        wrong={wrong('name')}
        value={name}
        maxLength={40}
        disabled={isNamed}
        autoCapitalize="none"
        required
        onChange={(event) => {
          setName(event.target.value.toLowerCase());
        }}
      />
      <h2>Make a client at your login service, for a web application, with this return address</h2>
      <Copied label="the return address" text={returnAddress} />
      <Field
        label="Address of the login service"
        hint="For Google it is https://accounts.google.com"
        wrong={wrong('provider')}
        type="url"
        value={provider}
        required
        onChange={(event) => {
          setProvider(event.target.value.trim());
        }}
      />
      <Field
        label="Client ID"
        hint="The login service shows it with the client you made."
        wrong={wrong('clientId')}
        value={clientId}
        autoComplete="off"
        required
        onChange={(event) => {
          setClientId(event.target.value.trim());
        }}
      />
      <Field
        label="Client secret"
        hint="It is kept encrypted, and never shown again."
        wrong={wrong('clientSecret')}
        type="password"
        value={clientSecret}
        autoComplete="off"
        required
        onChange={(event) => {
          setClientSecret(event.target.value.trim());
        }}
      />
      {error !== undefined && !isShown && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts end">
        <button type="submit" className="go" disabled={busy}>
          Save and test
        </button>
      </div>
    </form>
  );
}

// NewCodes is all there is to see once the service is on: the user is logged out of
// the organization, and the codes are shown nowhere else.
export function NewCodes({ done }: { done: SwitchedOn }): JSX.Element {
  return (
    <main className="gate">
      <div className="card">
        <Title>Your login service is on</Title>
        <Codes codes={done.codes} />
        <p>Users log in here from now on:</p>
        <Copied label="the login address" text={addressOf(done.loginName)} />
        <a href={`/login/${done.loginName}`} className="button go">
          I saved the codes, log in
        </a>
      </div>
    </main>
  );
}
