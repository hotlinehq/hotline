// The page of one spec, with every version of it.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { checkSpecVersion, createSpecDownloadLink, isRefused, listSpecVersions, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAction } from './asking.ts';
import { NoPage } from './nopage.tsx';
import { Icon, Note, Table, Title, focusHere, focusTitle } from './parts.tsx';
import type { Place } from './place.ts';
import type { SpecFile, SpecVersion } from './read.ts';
import { SpecForm } from './specform.tsx';
import { StateOfSpec, dateOf, isWorking, sourceOf, useVersions, wordsOf } from './specstate.tsx';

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
      <output className="unseen">
        Version {latest.number}: {wordsOf(latest)}
      </output>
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
            {shown === version.id && (
              <Details
                organization={organization}
                documentation={place.of(`specs/${id}/documentation/${version.id}`)}
                changes={
                  version.number > 1 && version.state === 'ready'
                    ? place.of(`specs/${id}/changes/${version.id}`)
                    : undefined
                }
                version={version}
                recheck={
                  place.isAdmin && version.id === latest.id
                    ? async () => {
                        await checkSpecVersion(organization, version.id);
                        again();
                        focusTitle();
                      }
                    : undefined
                }
              />
            )}
          </li>
        ))}
      </Table>
    </>
  );
}

interface DetailsProps {
  organization: string;
  // documentation is the address of the page with it.
  documentation: string;
  // changes is the address of the page with what changed since the version before.
  changes: string | undefined;
  version: SpecVersion;
  // recheck has the version checked again. Only an admin may, and only the latest.
  recheck: (() => Promise<void>) | undefined;
}

function Details({ organization, documentation, changes: changesPage, version, recheck }: DetailsProps): JSX.Element {
  const { importedFrom, problems, changes, size } = version;
  const { busy, error, run } = useAction();
  const isStuck = version.state === 'waiting' || version.state === 'failed';
  return (
    <div className="more">
      {isWorking(version) && <Steps version={version} />}
      {version.state === 'waiting' && (
        <p>{size > 0 ? 'Its file is here, and nobody asked for the check yet.' : 'Its file did not come.'}</p>
      )}
      {problems.length > 0 && (
        // No alert, as it can be long: the state above is what a screen reader says.
        <div className="note failed">
          <Icon of="failed" />
          <div>
            <b>
              {importedFrom !== undefined && size === 0
                ? 'The file could not be imported'
                : 'The proxies cannot use it'}
            </b>
            <Lines of={problems} />
          </div>
        </div>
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
      {version.state === 'ready' && changes.length === 0 && <p>Nothing had to change for the proxies.</p>}
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {isStuck && size > 0 && recheck !== undefined && (
        <div className="acts start">
          <button
            type="button"
            disabled={busy}
            onClick={() => {
              run(recheck);
            }}
          >
            {version.state === 'waiting' ? 'Check it' : 'Check it again'}
          </button>
        </div>
      )}
      {size > 0 && (
        <div className="acts start">
          <Link to={documentation} className="button">
            See the documentation
          </Link>
          {changesPage !== undefined && (
            <Link to={changesPage} className="button">
              What changed
            </Link>
          )}
          <Downloads organization={organization} version={version} />
        </div>
      )}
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
  const download = (file: SpecFile): void => {
    run(async () => {
      const link = document.createElement('a');
      link.href = (await createSpecDownloadLink(organization, version.id, file)).url;
      // The reply names the file.
      link.download = '';
      link.click();
    });
  };
  return (
    <>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      <button
        type="button"
        disabled={busy}
        onClick={() => {
          download('original');
        }}
      >
        Download the original
      </button>
      {version.changes.length > 0 && (
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            download('converted');
          }}
        >
          Download the converted one
        </button>
      )}
    </>
  );
}
