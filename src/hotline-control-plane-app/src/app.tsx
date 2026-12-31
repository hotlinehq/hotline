import { useCallback, useEffect, useState } from 'react';
import type { JSX } from 'react';
import { getMe, isRefused, logOut, messageOf, whenLoggedOut } from './api.ts';
import { Link, go, goInstead, usePath } from './address.tsx';
import { AddApiKey } from './addapikey.tsx';
import { AddProxy } from './addproxy.tsx';
import { AddApi } from './apiform.tsx';
import { ApiPage } from './apipage.tsx';
import { Apis } from './apis.tsx';
import { AddCertificate, Certificates, ChangeCertificate } from './certificates.tsx';
import { Integration } from './integration.tsx';
import { AddIntegration } from './integrationform.tsx';
import { Integrations } from './integrations.tsx';
import { Invitations } from './invitations.tsx';
import { Organizations } from './organizations.tsx';
import { LoginServicePage, NewCodes } from './loginservice.tsx';
import { ObservabilitySourcePage } from './observabilitysource.tsx';
import type { SwitchedOn } from './loginservice.tsx';
import { NoPage } from './nopage.tsx';
import { AddOtelStorage, ChangeOtelStorage, OtelStorages } from './otelstorages.tsx';
import { Icon, Note, Title } from './parts.tsx';
import { placeOf } from './place.ts';
import type { Place } from './place.ts';
import { Proxies } from './proxies.tsx';
import { ProxyConfigPage } from './proxyconfig.tsx';
import { AddProxyConfig } from './proxyconfigform.tsx';
import { ProxyConfigs } from './proxyconfigs.tsx';
import type { Me, Membership } from './read.ts';
import { AddSpec } from './specform.tsx';
import { Spec } from './spec.tsx';
import { SpecChanges } from './specchanges.tsx';
import { SpecDocs } from './specdocs.tsx';
import { Specs } from './specs.tsx';
import { ApiKeys } from './apikeys.tsx';
import { Tokens } from './tokens.tsx';
import { Users } from './users.tsx';

type User =
  | { is: 'unknown' }
  | { is: 'in'; me: Me }
  | { is: 'leaving' }
  | { is: 'broken'; error: unknown }
  | { is: 'switchedOn'; done: SwitchedOn };

// loginOf is the page to log in again at: that of the organization when the session
// came from its own login service, and so opens it alone.
function loginOf(me?: Me): string {
  const loginName = me?.memberships[0]?.loginName;
  return loginName === undefined ? '/login' : `/login/${loginName}`;
}

export function App(): JSX.Element | null {
  const path = usePath();
  const [user, setUser] = useState<User>({ is: 'unknown' });

  const look = useCallback(() => {
    getMe().then(
      (me) => {
        setUser({ is: 'in', me });
      },
      (error: unknown) => {
        // The login page is on its way for those who are not logged in.
        if (!isRefused(error, 401)) setUser({ is: 'broken', error });
      },
    );
  }, []);
  useEffect(look, [look]);
  // lookAgain is for a user who is in: what they may do may have changed. When
  // it fails, the pages say so themselves.
  const lookAgain = useCallback(() => {
    getMe().then(
      (me) => {
        setUser((before) => (before.is === 'in' ? { is: 'in', me } : before));
      },
      () => undefined,
    );
  }, []);
  useEffect(() => {
    // Another tab may have logged in somebody else.
    const seen = (): void => {
      if (!document.hidden) lookAgain();
    };
    document.addEventListener('visibilitychange', seen);
    return () => {
      document.removeEventListener('visibilitychange', seen);
    };
  }, [lookAgain]);
  const login = loginOf(user.is === 'in' ? user.me : undefined);
  const isShowingCodes = user.is === 'switchedOn';
  useEffect(() => {
    // A late call must not take the codes away, which are shown only once.
    if (isShowingCodes) return undefined;
    return whenLoggedOut(() => {
      // The login leads back to the page after the #.
      window.location.replace(`${login}?ended#${window.location.pathname}`);
    });
  }, [login, isShowingCodes]);

  switch (user.is) {
    case 'unknown':
      return null;
    case 'leaving':
      return (
        <main className="gate">
          <output>Logging out…</output>
        </main>
      );
    case 'broken':
      return (
        <main className="gate">
          <div className="card">
            <Note kind="failed">{messageOf(user.error)}</Note>
            <button type="button" onClick={look}>
              Try again
            </button>
          </div>
        </main>
      );
    case 'switchedOn':
      return <NewCodes done={user.done} />;
    case 'in':
      return (
        <Inside
          me={user.me}
          path={path}
          joined={lookAgain}
          switchedOn={(done) => {
            setUser({ is: 'switchedOn', done });
          }}
          leave={() => {
            // The pages go first, so that they make no more calls.
            setUser({ is: 'leaving' });
            logOut().then(
              () => {
                window.location.replace(`${login}?left`);
              },
              (error: unknown) => {
                if (!isRefused(error, 401)) setUser({ is: 'broken', error });
              },
            );
          }}
        />
      );
  }
}

