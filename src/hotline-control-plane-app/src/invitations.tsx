import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { inviteMember, listInvitations, messageOf, withdrawInvitation } from './api.ts';
import { useAction, useAsked } from './asking.ts';
import { InviteForm, OneTimeLinks } from './invite.tsx';
import type { OneTimeLink } from './invite.tsx';
import { Note, Table, Title, focusTitle } from './parts.tsx';
import type { Place } from './place.ts';
import type { Invitation, Role } from './read.ts';
import { roles } from './users.tsx';

export function Invitations({ place }: { place: Place }): JSX.Element {
  const { organization } = place;
  const {
    answer: invitations,
    error,
    again,
  } = useAsked(
    useCallback(() => listInvitations(organization.id), [organization.id]),
    30,
  );
  const [role, setRole] = useState<Role>('viewer');
  const [links, setLinks] = useState<OneTimeLink[]>([]);
  // An invitation that is withdrawn, or made again, has a link that works no more.
  const without = (email: string): OneTimeLink[] => links.filter((link) => link.email !== email);
  return (
    <>
      <Title>Invitations</Title>
      <OneTimeLinks
        links={links}
        done={(link) => {
          setLinks((before) => before.filter((each) => each !== link));
        }}
      />
      {place.isAdmin && (
        <div className="card">
          <InviteForm
            label="Email of the user"
            invite={async (email) => {
              const { token, invitation } = await inviteMember(organization.id, email, role);
              setLinks([{ page: 'invitation', token, email: invitation.email }, ...without(invitation.email)]);
              again();
            }}
          >
            <fieldset>
              <legend>Role</legend>
              {(['viewer', 'admin'] as const).map((each) => (
                <label key={each} className="choice">
                  <input
                    type="radio"
                    name="role"
                    checked={role === each}
                    onChange={() => {
                      setRole(each);
                    }}
                  />
                  <span>
                    {roles[each].name}
                    <br />
                    <small className="soft">{roles[each].does}</small>
                  </span>
                </label>
              ))}
            </fieldset>
          </InviteForm>
        </div>
      )}
      <h2>Open invitations</h2>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {invitations !== undefined && (
        <Table of="invitations" names={{ Email: '', Role: '', 'Works until': 'below' }}>
          {invitations.map((invitation) => (
            <Open
              key={invitation.id}
              invitation={invitation}
              place={place}
              withdrawn={() => {
                setLinks(without(invitation.email));
                again();
                focusTitle();
              }}
            />
          ))}
          {invitations.length === 0 && <li className="none">No invitation is open.</li>}
        </Table>
      )}
    </>
  );
}

function Open({
  invitation,
  place,
  withdrawn,
}: {
  invitation: Invitation;
  place: Place;
  withdrawn: () => void;
}): JSX.Element {
  const { busy, error, run } = useAction();
  return (
    <li>
      <div className="row">
        <b>{invitation.email}</b>
        <span>{roles[invitation.role].name}</span>
        <span className="below" data-name="Works until">
          {new Date(invitation.endsAt).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}
        </span>
        {place.isAdmin && (
          <button
            type="button"
            className="bad"
            aria-label={`Withdraw the invitation of ${invitation.email}`}
            disabled={busy}
            onClick={() => {
              run(async () => {
                await withdrawInvitation(place.organization.id, invitation.id);
                withdrawn();
              });
            }}
          >
            Withdraw
          </button>
        )}
        {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      </div>
    </li>
  );
}
