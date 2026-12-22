import { useCallback, useEffect, useState } from 'react';
import type { JSX } from 'react';
import { getMe, isRefused, logOut, messageOf, whenLoggedOut } from './api.ts';
import { Link, go, goInstead, usePath } from './address.tsx';
import { AddProxy } from './addproxy.tsx';
import { Icon, Note, Title } from './parts.tsx';
import { placeOf } from './place.ts';
import type { Place } from './place.ts';
import { Proxies } from './proxies.tsx';
import type { Me } from './read.ts';
import { Tokens } from './tokens.tsx';

type User = { is: 'unknown' } | { is: 'in'; me: Me } | { is: 'leaving' } | { is: 'broken'; error: unknown };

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
  useEffect(() => {
    // Another tab may have logged in somebody else, and a role may have
    // changed. When it fails, the pages say so themselves.
    const seen = (): void => {
      if (document.hidden) return;
      getMe().then(
        (me) => {
          setUser((before) => (before.is === 'in' ? { is: 'in', me } : before));
        },
        () => undefined,
      );
    };
    document.addEventListener('visibilitychange', seen);
    return () => {
      document.removeEventListener('visibilitychange', seen);
    };
  }, []);
  useEffect(
    () =>
      whenLoggedOut(() => {
        // The login leads back to the page after the #.
        window.location.replace(`/login?ended#${window.location.pathname}`);
      }),
    [],
  );

  switch (user.is) {
    case 'unknown':
    case 'leaving':
      return null;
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
    case 'in':
      return (
        <Inside
          me={user.me}
          path={path}
          leave={() => {
            // The pages go first, so that they make no more calls.
            setUser({ is: 'leaving' });
            logOut().then(
              () => {
                window.location.replace('/login?left');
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
  { path: 'proxies', title: 'Proxies', icon: 'proxy' },
  { path: 'tokens', title: 'Tokens', icon: 'token' },
] as const;

function Inside({ me, path, leave }: { me: Me; path: string; leave: () => void }): JSX.Element {
  const places = me.memberships.map(placeOf);
  const [, id, page = ''] = /^\/organizations\/([^/]+)\/(.+)$/.exec(path) ?? [];
  const place = path === '/' ? places[0] : places.find((each) => each.organization.id === id);

  useEffect(() => {
    if (path === '/' && place !== undefined) goInstead(place.of('proxies'));
  }, [path, place]);

  return (
    <div className="app">
      <header className="top">
        <Icon of="hotline" />
        <b>Hotline</b>
        {place !== undefined && places.length === 1 && <span>{place.organization.name}</span>}
        {place !== undefined && places.length > 1 && (
          <select
            aria-label="Organization"
            value={place.organization.id}
            onChange={(event) => {
              const other = places.find((each) => each.organization.id === event.target.value);
              if (other !== undefined) go(other.of('proxies'));
            }}
          >
            {places.map(({ organization }) => (
              <option key={organization.id} value={organization.id}>
                {organization.name}
              </option>
            ))}
          </select>
        )}
        <small className="soft who">{me.email}</small>
        <button type="button" className="flat" onClick={leave}>
          Log out
        </button>
      </header>
      {place !== undefined && (
        <nav aria-label="Pages">
          {pages.map((each) => (
            <Link key={each.path} to={place.of(each.path)} current={page.split('/')[0] === each.path}>
              <Icon of={each.icon} />
              {each.title}
            </Link>
          ))}
        </nav>
      )}
      <main>{place === undefined ? <Nowhere me={me} path={path} /> : <Page place={place} page={page} />}</main>
    </div>
  );
}

function Page({ place, page }: { place: Place; page: string }): JSX.Element | null {
  switch (page) {
    case '':
      return null;
    case 'proxies':
      return <Proxies key={place.organization.id} place={place} />;
    case 'proxies/add':
      if (place.isAdmin) return <AddProxy key={place.organization.id} place={place} />;
      return <NoPage />;
    case 'tokens':
      return <Tokens key={place.organization.id} place={place} />;
    default:
      return <NoPage />;
  }
}

function Nowhere({ me, path }: { me: Me; path: string }): JSX.Element {
  if (path !== '/' || me.memberships.length > 0) return <NoPage />;
  return (
    <>
      <Title>No organization yet</Title>
      <p>
        {me.serverAdmin
          ? 'You are the server admin, who makes organizations and invites their first admin. This app has no page for that yet: the admin API does it.'
          : 'You are in no organization any more. An admin can invite you again.'}
      </p>
    </>
  );
}

function NoPage(): JSX.Element {
  return (
    <>
      <Title>No such page</Title>
      <p>
        It is not here, or not for you. <Link to="/">Go to your proxies</Link>
      </p>
    </>
  );
}
