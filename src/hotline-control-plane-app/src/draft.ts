// A draft of a proxy config is kept in the browser's local storage until it is sent, so
// that a reload or a closed tab loses nothing (Peter, 2026-12-31, config page Q9). Nothing
// of it reaches the control plane before it is sent.
import { newSettings } from './settings.ts';
import type { SettingLines } from './settings.ts';
import type { TagLine } from './tagfields.tsx';

// shape is the shape of the lines a draft keeps. Raise it whenever a line of the form
// gains or loses a field, so that a draft of an older build is dropped, not misread.
const shape = 2;

export interface Draft {
  shape?: number;
  name: string;
  tags: TagLine[];
  lines: SettingLines;
  // version is the one it was started from, 0 for a new proxy config.
  version: number;
  // at is when it was last changed, as the browser tells time.
  at: string;
}

// draftKey tells the drafts of each organization and each proxy config apart.
export const draftKey = (organization: string, id: string | undefined): string =>
  `hotline.proxy-config-draft.${organization}.${id ?? 'new'}`;

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

const isTagLine = (value: unknown): value is TagLine =>
  isObject(value) &&
  typeof value['key'] === 'number' &&
  typeof value['name'] === 'string' &&
  typeof value['value'] === 'string' &&
  typeof value['isTyped'] === 'boolean';

// readDraft gives the draft kept under a key, or none. What is there was written by
// this app, maybe of an older build, so a draft of another shape is no draft.
export function readDraft(key: string): Draft | undefined {
  let kept: unknown;
  try {
    kept = JSON.parse(window.localStorage.getItem(key) ?? 'null');
  } catch {
    return undefined;
  }
  if (!isObject(kept) || !isObject(kept['lines']) || !Array.isArray(kept['tags'])) return undefined;
  const { name, version, at } = kept;
  if (kept['shape'] !== shape) return undefined;
  if (typeof name !== 'string' || typeof version !== 'number' || typeof at !== 'string') return undefined;
  const lines = { ...newSettings, ...kept['lines'] };
  const shaped = Object.entries(newSettings).every(
    ([part, value]) => Array.isArray(value) === Array.isArray(Reflect.get(lines, part)),
  );
  if (!shaped) return undefined;
  const tags = kept['tags'].filter(isTagLine);
  if (tags.length !== kept['tags'].length) return undefined;
  // It has the parts of lines, each of the kind it has to be, as this app wrote it.
  return { name, tags, lines, version, at };
}

// keepDraft keeps a draft, or forgets it when it is none. A browser that keeps
// nothing, as in a private window that is full, keeps no draft.
export function keepDraft(key: string, draft: Draft | undefined): void {
  try {
    if (draft === undefined) window.localStorage.removeItem(key);
    else window.localStorage.setItem(key, JSON.stringify({ ...draft, shape }));
  } catch {
    // The form still works without it.
  }
}
