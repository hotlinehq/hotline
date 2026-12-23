import { inOrder } from './parts.tsx';
import type { Tags } from './read.ts';

// quoted makes a word a shell takes as it is, whatever is in it: another
// admin wrote the tags, and this one runs the command.
export function quoted(word: string): string {
  return /^[\w@%+=:,./-]+$/.test(word) ? word : `'${word.replaceAll("'", `'\\''`)}'`;
}

// startCommand starts a proxy that connects with the token in the file
// "token", and has the tags the token asks for.
export function startCommand(server: string, tags: Tags): string {
  return [
    'hotline-proxy run',
    `--opamp-server ${quoted(server)}`,
    '--opamp-token-file token',
    ...inOrder(tags).map((tag) => `--opamp-tag ${quoted(tag)}`),
  ].join(' \\\n  ');
}

// callCommand calls the API with the key in the file "api-key". The key is no
// part of the command, where other users of the machine could see it.
export function callCommand(url: string): string {
  return `printf 'Authorization: Bearer %s' "$(cat api-key)" |\n  curl -H @- ${quoted(url)}`;
}

const kept = 'hotline.opamp-server';

// serverAddress is where proxies connect when the control plane was not told:
// what an admin typed in this browser before, or else a guess from the address
// of this page. The control plane listens for proxies on a port of its own.
export function serverAddress(): string {
  const guess = `${window.location.protocol === 'https:' ? 'wss' : 'ws'}://${window.location.hostname}:4320/v1/opamp`;
  try {
    return window.localStorage.getItem(kept) ?? guess;
  } catch {
    return guess;
  }
}

export function keepServerAddress(server: string): void {
  try {
    window.localStorage.setItem(kept, server);
  } catch {
    // A browser that keeps nothing asks again next time.
  }
}
