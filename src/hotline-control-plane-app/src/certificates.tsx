// The certificates that the proxy configs of an organization share: files with
// a certificate and its key, on the machine of each proxy. A change goes at once
// into each proxy config that uses it. The list, the page to add one and the page
// to change one look as those of the other things.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import {
  changeCertificate,
  createCertificate,
  deleteCertificate,
  getCertificate,
  listCertificates,
  messageOf,
} from './api.ts';
import { Link, go } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { Confirm } from './confirm.tsx';
import { Field, Note, RowLink, Table, Title } from './parts.tsx';
import type { Place } from './place.ts';
import { Problems } from './proxyconfigform.tsx';
import type { Certificate } from './read.ts';

const changedOn = (at: string): string => new Date(at).toLocaleDateString(undefined, { dateStyle: 'medium' });

export function Certificates({ place }: { place: Place }): JSX.Element {
  const organization = place.organization.id;
  const { answer: certificates, error } = useAsked(
    useCallback(() => listCertificates(organization), [organization]),
    30,
  );
  return (
    <>
      <div className="head">
        <Title>Certificates</Title>
        {place.isAdmin && (
          <Link to={place.of('certificates/add')} className="button go">
            Add a certificate
          </Link>
        )}
      </div>
      <p className="soft">
        Certificates and their keys, files on the machine of each proxy. Listeners use them to read the calls apps make
        with https, and the ledger to sign batches of records. They are shared by{' '}
        <Link to={place.of('proxy-configs')}>proxy configs</Link>. A change goes at once into each proxy config that
        uses it, as a new version, and so to its proxies.
      </p>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {certificates !== undefined && (
        <Table
          of="shared"
          names={{ Name: '', 'File of the certificate': 'below', 'File of its key': 'below', Changed: 'below' }}
        >
          {certificates.map((certificate) => (
            <CertificateRow key={certificate.id} place={place} certificate={certificate} />
          ))}
          {certificates.length === 0 && <li className="none">No certificates yet.</li>}
        </Table>
      )}
    </>
  );
}

// CertificateRow is one line of the list. For an admin it leads to the page that changes it.
function CertificateRow({ place, certificate }: { place: Place; certificate: Certificate }): JSX.Element {
  const cells = (
    <>
      <b>{certificate.name}</b>
      <span className="below value" data-name="File of the certificate">
        {certificate.settings.cert}
      </span>
      <span className="below value" data-name="File of its key">
        {certificate.settings.key}
      </span>
      <span className="below" data-name="Changed">
        {changedOn(certificate.changedAt)}
      </span>
    </>
  );
  return (
    <li>
      <RowLink to={place.isAdmin ? place.of(`certificates/${certificate.id}`) : undefined}>{cells}</RowLink>
    </li>
  );
}

export function AddCertificate({ place }: { place: Place }): JSX.Element {
  const back = place.of('certificates');
  return (
    <>
      <div className="head">
        <Title>Add a certificate</Title>
        <Link to={back} className="button flat">
          Close
        </Link>
      </div>
      <div className="card">
        <CertificateForm
          back={back}
          save={async (name, settings) => {
            await createCertificate(place.organization.id, { name, settings });
            go(back);
          }}
        />
      </div>
    </>
  );
}

export function ChangeCertificate({ place, id }: { place: Place; id: string }): JSX.Element {
  const organization = place.organization.id;
  const { answer: certificate, error } = useAsked(
    useCallback(() => getCertificate(organization, id), [organization, id]),
    3600,
  );
  const back = place.of('certificates');
  return (
    <>
      <div className="head">
        <Title>{certificate === undefined ? 'Certificate' : `Change ${certificate.name}`}</Title>
        <Link to={back} className="button flat">
          Close
        </Link>
      </div>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {certificate !== undefined && (
        <OpenedCertificate organization={organization} certificate={certificate} back={back} />
      )}
    </>
  );
}

// OpenedCertificate keeps the version the page opened on, however often the page asks
// again, so that a newer one saved meanwhile refuses the save.
function OpenedCertificate({
  organization,
  certificate,
  back,
}: {
  organization: string;
  certificate: Certificate;
  back: string;
}): JSX.Element {
  const [version] = useState(certificate.version);
  return (
    <>
      <div className="card">
        <CertificateForm
          certificate={certificate}
          back={back}
          save={async (name, settings) => {
            await changeCertificate(organization, certificate.id, { name, settings, version });
            go(back);
          }}
        />
      </div>
      <Confirm
        label="Remove"
        about={certificate.name}
        question={`Remove “${certificate.name}”?`}
        yes="Remove the certificate"
        run={async () => {
          await deleteCertificate(organization, certificate.id);
          go(back);
        }}
      >
        Only one that no proxy config uses can go.
      </Confirm>
    </>
  );
}

interface CertificateFormProps {
  certificate?: Certificate;
  save: (name: string, settings: { cert: string; key: string }) => Promise<void>;
  back: string;
}

// CertificateForm is the name of a certificate and where each proxy finds its files.
function CertificateForm({ certificate, save, back }: CertificateFormProps): JSX.Element {
  const [name, setName] = useState(certificate?.name ?? '');
  const [cert, setCert] = useState(certificate?.settings.cert ?? '');
  const [key, setKey] = useState(certificate?.settings.key ?? '');
  const { busy, error, run } = useAction();
  return (
    <form
      aria-label="Certificate"
      onSubmit={(event) => {
        event.preventDefault();
        run(() => save(name.trim(), { cert: { file: cert.trim() }, key: { file: key.trim() } }));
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
