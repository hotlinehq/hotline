import { useState } from 'react';
import type { JSX, ReactNode } from 'react';
import { messageOf } from './api.ts';
import { useAction } from './asking.ts';
import { Copied, Field, Note, focusHere, focusTitle } from './parts.tsx';

export interface OneTimeLink {
  page: 'invitation' | 'password';
  token: string;
  email: string;
}

interface OneTimeLinksProps {
  links: OneTimeLink[];
  done: (link: OneTimeLink) => void;
}

// OneTimeLinks shows links to pass on by hand, as the control plane sends no
// email. Each stays until the user is done with it, as it cannot be shown
// again. Its token stands after the #, which a browser sends to no server.
export function OneTimeLinks({ links, done }: OneTimeLinksProps): JSX.Element[] {
  return links.map((link) => (
    <div key={link.token} className="card" tabIndex={-1} ref={focusHere}>
      <Note kind="refused">
        <b>
          Copy the link {link.page === 'password' ? 'for a new password' : 'of the invitation'} now, and send it to{' '}
          {link.email}.
        </b>
        <p>It is shown only this once, and works once, within 24 hours. Whoever has it can use it.</p>
      </Note>
      <Copied label="the link" text={`${window.location.origin}/${link.page}#${link.token}`} />
      <div className="acts end">
        <button
          type="button"
          onClick={() => {
            done(link);
            focusTitle();
          }}
        >
          Done
        </button>
      </div>
    </div>
  ));
}

interface InviteFormProps {
  label: string;
  hint?: string;
  children?: ReactNode;
  invite: (email: string) => Promise<void>;
}

export function InviteForm({ label, hint = '', children, invite }: InviteFormProps): JSX.Element {
  const [email, setEmail] = useState('');
  const { busy, error, run } = useAction();
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        run(async () => {
          await invite(email.trim());
          setEmail('');
        });
      }}
    >
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      <Field
        label={label}
        hint={hint}
        type="email"
        // It is somebody else's: the browser should not offer the user's own.
        autoComplete="off"
        value={email}
        maxLength={254}
        required
        onChange={(event) => {
          setEmail(event.target.value);
        }}
      />
      {children}
      <div className="acts end">
        <button type="submit" className="go" disabled={busy}>
          Make the invitation
        </button>
      </div>
    </form>
  );
}
