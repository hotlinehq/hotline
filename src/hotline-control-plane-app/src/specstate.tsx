// What the list of specs and the page of one spec both show of a version.
import { useState } from 'react';
import type { JSX } from 'react';
import { useAsked } from './asking.ts';
import type { Asked } from './asking.ts';
import { Icon } from './parts.tsx';
import type { SpecVersion } from './read.ts';

export const isWorking = ({ state }: SpecVersion): boolean => state === 'fetching' || state === 'checking';

// useVersions asks for versions, and every second while one is fetched or checked.
export function useVersions(ask: () => Promise<SpecVersion[]>): Asked<SpecVersion[]> {
  const [everySeconds, setEverySeconds] = useState(30);
  const asked = useAsked(ask, everySeconds);
  const wanted = asked.answer?.some(isWorking) === true ? 1 : 30;
  if (wanted !== everySeconds) setEverySeconds(wanted);
  return asked;
}

const states = {
  fetching: { words: 'Getting the file', icon: 'waiting' },
  waiting: { words: 'Waits for its file', icon: 'sent' },
  checking: { words: 'Checking', icon: 'waiting' },
  ready: { words: 'Ready', icon: 'done' },
  failed: { words: 'Failed', icon: 'failed' },
} as const;

export const wordsOf = ({ state }: SpecVersion): string => states[state].words;

export function StateOfSpec({ version }: { version: SpecVersion }): JSX.Element {
  const { words, icon } = states[version.state];
  return (
    <span className={`state ${version.state}`}>
      <Icon of={icon} className={isWorking(version) ? 'turn' : ''} />
      {words}
    </span>
  );
}

// sourceOf says where the file of a version is from, in short.
export const sourceOf = ({ importedFrom }: SpecVersion): string =>
  importedFrom === undefined ? 'Uploaded' : (URL.parse(importedFrom)?.host ?? importedFrom);

export const dateOf = ({ createdAt }: SpecVersion): string =>
  new Date(createdAt).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
