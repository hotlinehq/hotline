// The apis of vendors that the integrations of an organization use.
import { useCallback } from 'react';
import type { JSX } from 'react';
import { listApis, listSpecs, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAsked } from './asking.ts';
import { Note, Table, Title } from './parts.tsx';
import type { Place } from './place.ts';

export function Apis({ place }: { place: Place }): JSX.Element {
  const { organization } = place;
  const { answer: apis, error } = useAsked(
    useCallback(() => listApis(organization.id), [organization.id]),
    30,
  );
  const { answer: specs } = useAsked(
    useCallback(() => listSpecs(organization.id), [organization.id]),
    30,
  );
  return (
    <>
      <div className="head">
        <Title>Apis</Title>
        {place.isAdmin && (
          <Link to={place.of('apis/add')} className="button go">
            Add an api
          </Link>
        )}
      </div>
      <p className="soft">An api is one API of a vendor: its host names, and the spec that describes it.</p>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {apis !== undefined && (
        <Table of="vendors" names={{ Name: '', Hosts: 'below', Spec: 'wide', Integrations: '' }}>
          {apis.map((api) => (
            <li key={api.id}>
              <Link to={place.of(`apis/${api.id}`)} className="row">
                <b>{api.name}</b>
                <span className="below">{api.hosts.join(', ')}</span>
                <span className="wide">{specs?.find((spec) => spec.specId === api.specId)?.specName}</span>
                <span>{api.integrationCount.toLocaleString()}</span>
              </Link>
            </li>
          ))}
          {apis.length === 0 && <li className="none">No apis yet.</li>}
        </Table>
      )}
    </>
  );
}
