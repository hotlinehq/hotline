// The address bar says which page is shown, so that a page can be kept,
// shared and gone back to.
import { useSyncExternalStore } from 'react';
import type { JSX, MouseEvent, ReactNode } from 'react';

const moved = 'hotline:moved';

function onMove(tell: () => void): () => void {
  const events = ['popstate', moved];
  for (const event of events) window.addEventListener(event, tell);
  return () => {
    for (const event of events) window.removeEventListener(event, tell);
  };
}

export function usePath(): string {
  return useSyncExternalStore(onMove, () => window.location.pathname);
}

export function go(path: string): void {
  window.history.pushState(null, '', path);
  window.dispatchEvent(new Event(moved));
  window.scrollTo(0, 0);
}

// goInstead leaves no way back to the page before, which only led here.
export function goInstead(path: string): void {
  window.history.replaceState(null, '', path);
  window.dispatchEvent(new Event(moved));
}

interface LinkProps {
  to: string;
  className?: string;
  current?: boolean;
  children: ReactNode;
}

export function Link({ to, className, current = false, children }: LinkProps): JSX.Element {
  const click = (event: MouseEvent): void => {
    // A click with a key opens another tab, as the browser does it.
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    go(to);
  };
  return (
    <a href={to} className={className} aria-current={current ? 'page' : undefined} onClick={click}>
      {children}
    </a>
  );
}
