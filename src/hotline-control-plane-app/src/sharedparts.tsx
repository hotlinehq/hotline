// The collectors and certificates that the proxy configs of an organization
// share. A change goes at once into each proxy config that uses it.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import {
  changeCertificate,
  changeCollector,
  createCertificate,
  createCollector,
  deleteCertificate,
  deleteCollector,
  listCertificates,
  listCollectors,
  messageOf,
} from './api.ts';
import { Link } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { Field, Note, Title } from './parts.tsx';
import type { Place } from './place.ts';
import { CollectorFields, Problems } from './proxyconfigform.tsx';
import type { Certificate, Collector } from './read.ts';
import { WrongLine, collectorIn, collectorLineOf } from './settings.ts';
import type { ExporterLine } from './settings.ts';

export function SharedParts({ place }: { place: Place }): JSX.Element {
  const organization = place.organization.id;
  const collectors = useAsked(
    useCallback(() => listCollectors(organization), [organization]),
    30,
  );
  const certificates = useAsked(
    useCallback(() => listCertificates(organization), [organization]),
    30,
  );
  return (
    <>
      <Title>Collectors and certificates</Title>
      <p className="soft">
        They are shared by <Link to={place.of('proxy-configs')}>proxy configs</Link>. A change goes at once into each
        proxy config that uses it, as a new version, and so to its proxies.
      </p>
      <h2>Collectors</h2>
      <p className="soft">OpenTelemetry collectors that proxies send their records to.</p>
      {collectors.error !== undefined && <Note kind="failed">{messageOf(collectors.error)}</Note>}
      <ul className="parts">
        {(collectors.answer ?? []).map((collector) => (
          <CollectorItem key={collector.id} place={place} collector={collector} done={collectors.again} />
        ))}
        {collectors.answer?.length === 0 && <li className="none">None yet.</li>}
      </ul>
      {place.isAdmin && <AddCollector place={place} saved={collectors.answer ?? []} done={collectors.again} />}
      <h2>Certificates</h2>
      <p className="soft">
        Certificates and their keys, files on the machine of each proxy. Listeners use them to read the calls apps make
        with https, and the ledger to sign batches of records.
      </p>
      {certificates.error !== undefined && <Note kind="failed">{messageOf(certificates.error)}</Note>}
      <ul className="parts">
        {(certificates.answer ?? []).map((certificate) => (
          <CertificateItem key={certificate.id} place={place} certificate={certificate} done={certificates.again} />
        ))}
        {certificates.answer?.length === 0 && <li className="none">None yet.</li>}
      </ul>
      {place.isAdmin && <AddCertificate place={place} done={certificates.again} />}
    </>
  );
}