const pages = [
  { path: 'integrations', title: 'Integrations', icon: 'integration' },
  { path: 'apis', title: 'Apis', icon: 'api' },
  { path: 'specs', title: 'Specs', icon: 'spec' },
  { path: 'proxies', title: 'Proxies', icon: 'proxy' },
  { path: 'proxy-configs', title: 'Proxy configs', icon: 'config' },
  { path: 'otel-storages', title: 'OTel storage', icon: 'storage' },
  { path: 'certificates', title: 'Certificates', icon: 'certificate' },
  { path: 'tokens', title: 'Tokens', icon: 'token' },
  { path: 'users', title: 'Users', icon: 'user' },
  { path: 'invitations', title: 'Invitations', icon: 'invitation' },
  { path: 'api-keys', title: 'API keys', icon: 'key' },
  { path: 'login-service', title: 'Login service', icon: 'login' },
  { path: 'observability-source', title: 'Observability', icon: 'source' },
] as const;

// organizationsPath is the server admin's page. It is about no one organization.
const organizationsPath = '/organizations';

interface InsideProps {
  me: Me;
  path: string;
  joined: () => void;
  switchedOn: (done: SwitchedOn) => void;
  leave: () => void;
}

function Inside({ me, path, joined, switchedOn, leave }: InsideProps): JSX.Element {
  const places = me.memberships.map(placeOf);
  // last is the organization the user looked at, to go back to.
  const [last, setLast] = useState('');
  const [, id, page = ''] = /^\/organizations\/([^/]+)\/(.+)$/.exec(path) ?? [];
  const atOrganizations = me.serverAdmin && path === organizationsPath;
  const place =
    path === '/' || atOrganizations
      ? (places.find((each) => each.organization.id === last) ?? places[0])
      : places.find((each) => each.organization.id === id);
  if (place !== undefined && place.organization.id !== last) setLast(place.organization.id);

  useEffect(() => {
    if (path !== '/') return;
    if (place !== undefined) goInstead(place.of(pages[0].path));
    else if (me.serverAdmin) goInstead(organizationsPath);
  }, [path, place, me.serverAdmin]);

  return (
    <div className="app">
      <header className="top">
        <Icon of="hotline" />
        <b>Hotline</b>
        {place !== undefined && places.length + me.elsewhere.length === 1 && <span>{place.organization.name}</span>}
        {place !== undefined && places.length + me.elsewhere.length > 1 && (
          <select
            aria-label="Organization"
            value={place.organization.id}
            onChange={(event) => {
              const other = places.find((each) => each.organization.id === event.target.value);
              if (other !== undefined) go(other.of(pages[0].path));
              const locked = me.elsewhere.find((each) => each.organization.id === event.target.value);
              if (locked !== undefined) window.location.assign(`/login/${locked.loginName}`);
            }}
          >
            {places.map(({ organization }) => (
              <option key={organization.id} value={organization.id}>
                {organization.name}
              </option>
            ))}
            {me.elsewhere.length > 0 && (
              <optgroup label="With a login of their own">
                {me.elsewhere.map(({ organization }) => (
                  <option key={organization.id} value={organization.id}>
                    {organization.name}
                  </option>
                ))}
              </optgroup>
            )}
          </select>
        )}
        <small className="soft who">{me.email}</small>
        <button type="button" className="flat" onClick={leave}>
          Log out
        </button>
      </header>
      {(place !== undefined || me.serverAdmin) && (
        <nav aria-label="Pages">
          {place !== undefined &&
            pages
              .filter((each) => place.isAdmin || each.path !== 'login-service')
              .map((each) => (
                <Link key={each.path} to={place.of(each.path)} current={page.split('/')[0] === each.path}>
                  <Icon of={each.icon} />
                  {each.title}
                </Link>
              ))}
          {me.serverAdmin && (
            <Link to={organizationsPath} current={atOrganizations}>
              <Icon of="organization" />
              Organizations
            </Link>
          )}
        </nav>
      )}
      <main>
        {atOrganizations && <Organizations me={me} joined={joined} />}
        {!atOrganizations && place !== undefined && <Page me={me} place={place} page={page} switchedOn={switchedOn} />}
        {!atOrganizations && place === undefined && (
          <Nowhere
            me={me}
            path={path}
            locked={me.elsewhere.filter((each) => path === '/' || each.organization.id === id)}
          />
        )}
      </main>
    </div>
  );
}

interface PageProps {
  me: Me;
  place: Place;
  page: string;
  switchedOn: (done: SwitchedOn) => void;
}

