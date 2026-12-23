import { useCallback, useEffect, useRef, useState } from 'react';

export interface Asked<T> {
  answer: T | undefined;
  error: unknown;
  // again asks now, such as after a change.
  again: () => void;
  // got takes an answer that came another way, such as with a change.
  got: (answer: T) => void;
}

// useAsked asks at once and then again and again, but not while nobody looks
// at the page: then it asks as soon as somebody does. An answer stays when a later question fails. ask has to be the
// same function until something else is to be asked.
export function useAsked<T>(ask: () => Promise<T>, everySeconds: number): Asked<T> {
  const [state, setState] = useState<{ answer: T | undefined; error: unknown }>({
    answer: undefined,
    error: undefined,
  });
  // latest numbers the questions, so that a slow answer never takes the place
  // of a later one.
  const latest = useRef(0);

  const once = useCallback(async () => {
    latest.current += 1;
    const number = latest.current;
    try {
      const answer = await ask();
      if (number === latest.current) setState({ answer, error: undefined });
    } catch (error) {
      if (number === latest.current) setState((before) => ({ ...before, error }));
    }
  }, [ask]);

  useEffect(() => {
    let over = false;
    let missed = false;
    let timer: number | undefined;
    const next = async (): Promise<void> => {
      await once();
      if (!over) timer = window.setTimeout(() => void whenSeen(), everySeconds * 1000);
    };
    const whenSeen = async (): Promise<void> => {
      missed = document.hidden;
      if (!missed) await next();
    };
    const seen = (): void => {
      if (missed) void whenSeen();
    };
    void next();
    document.addEventListener('visibilitychange', seen);
    return () => {
      over = true;
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', seen);
    };
  }, [once, everySeconds]);

  const got = (answer: T): void => {
    // A question that is still open may be from before it.
    latest.current += 1;
    setState({ answer, error: undefined });
  };
  return { ...state, again: () => void once(), got };
}

// useAction runs one action at a time, and keeps why the last one failed.
export function useAction(): { busy: boolean; error: unknown; run: (action: () => Promise<void>) => void } {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const run = (action: () => Promise<void>): void => {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    action()
      .catch((failure: unknown) => {
        setError(failure);
      })
      .finally(() => {
        setBusy(false);
      });
  };
  return { busy, error, run };
}

// useIsOld says whether something changed since a form with it opened, as
// somebody else may change it too.
export function useIsOld(now: string): boolean {
  const [opened] = useState(now);
  return now !== opened;
}

export const oldForm =
  'Somebody changed this while the form was open. Saving puts back what the form shows. Close it and open it again to see the change.';
