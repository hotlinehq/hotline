// The page of one spec, with every version of it.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { getSpecFile, isRefused, listSpecVersions, messageOf } from './api.ts';
import { useAction } from './asking.ts';
import { NoPage } from './nopage.tsx';
import { Icon, Note, Table, Title, focusHere, focusTitle } from './parts.tsx';
import type { Place } from './place.ts';
import type { SpecVersion } from './read.ts';
import { SpecForm } from './specform.tsx';
import { StateOfSpec, dateOf, isWorking, sourceOf, useVersions } from './specstate.tsx';

export function Spec({ place, id }: { place: Place; id: string }): JSX.Element | null {
  const organization = place.organization.id;
  const {
    answer: versions,
    error,
    again,
  } = useVersions(useCallback(() => listSpecVersions(organization, id), [organization, id]));
  // open is the version whose details show, and the newest until the user chooses.
  const [open, setOpen] = useState<string>();
  const [adding, setAdding] = useState(false);

  const latest = versions?.[0];
  if (latest === undefined) {
    if (error === undefined) return null;
    if (isRefused(error, 404) || isRefused(error, 400)) return <NoPage />;
    return (
      <>
        <Title>Spec</Title>
        <Note kind="failed">{messageOf(error)}</Note>
      </>
    );
  }
  const shown = open ?? latest.id;
  return (
    <>
      <div className="head">
        <Title>{latest.specName}</Title>
        {place.isAdmin && !adding && (
          <button
            type="button"
            className="go"
            disabled={isWorking(latest)}
            onClick={() => {
              setAdding(true);
            }}
          >
            {latest.state === 'ready' ? 'New version' : 'Try again'}
          </button>
        )}
      </div>
      {adding && (
        <div className="card" tabIndex={-1} ref={focusHere}>
          <div className="head">
            <h2>Version {latest.state === 'ready' ? latest.number + 1 : latest.number}</h2>
            <button
              type="button"
              className="flat"
              onClick={() => {
                setAdding(false);
                focusTitle();
              }}
            >
              Close
            </button>
          </div>
          <SpecForm
            organization={organization}
            spec={id}
            address={latest.importedFrom ?? ''}
            label="Add the version"
            done={() => {
              setAdding(false);
              setOpen(undefined);
              again();
              focusTitle();
            }}
          />
        </div>
      )}
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      <Table of="versions" names={{ Version: '', State: '', From: 'wide', Made: 'below' }}>
        {(versions ?? []).map((version) => (
          <li key={version.id}>
            <button
              type="button"
              className="row"
              aria-expanded={shown === version.id}
              onClick={() => {
                setOpen(shown === version.id ? '' : version.id);
              }}
            >
              <b>{version.number}</b>
              <StateOfSpec version={version} />
              <span className="wide">{sourceOf(version)}</span>
              <span className="below" data-name="Made">
                {dateOf(version)}
              </span>
              <Icon of="down" />
            </button>
            {shown === version.id && <Details organization={organization} version={version} />}
          </li>
        ))}
      </Table>
    </>
  );
}

function Details({ organization, version }: { organization: string; version: SpecVersion }): JSX.Element {
  const { importedFrom, problems, changes, size } = version;
  return (
    <div className="more">
      {isWorking(version) && <Steps version={version} />}
      {version.state === 'waiting' && <p>Its file did not come, or its upload was not finished.</p>}
      {problems.length > 0 && (
        <Note kind="failed">
          <b>The proxies cannot use it</b>
          <Lines of={problems} />
        </Note>
      )}
      {(importedFrom !== undefined || size > 0) && (
        <dl>
          {importedFrom !== undefined && (
            <div>
              <dt>Imported from</dt>
              <dd>{importedFrom}</dd>
            </div>
          )}
          {size > 0 && (
            <div>
              <dt>Size</dt>
              <dd>{sizeOf(size)}</dd>
            </div>
          )}
        </dl>
      )}
      {changes.length > 0 && (
        <section>
          <h2>What Hotline changed for the proxies</h2>
          <Lines of={changes} />
        </section>
      )}
      {version.state === 'ready' && changes.length === 0 && <p>The proxies use the file just as it came.</p>}
      {size > 0 && <Downloads organization={organization} version={version} />}
    </div>
  );
}

function Steps({ version }: { version: SpecVersion }): JSX.Element {
  const steps = [version.importedFrom === undefined ? 'Upload the file' : 'Get the file', 'Check it', 'Ready'];
  const at = version.state === 'fetching' ? 0 : 1;
  return (
    <ol className="steps">
      {steps.map((step, n) => (
        <li key={step} className={n <= at ? 'reached' : ''} aria-current={n === at ? 'step' : undefined}>
          {step}
        </li>
      ))}
    </ol>
  );
}

function Lines({ of }: { of: readonly string[] }): JSX.Element {
  return (
    <ul className="lines">
      {[...new Set(of)].map((line) => (
        <li key={line}>{line}</li>
      ))}
    </ul>
  );
}

function sizeOf(bytes: number): string {
  const kilobytes = bytes / 1024;
  if (kilobytes < 1024) return `${Math.ceil(kilobytes)} KB`;
  return `${(kilobytes / 1024).toFixed(1)} MB`;
}

function Downloads({ organization, version }: { organization: string; version: SpecVersion }): JSX.Element {
  const { busy, error, run } = useAction();
  const name = `${version.specName}-${version.number}`;
  return (
    <>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts start">
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            run(async () => {
              const file = await getSpecFile(organization, version.id, 'file');
              save(file, `${name}.${await endingOf(file)}`);
            });
          }}
        >
          Download the original
        </button>
        {version.changes.length > 0 && (
          <button
            type="button"
            disabled={busy}
            onClick={() => {
              run(async () => {
                save(await getSpecFile(organization, version.id, 'converted-file'), `${name}-converted.yaml`);
              });
            }}
          >
            Download the converted one
          </button>
        )}
      </div>
    </>
  );
}

// endingOf looks into a file, as the control plane keeps no name of it. A spec that is
// split over several files is a zip archive.
async function endingOf(file: Blob): Promise<string> {
  const start = await file.slice(0, 100).text();
  if (start.startsWith('PK')) return 'zip';
  return start.trimStart().startsWith('{') ? 'json' : 'yaml';
}

function save(file: Blob, name: string): void {
  const link = document.createElement('a');
  link.href = URL.createObjectURL(file);
  link.download = name;
  link.click();
  // The browser begins the download on its own time.
  window.setTimeout(() => {
    URL.revokeObjectURL(link.href);
  }, 60_000);
}
