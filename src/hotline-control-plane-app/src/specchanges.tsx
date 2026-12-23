// The page with what changed between two versions of a spec.
import { useCallback, useId } from 'react';
import type { JSX } from 'react';
import { isRefused, listSpecDifferences, listSpecVersions, messageOf } from './api.ts';
import { Link, goInstead } from './address.tsx';
import { useAsked } from './asking.ts';
import { NoPage } from './nopage.tsx';
import { Icon, Note, Table, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { SpecDifference, SpecDifferenceList } from './read.ts';

interface SpecChangesProps {
  place: Place;
  spec: string;
  version: string;
  // from is the older version, and the one before when the address has none.
  from: string | undefined;
}

export function SpecChanges({ place, spec, version, from }: SpecChangesProps): JSX.Element | null {
  const organization = place.organization.id;
  const { answer: versions, error } = useAsked(
    useCallback(() => listSpecVersions(organization, spec), [organization, spec]),
    300,
  );
  const picker = useId();
  if (versions === undefined) {
    if (error === undefined) return null;
    if (isRefused(error, 404) || isRefused(error, 400)) return <NoPage />;
    return (
      <>
        <Title>What changed</Title>
        <Note kind="failed">{messageOf(error)}</Note>
      </>
    );
  }
  const newer = versions.find(({ id }) => id === version);
  const choices = versions.filter(({ number }) => newer !== undefined && number < newer.number);
  const older = from === undefined ? choices[0] : choices.find(({ id }) => id === from);
  if (newer === undefined || older === undefined) return <NoPage />;
  return (
    <>
      <div className="head">
        <Title>{`${newer.specName}: version ${newer.number} compared with version ${older.number}`}</Title>
        <Link to={place.of(`specs/${spec}`)} className="button flat">
          All versions
        </Link>
      </div>
      {choices.length > 1 && (
        <div className="against">
          <label htmlFor={picker}>Compare with</label>
          <select
            id={picker}
            value={older.id}
            onChange={(event) => {
              goInstead(place.of(`specs/${spec}/changes/${version}/${event.target.value}`));
            }}
          >
            {choices.map(({ id, number }) => (
              <option key={id} value={id}>
                Version {number}
              </option>
            ))}
          </select>
        </div>
      )}
      <Differences key={older.id} organization={organization} version={version} from={older.id} />
    </>
  );
}

function Differences(props: { organization: string; version: string; from: string }): JSX.Element {
  const { organization, version, from } = props;
  // It is asked for again only after an hour: versions that are ready never change, and to
  // compare large ones is work.
  const { answer, error } = useAsked(
    useCallback(() => listSpecDifferences(organization, version, from), [organization, version, from]),
    3600,
  );
  if (answer === undefined) {
    if (error !== undefined) return <Note kind="failed">{messageOf(error)}</Note>;
    return (
      <output className="wait">
        <b>Comparing the versions…</b>
        <span className="bar" />
        <span className="soft">Large specs can take a few seconds.</span>
      </output>
    );
  }
  const { differences, total } = answer;
  return (
    <>
      <output>
        {summaryOf(answer)}
        {differences.length < total && ` The first ${differences.length.toLocaleString()} are listed.`}
      </output>
      {total > 0 && (
        <Table of="changes" names={{ Breaking: '', Change: '', Before: 'below', Now: 'below', Calls: 'below' }}>
          {differences.map((difference) => (
            <Difference key={keyOf(difference)} difference={difference} />
          ))}
        </Table>
      )}
    </>
  );
}

function summaryOf({ total, breaking }: SpecDifferenceList): string {
  if (total === 0) return 'Nothing changed.';
  const changes = total === 1 ? '1 change' : `${total.toLocaleString()} changes`;
  if (breaking === 0) return `${changes}, none of them breaking.`;
  return `${changes}, ${breaking.toLocaleString()} of them breaking: a program that uses the older version may stop working.`;
}

// keyOf is unique, as the control plane lists equal changes once.
const keyOf = ({ kind, breaking, place, text, before, after }: SpecDifference): string =>
  JSON.stringify([kind, breaking, place, text, before, after]);

function Difference({ difference }: { difference: SpecDifference }): JSX.Element {
  const { breaking, place, text, before, after, calls, callCount } = difference;
  const more = callCount - calls.length;
  return (
    <li className="row">
      {breaking ? (
        <span className="state failed">
          <Icon of="refused" />
          Yes
        </span>
      ) : (
        <span className="soft">No</span>
      )}
      <span>
        {place !== undefined && <b>{place}</b>} {text}
      </span>
      <Value name="Before" of={before} />
      <Value name="Now" of={after} />
      <Value name="Calls" of={[...calls, ...(more > 0 ? [`and ${more.toLocaleString()} more`] : [])].join('\n')} />
    </li>
  );
}

// Value is a value of any length, of which a few lines show at once. One that is empty
// takes no line on a phone.
function Value({ name, of }: { name: string; of: string | undefined }): JSX.Element {
  if (of === undefined || of === '') return <span className="wide" />;
  return (
    <span className="below value" data-name={name}>
      {of}
    </span>
  );
}