function CollectorItem({
  place,
  collector,
  done,
}: {
  place: Place;
  collector: Collector;
  done: () => void;
}): JSX.Element {
  // editing is the version the form was opened on, so that a newer one saved
  // meanwhile refuses the save, however often the list refreshes.
  const [editing, setEditing] = useState<number>();
  const line = collectorLineOf(collector.settings);
  if (editing !== undefined)
    return (
      <li className="card">
        <CollectorForm
          name={collector.name}
          line={line}
          save={async (name, settings) => {
            await changeCollector(place.organization.id, collector.id, { name, settings, version: editing });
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
        <b>{collector.name}</b>
        <span className="soft">{line.endpoint}</span>
      </div>
      {place.isAdmin && (
        <div className="acts">
          <button
            type="button"
            aria-label={`Edit ${collector.name}`}
            onClick={() => {
              setEditing(collector.version);
            }}
          >
            Edit
          </button>
          <Confirm
            label="Remove"
            about={collector.name}
            question={`Remove “${collector.name}”?`}
            yes="Remove the collector"
            run={async () => {
              await deleteCollector(place.organization.id, collector.id);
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

// freeFolder is a folder for the records that wait that no saved collector has, as two
// collectors of one proxy may not share one.
function freeFolder(saved: readonly Collector[]): string {
  const taken = new Set(saved.map(({ settings }) => collectorLineOf(settings).queueFolder));
  let at = saved.length + 1;
  while (taken.has(`/var/lib/hotline/queue/collector-${at}`)) at++;
  return `/var/lib/hotline/queue/collector-${at}`;
}

function AddCollector({ place, saved, done }: { place: Place; saved: Collector[]; done: () => void }): JSX.Element {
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
          Add a collector
        </button>
      </div>
    );
  return (
    <div className="card">
      <CollectorForm
        name=""
        line={collectorLineOf({ queueFolder: freeFolder(saved), queueDisk: '1GiB' })}
        save={async (name, settings) => {
          await createCollector(place.organization.id, { name, settings });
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

interface CollectorFormProps {
  name: string;
  line: ExporterLine;
  save: (name: string, settings: Record<string, unknown>) => Promise<void>;
  cancel: () => void;
}

// CollectorForm is the name of a collector and the settings of its otlp exporter.
export function CollectorForm({ name: first, line: start, save, cancel }: CollectorFormProps): JSX.Element {
  const [name, setName] = useState(first);
  const [line, setLine] = useState(start);
  const [wrong, setWrong] = useState('');
  const { busy, error, run } = useAction();
  return (
    <form
      aria-label="Collector"
      onSubmit={(event) => {
        event.preventDefault();
        try {
          const settings = collectorIn(line);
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
      <CollectorFields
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

function CertificateItem({
  place,
  certificate,
  done,
}: {
  place: Place;
  certificate: Certificate;
  done: () => void;
}): JSX.Element {
  // editing is the version the form was opened on, so that a newer one saved
  // meanwhile refuses the save, however often the list refreshes.
  const [editing, setEditing] = useState<number>();
  if (editing !== undefined)
    return (
      <li className="card">
        <CertificateForm
          certificate={certificate}
          save={async (name, settings) => {
            await changeCertificate(place.organization.id, certificate.id, {
              name,
              settings,
              version: editing,
            });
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
        <b>{certificate.name}</b>
        <span className="soft">{certificate.settings.cert}</span>
      </div>
      {place.isAdmin && (
        <div className="acts">
          <button
            type="button"
            aria-label={`Edit ${certificate.name}`}
            onClick={() => {
              setEditing(certificate.version);
            }}
          >
            Edit
          </button>
          <Confirm
            label="Remove"
            about={certificate.name}
            question={`Remove “${certificate.name}”?`}
            yes="Remove the certificate"
            run={async () => {
              await deleteCertificate(place.organization.id, certificate.id);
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

function AddCertificate({ place, done }: { place: Place; done: () => void }): JSX.Element {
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
          Add a certificate
        </button>
      </div>
    );
  return (
    <div className="card">
      <CertificateForm
        save={async (name, settings) => {
          await createCertificate(place.organization.id, { name, settings });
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

interface CertificateFormProps {
  certificate?: Certificate;
  save: (name: string, settings: { cert: string; key: string }) => Promise<void>;
  cancel: () => void;
}

// CertificateForm is the name of a certificate and where each proxy finds its files.
export function CertificateForm({ certificate, save, cancel }: CertificateFormProps): JSX.Element {
  const [name, setName] = useState(certificate?.name ?? '');
  const [cert, setCert] = useState(certificate?.settings.cert ?? '');
  const [key, setKey] = useState(certificate?.settings.key ?? '');
  const { busy, error, run } = useAction();
  return (
    <form
      aria-label="Certificate"
      onSubmit={(event) => {
        event.preventDefault();
        run(() => save(name.trim(), { cert: cert.trim(), key: key.trim() }));
      }}
    >
      {error !== undefined && <Problems error={error} />}
      <Field
        label="Name"
        hint="Only for people, such as Shop authority."
        value={name}
        maxLength={100}
        required
        onChange={(event) => {
          setName(event.target.value);
        }}
      />
      <Field
        label="File of the certificate"
        hint="On the machine of each proxy. The files stay there."
        value={cert}
        placeholder="/etc/hotline/ca.pem"
        required
        onChange={(event) => {
          setCert(event.target.value);
        }}
      />
      <Field
        label="File of its key"
        value={key}
        placeholder="/etc/hotline/ca-key.pem"
        required
        onChange={(event) => {
          setKey(event.target.value);
        }}
      />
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
