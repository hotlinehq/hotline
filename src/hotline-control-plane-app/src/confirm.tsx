import { useState } from 'react';
import type { JSX, ReactNode } from 'react';
import { messageOf } from './api.ts';
import { useAction } from './asking.ts';
import { Note, focusHere, focusTitle } from './parts.tsx';

interface ConfirmProps {
  // label is on the button that asks, and yes on the one that does it.
  label: string;
  // about says what it is for, when the page has more than one such button.
  about?: string;
  question: string;
  yes: string;
  children: ReactNode;
  run: () => Promise<void>;
}

// Confirm is a button for what cannot be undone. It asks before it does it,
// and says why it did not work.
export function Confirm({ label, about, ...question }: ConfirmProps): JSX.Element {
  const [asking, setAsking] = useState<boolean>();
  if (asking === true) {
    return (
      <Question
        {...question}
        cancel={() => {
          setAsking(false);
        }}
      />
    );
  }
  return (
    <button
      type="button"
      className="bad"
      aria-label={about === undefined ? undefined : `${label} ${about}`}
      ref={asking === false ? focusHere : undefined}
      onClick={() => {
        setAsking(true);
      }}
    >
      {label}
    </button>
  );
}

type QuestionProps = Omit<ConfirmProps, 'label' | 'about'> & { cancel: () => void };

function Question({ question, yes, children, run, cancel }: QuestionProps): JSX.Element {
  const { busy, error, run: act } = useAction();
  return (
    <Note kind="failed">
      <b>{question}</b>
      <p>{children}</p>
      {error !== undefined && <p>{messageOf(error)}</p>}
      <div className="acts start">
        <button
          type="button"
          className="bad"
          disabled={busy}
          onClick={() => {
            act(async () => {
              await run();
              focusTitle();
            });
          }}
        >
          {yes}
        </button>
        <button type="button" ref={focusHere} disabled={busy} onClick={cancel}>
          Cancel
        </button>
      </div>
    </Note>
  );
}
