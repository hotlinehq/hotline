// The page of one api of a vendor.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { changeApi, deleteApi, getApi, isRefused, listSpecs, messageOf } from './api.ts';
import { Link, go } from './address.tsx';
import { ApiForm } from './apiform.tsx';
import { useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { NoPage } from './nopage.tsx';
import { Note, Title, focusHere, focusTitle } from './parts.tsx';
import type { Place } from './place.ts';

export function ApiPage({ place, id }: { place: Place; id: string }): JSX.Element | null {
  const organization = place.organization.id;
  const {
    answer: api,
    error,
    again,
  } = useAsked(
    useCallback(() => getApi(organization, id), [organization, id]),
    30,
  );
  const { answer: specs } = useAsked(
    useCallback(() => listSpecs(organization), [organization]),
    30,
  );
  const [changing, setChanging] = useState(false);
  // It may have been deleted in the meantime.
  if (isRefused(error, 404) || isRefused(error, 400)) return <NoPage />;
  if (api === undefined) {
    if (error === undefined) return null;
    return (
      <>
        <Title>Api</Title>
        <Note kind="failed">{messageOf(error)}</Note>
      </>
    );
  }
  return (
    <>
      <div className="head">
        <Title>{api.name}</Title>
        {place.isAdmin && !changing && (
          <button
            type="button"
            onClick={() => {
              setChanging(true);
            }}
          >
            Change
          </button>
        )}
      </div>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {changing ? (
        <div className="card" tabIndex={-1} ref={focusHere}>
          <div className="head">
            <h2>Change it</h2>
            <button
              type="button"
              className="flat"
              onClick={() => {
                setChanging(false);
                focusTitle();
              }}
            >
              Close
            </button>
          </div>
          {api.integrationCount > 0 && (
            <Note kind="info">
              It changes for all integrations that use it: {api.integrationCount.toLocaleString()}.
            </Note>
          )}
          <ApiForm
            place={place}
            before={api}
            label="Save"
            save={async (changed) => {
              await changeApi(organization, id, changed);
              setChanging(false);
              again();
              focusTitle();
            }}
          />
        </div>
      ) : (
        <>
          <div className="card">
            <dl>
              <div>
                <dt>Host names</dt>
                <dd>
                  {api.hosts.map((host) => (
                    <div key={host}>{host}</div>
                  ))}
                </dd>
              </div>
              <div>
                <dt>Spec</dt>
                <dd>
                  <Link to={place.of(`specs/${api.specId}`)}>
                    {specs?.find((spec) => spec.specId === api.specId)?.specName ?? 'See the spec'}
                  </Link>
                </dd>
              </div>
              <div>
                <dt>Integrations that use it</dt>
                <dd>{api.integrationCount.toLocaleString()}</dd>
              </div>
            </dl>
          </div>
          {place.isAdmin && api.integrationCount === 0 && (
            <div>
              <Confirm
                label="Delete"
                question={`Delete “${api.name}”?`}
                yes="Delete the api"
                run={async () => {
                  await deleteApi(organization, id);
                  go(place.of('apis'));
                }}
              >
                Its spec stays.
              </Confirm>
            </div>
          )}
        </>
      )}
    </>
  );
}
