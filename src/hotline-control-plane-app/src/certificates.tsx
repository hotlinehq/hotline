// The certificates that the proxy configs of an organization share: files with
// a certificate and its key, on the machine of each proxy. A change goes at once
// into each proxy config that uses it.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { changeCertificate, createCertificate, deleteCertificate, listCertificates, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { Field, Note, Title } from './parts.tsx';
import type { Place } from './place.ts';
import { Problems } from './proxyconfigform.tsx';
import type { Certificate } from './read.ts';

export function Certificates({ place }: { place: Place }): JSX.Element {
  const organization = place.organization.id;
  const certificates = useAsked(
    useCallback(() => listCertificates(organization), [organization]),
    30,
  );
  return (
    <>
      <Title>Certificates</Title>
      <p className="soft">
        Certificates and their keys, files on the machine of each proxy. Listeners use them to read the calls apps make
        with https, and the ledger to sign batches of records. They are shared by{' '}
        <Link to={place.of('proxy-configs')}>proxy configs</Link>. A change goes at once into each proxy config that
        uses it, as a new version, and so to its proxies.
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
function CertificateForm({ certificate, save, cancel }: CertificateFormProps): JSX.Element {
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
