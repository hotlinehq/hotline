// The page with the documentation of one version of a spec. The browser makes it from
// the file each time (Peter, 2026-12-23), which can take long, so the page says what it is
// waiting for.
import { useCallback, useEffect, useRef, useState } from 'react';
import type { JSX } from 'react';
import { getSpecVersion, isRefused, messageOf, readSpecFile } from './api.ts';
import { Link } from './address.tsx';
import { useAsked } from './asking.ts';
import { framePath, frameSays } from './frame.ts';
import { NoPage } from './nopage.tsx';
import { Note, Title } from './parts.tsx';
import type { Place } from './place.ts';

export function SpecDocs({ place, id }: { place: Place; id: string }): JSX.Element | null {
  const organization = place.organization.id;
  const { answer: version, error } = useAsked(
    useCallback(() => getSpecVersion(organization, id), [organization, id]),
    300,
  );
  if (version === undefined) {
    if (error === undefined) return null;
    if (isRefused(error, 404) || isRefused(error, 400)) return <NoPage />;
    return (
      <>
        <Title>Documentation</Title>
        <Note kind="failed">{messageOf(error)}</Note>
      </>
    );
  }
  return (
    <>
      <div className="head">
        <Title>{`${version.specName}, version ${version.number}`}</Title>
        <Link to={place.of(`specs/${version.specId}`)} className="button flat">
          All versions
        </Link>
      </div>
      <Documentation organization={organization} version={id} />
    </>
  );
}

// longestStart is how long the frame may take to say that it is ready once it has loaded,
// in milliseconds. It says so at once, unless its script did not arrive.
const longestStart = 3000;

type Stage = 'getting' | 'making' | 'done' | 'failed' | 'stuck';

function Documentation({ organization, version }: { organization: string; version: string }): JSX.Element {
  const frame = useRef<HTMLIFrameElement>(null);
  const isReady = useRef(false);
  const [stage, setStage] = useState<Stage>('getting');
  const [error, setError] = useState<unknown>();

  useEffect(() => {
    let isOver = false;
    const send = async (): Promise<void> => {
      try {
        const file = await readSpecFile(organization, version);
        if (isOver) return;
        setStage('making');
        // The frame has no origin of its own to name here. The app's policy lets it show
        // nothing but our own page.
        frame.current?.contentWindow?.postMessage(file, '*');
      } catch (failure) {
        if (!isOver) setError(failure);
      }
    };
    const hear = ({ source, data }: MessageEvent<unknown>): void => {
      if (source === null || source !== frame.current?.contentWindow) return;
      if (data === frameSays.ready) {
        isReady.current = true;
        void send();
      }
      if (data === frameSays.done) setStage('done');
      if (data === frameSays.failed) setStage('failed');
    };
    window.addEventListener('message', hear);
    return () => {
      isOver = true;
      window.removeEventListener('message', hear);
    };
  }, [organization, version]);

  if (error !== undefined) return <Note kind="failed">{messageOf(error)}</Note>;
  if (stage === 'failed') return <Note kind="failed">The preview could not be made from this file.</Note>;
  if (stage === 'stuck') return <Note kind="failed">The preview did not start. Load the page again.</Note>;
  return (
    <div className="documentation" aria-busy={stage !== 'done'}>
      {stage !== 'done' && (
        <output className="wait">
          <b>{stage === 'getting' ? 'Getting the file…' : 'Generating the preview…'}</b>
          <span className="bar" />
          <span className="soft">A large spec can take a while.</span>
        </output>
      )}
      <iframe
        ref={frame}
        title="Documentation of the API"
        src={framePath}
        onLoad={() => {
          window.setTimeout(() => {
            if (!isReady.current) setStage('stuck');
          }, longestStart);
        }}
        // No allow-same-origin: what is inside is no part of the app.
        sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"
      />
    </div>
  );
}
