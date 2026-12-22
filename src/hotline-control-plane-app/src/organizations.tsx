import { useState } from 'react';
import type { JSX } from 'react';
import {
  Refused,
  becomeFirstAdmin,
  createOrganization,
  inviteFirstAdmin,
  listOrganizations,
  messageOf,
} from './api.ts';
import { useAction, useAsked } from './asking.ts';
import { InviteForm, OneTimeLinks } from './invite.tsx';
import type { OneTimeLink } from './invite.tsx';
import { Field, Icon, Note, Table, Title, focusHere } from './parts.tsx';
import type { Me, Organization } from './read.ts';

// Organizations is for the server admin, who makes them and invites their
// first admin or becomes it, and sees nothing else of them. joined is told
// when they are in one more.
export function Organizations({ me, joined }: { me: Me; joined: () => void }): JSX.Element {
  const { answer: organizations, error, again } = useAsked(listOrganizations, 30);
  const [open, setOpen] = useState('');
  const [links, setLinks] = useState<OneTimeLink[]>([]);
  // joinedNow is the one that me may not have yet.
  const [joinedNow, setJoinedNow] = useState('');
  const isIn = (id: string): boolean => id === joinedNow || me.memberships.some((each) => each.organization.id === id);
  return (
    <>
      <Title>Organizations</Title>
      <OneTimeLinks
        links={links}
        done={(link) => {
          setLinks((before) => before.filter((each) => each !== link));
        }}
      />
      <div className="card">
        <Create
          made={(organization) => {
            again();
            setOpen(organization.id);
          }}
        />
      </div>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {organizations !== undefined && (
        <Table of="organizations" names={{ Name: '' }}>
          {organizations.map((organization) => (
            <li key={organization.id}>
              <button
                type="button"
                className="row"
                aria-expanded={open === organization.id}
                onClick={() => {
                  setOpen(open === organization.id ? '' : organization.id);
                }}
              >
                <b>{organization.name}</b>
                <Icon of="down" />
              </button>
              {open === organization.id && isIn(organization.id) && (
                <div className="more" tabIndex={-1} ref={joinedNow === organization.id ? focusHere : undefined}>
                  <p>You are in this organization.</p>
                  <div className="acts end">
                    {/* It loads the app anew, so it leads there also when the menu does not know yet. */}
                    <a className="button" href={`/organizations/${organization.id}/users`}>
                      Go to its users
                    </a>
                  </div>
                </div>
              )}
              {open === organization.id && !isIn(organization.id) && (
                <div className="more">
                  <InviteForm
                    label="Email of its first admin"
                    hint="Only while the organization has no admin. Its admins invite the others themselves."
                    invite={async (email) => {
                      const { token, invitation } = await inviteFirstAdmin(organization.id, email);
                      setLinks((before) => [{ page: 'invitation', token, email: invitation.email }, ...before]);
                    }}
                  />
                  <Join
                    join={async () => {
                      await becomeFirstAdmin(organization.id);
                      setJoinedNow(organization.id);
                      joined();
                    }}
                  />
                </div>
              )}
            </li>
          ))}
          {organizations.length === 0 && <li className="none">No organizations yet. Create the first one.</li>}
        </Table>
      )}
    </>
  );
}

function Join({ join }: { join: () => Promise<void> }): JSX.Element {
  const { busy, error, run } = useAction();
  return (
    <>
      <p>Or run it yourself, and invite its users. An open invitation to it stops working.</p>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts end">
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            run(join);
          }}
        >
          Make me its first admin
        </button>
      </div>
    </>
  );
}

function Create({ made }: { made: (organization: Organization) => void }): JSX.Element {
  const [name, setName] = useState('');
  const { busy, error, run } = useAction();
  const isAboutName = error instanceof Refused && (error.status === 409 || error.of('body.name') !== '');
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        run(async () => {
          made(await createOrganization(name));
          setName('');
        });
      }}
    >
      <Field
        label="Name of a new organization"
        hint="A company or a team, with its own users and proxies."
        wrong={isAboutName ? messageOf(error) : ''}
        value={name}
        maxLength={100}
        required
        onChange={(event) => {
          setName(event.target.value);
        }}
      />
      {error !== undefined && !isAboutName && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts end">
        <button type="submit" className="go" disabled={busy}>
          Create the organization
        </button>
      </div>
    </form>
  );
}
