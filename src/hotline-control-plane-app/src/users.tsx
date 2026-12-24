import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { changeRole, createPasswordLink, listMembers, messageOf, removeMember } from './api.ts';
import { Link } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { OneTimeLinks } from './invite.tsx';
import type { OneTimeLink } from './invite.tsx';
import { Icon, Note, Table, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { Me, Member } from './read.ts';

export const roles = {
  admin: { name: 'Admin', does: 'Changes everything in the organization, and invites users.' },
  viewer: { name: 'Viewer', does: 'Sees everything in the organization, and changes nothing.' },
} as const;

export function Users({ place, me }: { place: Place; me: Me }): JSX.Element {
  const { organization } = place;
  const {
    answer: users,
    error,
    again,
  } = useAsked(
    useCallback(() => listMembers(organization.id), [organization.id]),
    30,
  );
  const [open, setOpen] = useState('');
  const [links, setLinks] = useState<OneTimeLink[]>([]);
  return (
    <>
      <div className="head">
        <Title>Users</Title>
        {place.isAdmin && (
          <Link to={place.of('invitations')} className="button go">
            Invite a user
          </Link>
        )}
      </div>
      <OneTimeLinks
        links={links}
        done={(link) => {
          setLinks((before) => before.filter((each) => each !== link));
        }}
      />
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {users !== undefined && (
        <Table of="users" names={{ Email: '', Role: '' }}>
          {users.map((user) => (
            <User
              key={user.id}
              user={user}
              isMe={user.id === me.id}
              place={place}
              isOpen={open === user.id}
              turn={() => {
                setOpen(open === user.id ? '' : user.id);
              }}
              changed={again}
              made={(link) => {
                // An earlier link of the same user works no more.
                setLinks((before) => [link, ...before.filter((each) => each.email !== link.email)]);
              }}
            />
          ))}
        </Table>
      )}
    </>
  );
}

interface UserProps {
  user: Member;
  isMe: boolean;
  place: Place;
  isOpen: boolean;
  turn: () => void;
  changed: () => void;
  made: (link: OneTimeLink) => void;
}

function User({ user, isMe, place, isOpen, turn, changed, made }: UserProps): JSX.Element {
  const { organization, isAdmin } = place;
  const what = (
    <>
      <span>
        {user.email}
        {isMe && <small className="soft"> (you)</small>}
      </span>
      <span>{roles[user.role].name}</span>
    </>
  );
  if (!isAdmin) {
    return (
      <li>
        <div className="row">{what}</div>
      </li>
    );
  }
  const other = user.role === 'admin' ? 'viewer' : 'admin';
  // What users change about themselves changes what the whole app may show.
  const done = (): void => {
    if (isMe) window.location.replace('/');
    else changed();
  };
  return (
    <li>
      <button type="button" className="row" aria-expanded={isOpen} onClick={turn}>
        {what}
        <Icon of="down" />
      </button>
      {isOpen && (
        <div className="more">
          <p className="soft">{roles[user.role].does}</p>
          {!place.hasOwnLogin && <PasswordLink user={user} place={place} made={made} />}
          <div className="acts start">
            <Confirm
              // Once the role is another, it is another question.
              key={other}
              label={other === 'admin' ? 'Make an admin' : 'Make a viewer'}
              question={`Make ${user.email} ${other === 'admin' ? 'an admin' : 'a viewer'}?`}
              yes="Change the role"
              run={async () => {
                await changeRole(organization.id, user.id, other);
                done();
              }}
            >
              {roles[other].does} The user has to log in again.
              {other === 'viewer' && ' The invitations and password links they made stop working.'}
            </Confirm>
            <Confirm
              label="Remove"
              question={`Remove ${user.email} from ${organization.name}?`}
              yes="Remove the user"
              run={async () => {
                await removeMember(organization.id, user.id);
                done();
              }}
            >
              They lose access at once, and the invitations and password links they made stop working. Their account
              stays, so they can be invited again.
            </Confirm>
          </div>
        </div>
      )}
    </li>
  );
}

function PasswordLink({ user, place, made }: Pick<UserProps, 'user' | 'place' | 'made'>): JSX.Element {
  const { busy, error, run } = useAction();
  return (
    <>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts start">
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            run(async () => {
              const { token } = await createPasswordLink(place.organization.id, user.id);
              made({ page: 'password', token, email: user.email });
            });
          }}
        >
          Make a link for a new password
        </button>
      </div>
    </>
  );
}
