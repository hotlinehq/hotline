// The documentation of a spec, made by Redoc. It runs in a frame that is closed off
// from the app (Peter, 2026-12-23), as the spec comes from a vendor and Redoc is not our
// code: it has no session, and can load nothing from elsewhere.
import { createRoot } from 'react-dom/client';
import { RedocStandalone } from 'redoc';
import '@fontsource-variable/noto-sans';
import './documentation.css';
import { framePath, frameSays } from './frame.ts';

const place = document.querySelector('#documentation');
if (place === null) throw new Error('the page has no place for the documentation');

const tell = (says: string): void => {
  // The frame has no origin of its own, and what it says is no secret.
  window.parent.postMessage(says, '*');
};

const root = createRoot(place, {
  onUncaughtError: (error) => {
    console.error(error);
    tell(frameSays.failed);
  },
});

window.addEventListener('message', ({ source, data }: MessageEvent<unknown>) => {
  if (source !== window.parent || typeof data !== 'string') return;
  root.render(
    <RedocStandalone
      spec={data}
      basePath={framePath}
      onLoaded={(error) => {
        tell(error === undefined ? frameSays.done : frameSays.failed);
      }}
      options={{
        disableTelemetry: true,
        hideDownloadButtons: true,
        layout: 'stacked',
        navigation: { actions: { hide: true } },
        codeSamples: { languages: [] },
      }}
    />,
  );
});

// A link to elsewhere opens beside the app and not in the frame, where nothing from
// elsewhere may show. One without a host means the vendor's site, whose address the spec
// does not say, so it leads nowhere.
document.addEventListener(
  'click',
  (event) => {
    const link = event.target instanceof Element ? event.target.closest('a') : null;
    if (link === null || !/^https?:/.test(link.protocol)) return;
    if (link.host === window.location.host) {
      if (!link.pathname.startsWith(framePath)) event.preventDefault();
      return;
    }
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
  },
  true,
);

tell(frameSays.ready);
