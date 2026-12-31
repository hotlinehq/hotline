// The OTel storages that the proxy configs of an organization share: the
// places, such as OpenTelemetry collectors, that proxies send their records to.
// A change goes at once into each proxy config that uses it.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { changeOtelStorage, createOtelStorage, deleteOtelStorage, listOtelStorages, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { Field, Note, Title } from './parts.tsx';
import type { Place } from './place.ts';
import { OtelStorageFields, Problems } from './proxyconfigform.tsx';
import type { OtelStorage } from './read.ts';
import { WrongLine, otelStorageIn, otelStorageLineOf } from './settings.ts';
import type { ExporterLine } from './settings.ts';

export function OtelStorages({ place }: { place: Place }): JSX.Element {
  const organization = place.organization.id;
  const storages = useAsked(
    useCallback(() => listOtelStorages(organization), [organization]),
    30,
  );
  return (
    <>
      <Title>OTel storage</Title>
      <p className="soft">
        Places that proxies send their records to over OpenTelemetry, such as an OpenTelemetry collector. They are
        shared by <Link to={place.of('proxy-configs')}>proxy configs</Link>. A change goes at once into each proxy
        config that uses it, as a new version, and so to its proxies.
      </p>
      {storages.error !== undefined && <Note kind="failed">{messageOf(storages.error)}</Note>}
      <ul className="parts">
        {(storages.answer ?? []).map((storage) => (
          <OtelStorageItem key={storage.id} place={place} storage={storage} done={storages.again} />
        ))}
        {storages.answer?.length === 0 && <li className="none">None yet.</li>}
      </ul>
      {place.isAdmin && <AddOtelStorage place={place} saved={storages.answer ?? []} done={storages.again} />}
    </>
  );
}

function OtelStorageItem({
  place,
  storage,
  done,
}: {
  place: Place;
  storage: OtelStorage;
  done: () => void;
}): JSX.Element {
  // editing is the version the form was opened on, so that a newer one saved
  // meanwhile refuses the save, however often the list refreshes.
  const [editing, setEditing] = useState<number>();
  const line = otelStorageLineOf(storage.settings);
  if (editing !== undefined)
    return (
      <li className="card">
        <OtelStorageForm
          name={storage.name}
          line={line}
          save={async (name, settings) => {
            await changeOtelStorage(place.organization.id, storage.id, { name, settings, version: editing });
            setEditing(undefined);
            done();
          }}
          cancel={() => {
            setEditing(undefined);
          }}
        />
      </li>
    );
  return (
    <li className="part">
      <div>
        <b>{storage.name}</b>
        <span className="soft">{line.endpoint}</span>
      </div>
      {place.isAdmin && (
        <div className="acts">
          <button
            type="button"
            aria-label={`Edit ${storage.name}`}
            onClick={() => {
              setEditing(storage.version);
            }}
          >
            Edit
          </button>
          <Confirm
            label="Remove"
            about={storage.name}
            question={`Remove “${storage.name}”?`}
            yes="Remove the OTel storage"
            run={async () => {
              await deleteOtelStorage(place.organization.id, storage.id);
              done();
            }}
          >
            Only one that no proxy config uses can go.
          </Confirm>
        </div>
      )}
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

function AddOtelStorage({ place, saved, done }: { place: Place; saved: OtelStorage[]; done: () => void }): JSX.Element {
  const [adding, setAdding] = useState(false);
  if (!adding)
    return (
      <div>
        <button
          type="button"
          onClick={() => {
            setAdding(true);
          }}
        >
          Add an OTel storage
        </button>
      </div>
    );
  return (
    <div className="card">
      <OtelStorageForm
        name=""
        line={otelStorageLineOf({ queueFolder: freeFolder(saved), queueDisk: '1GiB' })}
        save={async (name, settings) => {
          await createOtelStorage(place.organization.id, { name, settings });
          setAdding(false);
          done();
        }}
        cancel={() => {
          setAdding(false);
        }}
      />
    </div>
  );
}

interface OtelStorageFormProps {
  name: string;
  line: ExporterLine;
  save: (name: string, settings: Record<string, unknown>) => Promise<void>;
  cancel: () => void;
}

// OtelStorageForm is the name of an OTel storage and the settings of its otlp exporter.
function OtelStorageForm({ name: first, line: start, save, cancel }: OtelStorageFormProps): JSX.Element {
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
        <button type="button" className="flat" onClick={cancel}>
          Cancel
        </button>
        <button type="submit" className="go" disabled={busy}>
          Save
        </button>
      </div>
    </form>
  );
}
