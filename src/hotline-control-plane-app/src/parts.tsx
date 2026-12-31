// The small pieces that pages are made of.
import { useEffect, useId, useState } from 'react';
import type { ComponentProps, JSX, ReactNode } from 'react';
import { Link } from './address.tsx';
import type { Proxy, Tags } from './read.ts';

const drawings = {
  hotline: 'M3 12h4l3-7 4 14 3-7h4',
  integration: 'M9 7V3M15 7V3M6 7h12v4a6 6 0 0 1-12 0zM12 17v4',
  api: 'M8 6l-5 6 5 6M16 6l5 6-5 6M13.5 5l-3 14',
  proxy:
    'M4.5 4h15A1.5 1.5 0 0 1 21 5.5v4a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 9.5v-4A1.5 1.5 0 0 1 4.5 4zM4.5 13h15a1.5 1.5 0 0 1 1.5 1.5v4a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 18.5v-4A1.5 1.5 0 0 1 4.5 13zM7 7.5h.01M7 16.5h.01',
  config: 'M4 7h9M17 7h3M4 17h3M11 17h9M17 7a2 2 0 1 1-4 0 2 2 0 0 1 4 0zM11 17a2 2 0 1 1-4 0 2 2 0 0 1 4 0z',
  token: 'M12 15a4 4 0 1 1-8 0 4 4 0 0 1 8 0zM11 12l8-8M16 7l3 3',
  key: 'M7 11V8a5 5 0 0 1 10 0v3M5 11h14v9H5zM12 14.5v2',
  spec: 'M6 3h8l5 5v13H6zM14 3v5h5M9 13h7M9 17h5',
  login: 'M10 4h9v16h-9M3 12h11M10 8l4 4-4 4',
  source: 'M4 4v16h16M8 15l3-4 3 3 5-6',
  storage:
    'M4 6c0-1.7 3.6-3 8-3s8 1.3 8 3-3.6 3-8 3-8-1.3-8-3zM4 6v12c0 1.7 3.6 3 8 3s8-1.3 8-3V6M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3',
  certificate: 'M4 4h16v11H4zM8 8h8M8 11h5M14 15v6l2.5-1.5L19 21v-6',
  user: 'M16 8a4 4 0 1 1-8 0 4 4 0 0 1 8 0zM4 20a8 8 0 0 1 16 0',
  invitation: 'M3 6h18v12H3zM3 7l9 7 9-7',
  organization: 'M4 21V4h10v17M14 9h6v12M2 21h20M8 8h2M8 12h2M8 16h2',
  down: 'M6 9l6 6 6-6',
  close: 'M6 6l12 12M18 6L6 18',
  again: 'M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7',
  waiting: 'M12 3a9 9 0 1 0 9 9',
  done: 'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0zM8 12.5l3 3 5-6',
  applied: 'M20 12a8 8 0 1 1-16 0 8 8 0 0 1 16 0zM8.5 12.5l2.5 2.5 4.5-5',
  orphaned: 'M12 4l9 16H3zM12 10v5M12 17v.01',
  idle: 'M20 12a8 8 0 1 1-16 0 8 8 0 0 1 16 0zM8 12h8',
  sent: 'M20 12a8 8 0 1 1-16 0 8 8 0 0 1 16 0zM12 7v5l3 2',
  failed: 'M4 4h16v16H4zM12 8v5M12 16v.01',
  refused: 'M12 4l9 16H3zM12 10v5M12 17v.01',
  away: 'M4 12a8 8 0 0 1 3-6.2M10 4.3a8 8 0 0 1 4 0M17 5.8a8 8 0 0 1 3 6.2M17 18.2a8 8 0 0 0 3-6.2M10 19.7a8 8 0 0 0 4 0M4 12a8 8 0 0 0 3 6.2',
} as const;

export function Icon({ of, className }: { of: keyof typeof drawings; className?: string }): JSX.Element {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" className={className}>
      <path d={drawings[of]} />
    </svg>
  );
}

// Path shows where a setting is as chips, from its section down to the setting,
// so that no place reads as code. The arrows between them are text too, so that
// the row reads as one line.
export function Path({ names }: { names: readonly string[] }): JSX.Element {
  return (
    <b className="path">
      {names.map((name, at) => (
        <span key={JSON.stringify(names.slice(0, at + 1))}>
          {at > 0 && <span className="soft"> › </span>}
          <span className="crumb">{name}</span>
        </span>
      ))}
    </b>
  );
}

