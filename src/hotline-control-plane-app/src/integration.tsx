// The page of one integration.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { changeIntegration, deleteIntegration, getIntegration, isRefused, listApis, messageOf } from './api.ts';
import { Link, go } from './address.tsx';
import { useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { IntegrationForm } from './integrationform.tsx';
import { NoPage } from './nopage.tsx';
import { Copied, Note, Table, TagList, Title, focusHere, focusTitle } from './parts.tsx';
import type { Place } from './place.ts';

export function Integration({ place, id }: { place: Place; id: string }): JSX.Element | null {
  const organization = place.organization.id;
  const {
    answer: integration,
    error,
    again,
  } = useAsked(
    useCallback(() => getIntegration(organization, id), [organization, id]),
    30,
  );
  const { answer: apis } = useAsked(
    useCallback(() => listApis(organization), [organization]),
    30,
  );
  const [changing, setChanging] = useState(false);
  // It may have been deleted in the meantime.
  if (isRefused(error, 404) || isRefused(error, 400)) return <NoPage />;
  if (integration === undefined) {
    if (error === undefined) return null;
    return (
      <>
        <Title>Integration</Title>
        <Note kind="failed">{messageOf(error)}</Note>
      </>
    );
  }
  return (
    <>
      <div className="head">
        <Title>{integration.name}</Title>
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
          <IntegrationForm
            place={place}
            before={integration}
            label="Save"
            save={async (changed) => {
              await changeIntegration(organization, id, changed);
              setChanging(false);
              again();
              focusTitle();
            }}
          />
        </div>
      ) : (
        <>
          <div className="card">
            <h2>Integration ID</h2>
            <Copied label="the integration ID" text={integration.id} />
            <p className="soft">
              The app sends it as the user name of the proxy, so that the proxy knows whose call it is. Proxies do not
              get integrations yet: until then such a call passes as before. Put the address of your proxy in the place
              of localhost:8080.
            </p>
            <Copied label="the proxy setting" text={`HTTPS_PROXY=http://${integration.id}:x@localhost:8080`} />
          </div>
          <Table of="apis" names={{ Api: '', Hosts: '' }}>
            {apis
              ?.filter((api) => integration.apiIds.includes(api.id))
              .map((api) => (
                <li key={api.id}>
                  <Link to={place.of(`apis/${api.id}`)} className="row">
                    <b>{api.name}</b>
                    <span>{api.hosts.join(', ')}</span>
                  </Link>
                </li>
              ))}
          </Table>
          <dl>
            <div>
              <dt>Proxies that know it</dt>
              <dd>
                <TagList tags={integration.tags} none="Every proxy" />
              </dd>
            </div>
            <div>
              <dt>Added</dt>
              <dd>{new Date(integration.createdAt).toLocaleString()}</dd>
            </div>
          </dl>
          {place.isAdmin && (
            <div>
              <Confirm
                label="Delete"
                question={`Delete “${integration.name}”?`}
                yes="Delete the integration"
                run={async () => {
                  await deleteIntegration(organization, id);
                  go(place.of('integrations'));
                }}
              >
                Its ID stops to work and never comes back. If you add the customer again, its app needs the new ID.
              </Confirm>
            </div>
          )}
        </>
      )}
    </>
  );
}