function Page({ me, place, page, switchedOn }: PageProps): JSX.Element | null {
  switch (page) {
    case '':
      return null;
    case 'integrations':
      return <Integrations key={place.organization.id} place={place} />;
    case 'integrations/add':
      if (place.isAdmin) return <AddIntegration key={place.organization.id} place={place} />;
      return <NoPage />;
    case 'apis':
      return <Apis key={place.organization.id} place={place} />;
    case 'apis/add':
      if (place.isAdmin) return <AddApi key={place.organization.id} place={place} />;
      return <NoPage />;
    case 'proxies':
      return <Proxies key={place.organization.id} place={place} />;
    case 'proxies/add':
      if (place.isAdmin) return <AddProxy key={place.organization.id} place={place} />;
      return <NoPage />;
    case 'proxy-configs':
      return <ProxyConfigs key={place.organization.id} place={place} />;
    case 'proxy-configs/add':
      if (place.isAdmin) return <AddProxyConfig key={place.organization.id} place={place} />;
      return <NoPage />;
    case 'otel-storages':
      return <OtelStorages key={place.organization.id} place={place} />;
    case 'otel-storages/add':
      if (place.isAdmin) return <AddOtelStorage key={place.organization.id} place={place} />;
      return <NoPage />;
    case 'certificates':
      return <Certificates key={place.organization.id} place={place} />;
    case 'certificates/add':
      if (place.isAdmin) return <AddCertificate key={place.organization.id} place={place} />;
      return <NoPage />;
    case 'tokens':
      return <Tokens key={place.organization.id} place={place} />;
    case 'api-keys':
      return <ApiKeys key={place.organization.id} place={place} />;
    case 'api-keys/add':
      if (place.isAdmin) return <AddApiKey key={place.organization.id} place={place} />;
      return <NoPage />;
    case 'specs':
      return <Specs key={place.organization.id} place={place} />;
    case 'specs/add':
      if (place.isAdmin) return <AddSpec key={place.organization.id} place={place} />;
      return <NoPage />;
    case 'users':
      return <Users key={place.organization.id} place={place} me={me} />;
    case 'login-service':
      if (place.isAdmin) return <LoginServicePage key={place.organization.id} place={place} switchedOn={switchedOn} />;
      return <NoPage />;
    case 'observability-source':
      return <ObservabilitySourcePage key={place.organization.id} place={place} />;
    case 'invitations':
      return <Invitations key={place.organization.id} place={place} />;
    default: {
      const [, integration] = /^integrations\/([^/]+)$/.exec(page) ?? [];
      if (integration !== undefined) return <Integration key={integration} place={place} id={integration} />;
      const [, api] = /^apis\/([^/]+)$/.exec(page) ?? [];
      if (api !== undefined) return <ApiPage key={api} place={place} id={api} />;
      const [, storage] = /^otel-storages\/([^/]+)$/.exec(page) ?? [];
      if (storage !== undefined && place.isAdmin) return <ChangeOtelStorage key={storage} place={place} id={storage} />;
      const [, certificate] = /^certificates\/([^/]+)$/.exec(page) ?? [];
      if (certificate !== undefined && place.isAdmin)
        return <ChangeCertificate key={certificate} place={place} id={certificate} />;
      const [, config] = /^proxy-configs\/([^/]+)$/.exec(page) ?? [];
      if (config !== undefined) return <ProxyConfigPage key={config} place={place} id={config} />;
      const [, changed, newer, older] = /^specs\/([^/]+)\/changes\/([^/]+)(?:\/([^/]+))?$/.exec(page) ?? [];
      if (changed !== undefined && newer !== undefined)
        return <SpecChanges key={newer} place={place} spec={changed} version={newer} from={older} />;
      const [, spec, version] = /^specs\/([^/]+)(?:\/documentation\/([^/]+))?$/.exec(page) ?? [];
      if (version !== undefined) return <SpecDocs key={version} place={place} id={version} />;
      return spec === undefined ? <NoPage /> : <Spec key={spec} place={place} id={spec} />;
    }
  }
}

interface NowhereProps {
  me: Me;
  path: string;
  // locked are the organizations for this address that need another login.
  locked: Membership[];
}

function Nowhere({ me, path, locked }: NowhereProps): JSX.Element | null {
  // The server admin goes on to the organizations.
  if (path === '/' && me.serverAdmin) return null;
  if (locked.length > 0) {
    return (
      <>
        <Title>Log in to open it</Title>
        <p>{locked.length === 1 ? 'This organization has its' : 'These organizations have their'} own login service.</p>
        {locked.map(({ organization, loginName }) => (
          <div key={organization.id} className="acts start">
            <a className="button go" href={`/login/${loginName}#${path}`}>
              Log in to {organization.name}
            </a>
          </div>
        ))}
      </>
    );
  }
  if (path !== '/') return <NoPage />;
  return (
    <>
      <Title>No organization yet</Title>
      <p>You are in no organization any more. An admin can invite you again.</p>
    </>
  );
}
