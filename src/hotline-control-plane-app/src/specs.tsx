import { useCallback } from 'react';
import type { JSX } from 'react';
import { listSpecs, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { Note, Table, Title } from './parts.tsx';
import type { Place } from './place.ts';
import { StateOfSpec, dateOf, sourceOf, useVersions } from './specstate.tsx';

export function Specs({ place }: { place: Place }): JSX.Element {
  const { organization } = place;
  const { answer: specs, error } = useVersions(useCallback(() => listSpecs(organization.id), [organization.id]));
  return (
    <>
      <div className="head">
        <Title>Specs</Title>
        {place.isAdmin && (
          <Link to={place.of('specs/add')} className="button go">
            Add a spec
          </Link>
        )}
      </div>
      <p className="soft">
        A spec describes the API of a vendor. Hotline checks here that proxies can use it. They do not get it yet.
      </p>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {specs !== undefined && (
        <Table of="specs" names={{ Name: '', Version: 'below', State: '', From: 'wide', Made: 'below' }}>
          {specs.map((latest) => (
            <li key={latest.specId}>
              <Link to={place.of(`specs/${latest.specId}`)} className="row">
                <b>{latest.specName}</b>
                <span className="below" data-name="Version">
                  {latest.number}
                </span>
                <StateOfSpec version={latest} />
                <span className="wide">{sourceOf(latest)}</span>
                <span className="below" data-name="Made">
                  {dateOf(latest)}
                </span>
              </Link>
            </li>
          ))}
          {specs.length === 0 && <li className="none">No specs yet.</li>}
        </Table>
      )}
    </>
  );
}
