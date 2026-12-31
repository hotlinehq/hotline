// The OTel storages that the proxy configs of an organization share: the
// places, such as OpenTelemetry collectors, that proxies send their records to.
// A change goes at once into each proxy config that uses it. The list, the page
// to add one and the page to change one look as those of the other things.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import {
  changeOtelStorage,
  createOtelStorage,
  deleteOtelStorage,
  getOtelStorage,
  listOtelStorages,
  messageOf,
} from './api.ts';
import { Link, go } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { Field, Note, RowLink, Table, Title } from './parts.tsx';
import type { Place } from './place.ts';
import { OtelStorageFields, Problems } from './proxyconfigform.tsx';
import type { OtelStorage } from './read.ts';
import { WrongLine, otelStorageIn, otelStorageLineOf } from './settings.ts';
import type { ExporterLine } from './settings.ts';

const changedOn = (at: string): string => new Date(at).toLocaleDateString(undefined, { dateStyle: 'medium' });

export function OtelStorages({ place }: { place: Place }): JSX.Element {
  const organization = place.organization.id;
  const { answer: storages, error } = useAsked(
    useCallback(() => listOtelStorages(organization), [organization]),
    30,
  );
  return (
    <>
      <div className="head">
        <Title>OTel storage</Title>
        {place.isAdmin && (
          <Link to={place.of('otel-storages/add')} className="button go">
            Add an OTel storage
          </Link>
        )}
      </div>
      <p className="soft">
        Places that proxies send their records to over OpenTelemetry, such as an OpenTelemetry collector. They are
        shared by <Link to={place.of('proxy-configs')}>proxy configs</Link>. A change goes at once into each proxy
        config that uses it, as a new version, and so to its proxies.
      </p>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {storages !== undefined && (
        <Table of="shared" names={{ Name: '', Address: 'below', 'Records wait in': 'below', Changed: 'below' }}>
          {storages.map((storage) => (
            <OtelStorageRow key={storage.id} place={place} storage={storage} />
          ))}
          {storages.length === 0 && <li className="none">No OTel storage yet.</li>}
        </Table>
      )}
    </>
  );
}

// OtelStorageRow is one line of the list. For an admin it leads to the page that changes it.
function OtelStorageRow({ place, storage }: { place: Place; storage: OtelStorage }): JSX.Element {
  const line = otelStorageLineOf(storage.settings);
  const cells = (
    <>
      <b>{storage.name}</b>
      <span className="below value" data-name="Address">
        {line.endpoint}
      </span>
      <span className="below value" data-name="Records wait in">
        {line.queueFolder}
      </span>
      <span className="below" data-name="Changed">
        {changedOn(storage.changedAt)}
      </span>
    </>
  );
  return (
    <li>
      <RowLink to={place.isAdmin ? place.of(`otel-storages/${storage.id}`) : undefined}>{cells}</RowLink>
    </li>
  );
}

// freeFolder is a folder for the records that wait that no saved OTel storage has, as two
// OTel storages of one proxy may not share one.
function freeFolder(saved: readonly OtelStorage[]): string {
  const taken = new Set(saved.map(({ settings }) => otelStorageLineOf(settings).queueFolder));
  let at = saved.length + 1;
  while (taken.has(`/var/lib/hotline/queue/otel-storage-${at}`)) at++;
  return `/var/lib/hotline/queue/otel-storage-${at}`;
}

export function AddOtelStorage({ place }: { place: Place }): JSX.Element {
  const organization = place.organization.id;
  const { answer: saved, error } = useAsked(
    useCallback(() => listOtelStorages(organization), [organization]),
    30,
  );
  const back = place.of('otel-storages');
  return (
    <>
      <div className="head">
        <Title>Add an OTel storage</Title>
        <Link to={back} className="button flat">
          Close
        </Link>
      </div>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {saved !== undefined && (
        <div className="card">
          <OtelStorageForm
            name=""
            line={otelStorageLineOf({ queueFolder: freeFolder(saved), queueDisk: '1GiB' })}
            back={back}
            save={async (name, settings) => {
              await createOtelStorage(organization, { name, settings });
              go(back);
            }}
          />
        </div>
      )}
    </>
  );
}

export function ChangeOtelStorage({ place, id }: { place: Place; id: string }): JSX.Element {
  const organization = place.organization.id;
  const { answer: storage, error } = useAsked(
    useCallback(() => getOtelStorage(organization, id), [organization, id]),
    3600,
  );
  const back = place.of('otel-storages');
  return (
    <>
      <div className="head">
        <Title>{storage === undefined ? 'OTel storage' : `Change ${storage.name}`}</Title>
        <Link to={back} className="button flat">
          Close
        </Link>
      </div>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {storage !== undefined && <OpenedOtelStorage organization={organization} storage={storage} back={back} />}
    </>
  );
}

// OpenedOtelStorage keeps the version the page opened on, however often the page asks
// again, so that a newer one saved meanwhile refuses the save.
function OpenedOtelStorage({
  organization,
  storage,
  back,
}: {
  organization: string;
  storage: OtelStorage;
  back: string;
}): JSX.Element {
  const [version] = useState(storage.version);
  return (
    <>
      <div className="card">
        <OtelStorageForm
          name={storage.name}
          line={otelStorageLineOf(storage.settings)}
          back={back}
          save={async (name, settings) => {
            await changeOtelStorage(organization, storage.id, { name, settings, version });
            go(back);
          }}
        />
      </div>
      <Confirm
        label="Remove"
        about={storage.name}
        question={`Remove “${storage.name}”?`}
        yes="Remove the OTel storage"
        run={async () => {
          await deleteOtelStorage(organization, storage.id);
          go(back);
        }}
      >
        Only one that no proxy config uses can go.
      </Confirm>
    </>
  );
}

interface OtelStorageFormProps {
  name: string;
  line: ExporterLine;
  save: (name: string, settings: Record<string, unknown>) => Promise<void>;
  back: string;
}

// OtelStorageForm is the name of an OTel storage and the settings of its otlp exporter.
function OtelStorageForm({ name: first, line: start, save, back }: OtelStorageFormProps): JSX.Element {
  const [name, setName] = useState(first);
  const [line, setLine] = useState(start);
  const [wrong, setWrong] = useState('');
  const { busy, error, run } = useAction();
  return (
    <form
      aria-label="OTel storage"
      onSubmit={(event) => {
        event.preventDefault();
        try {
          const settings = otelStorageIn(line);
          setWrong('');
          run(() => save(name.trim(), settings));
        } catch (failure) {
          if (!(failure instanceof WrongLine)) throw failure;
          setWrong(failure.message);
        }
      }}
    >
      {error !== undefined && <Problems error={error} />}
      <Field
        label="Name"
        hint="Only for people, such as Grafana EU."
        value={name}
        maxLength={100}
        required
        onChange={(event) => {
          setName(event.target.value);
        }}
      />
      <OtelStorageFields
        line={line}
        change={(part) => {
          setLine({ ...line, ...part });
        }}
      />
      {wrong !== '' && <Note kind="failed">{wrong}</Note>}
      <div className="acts end">
        <Link to={back} className="button flat">
          Cancel
        </Link>
        <button type="submit" className="go" disabled={busy}>
          Save
        </button>
      </div>
    </form>
  );
}