// RowLink is a line of a list that leads to the page of what it shows, or a plain
// line when there is no page for the user, such as for a viewer.
export function RowLink({ to, children }: { to: string | undefined; children: ReactNode }): JSX.Element {
  if (to === undefined) return <div className="row">{children}</div>;
  return (
    <Link to={to} className="row">
      {children}
    </Link>
  );
}

// focusHere is a ref for what takes the place of a part the user just used,
// so that the keyboard and a screen reader go on from there.
export function focusHere(element: HTMLElement | null): void {
  element?.focus();
}

// focusTitle is for when the part the user just used is gone from the page.
export function focusTitle(): void {
  document.querySelector('h1')?.focus();
}

interface ChangeCardProps {
  close: () => void;
  children: ReactNode;
}

// ChangeCard takes the place of what it changes, until it closes.
export function ChangeCard({ close, children }: ChangeCardProps): JSX.Element {
  return (
    <div className="card" tabIndex={-1} ref={focusHere}>
      <div className="head">
        <h2>Change it</h2>
        <button type="button" className="flat" onClick={close}>
          Close
        </button>
      </div>
      {children}
    </div>
  );
}

// Title is the page's heading, and what the browser's tab says.
export function Title({ children }: { children: string }): JSX.Element {
  useEffect(() => {
    document.title = `${children} · Hotline`;
  }, [children]);
  return (
    <h1 tabIndex={-1} ref={focusHere}>
      {children}
    </h1>
  );
}

type NoteKind = 'info' | 'failed' | 'refused';

export function Note({ kind, children }: { kind: NoteKind; children: ReactNode }): JSX.Element {
  return (
    <div className={`note ${kind}`} role={kind === 'info' ? undefined : 'alert'}>
      <Icon of={kind === 'info' ? 'idle' : kind} />
      <div>{children}</div>
    </div>
  );
}

interface FieldProps extends ComponentProps<'input'> {
  label: string;
  hint?: string;
  wrong?: string;
}

export function Field({ label, hint = '', wrong = '', ...input }: FieldProps): JSX.Element {
  const id = useId();
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <input {...input} id={id} aria-invalid={wrong !== ''} aria-describedby={`${id}-more`} />
      <small id={`${id}-more`} aria-live="polite" className={wrong === '' ? 'soft' : 'wrong'}>
        {wrong === '' ? hint : wrong}
      </small>
    </div>
  );
}

// inOrder gives tags as name=value, always in the same order.
export function inOrder(tags: Tags): string[] {
  return Object.entries(tags)
    .map(([name, value]) => `${name}=${value}`)
    .toSorted();
}

interface TableProps {
  // of names the style that says how wide each column is.
  of: string;
  // names are those of the columns. Where there is little room, a wide one is
  // gone, and one that is below stands in a line of its own in each row.
  names: Record<string, '' | 'wide' | 'below'>;
  children: ReactNode;
}

// Table is a list whose columns have names.
export function Table({ of, names, children }: TableProps): JSX.Element {
  return (
    <div className={`table ${of}`}>
      <div className="row names">
        {Object.entries(names).map(([name, where]) => (
          <span key={name} className={where}>
            {name}
          </span>
        ))}
      </div>
      <ul className="list">{children}</ul>
    </div>
  );
}

export function TagList({ tags, none }: { tags: Tags; none: string }): JSX.Element {
  const list = inOrder(tags);
  if (list.length === 0) return <span className="soft">{none}</span>;
  return (
    <span className="tags">
      {list.map((tag) => (
        <span key={tag} className="tag">
          {tag}
        </span>
      ))}
    </span>
  );
}

const words = {
  applied: 'Running',
  idle: 'Idle',
  orphaned: 'Orphaned',
  sent: 'Getting its config',
  failed: 'Config failed',
  refused: 'Refused',
  away: 'Not connected',
} as const;

export function StateOf({ proxy }: { proxy: Proxy }): JSX.Element {
  const state = proxy.connected ? proxy.state : 'away';
  return (
    <span className={`state ${state}`}>
      <Icon of={state} />
      {words[state]}
    </span>
  );
}

export function Copied({ label, text }: { label: string; text: string }): JSX.Element {
  const [said, setSaid] = useState('Copy');
  const copy = (): void => {
    navigator.clipboard.writeText(text).then(
      () => {
        setSaid('Copied');
      },
      () => {
        setSaid('Select it to copy');
      },
    );
  };
  return (
    <div className="copy">
      <section aria-label={label}>
        <pre>{text}</pre>
      </section>
      <button type="button" onClick={copy} aria-label={`${said}: ${label}`}>
        {said}
      </button>
    </div>
  );
}
