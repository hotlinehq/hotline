// The form that gives a spec its file, from a web address or from the user's
// computer. A new spec and the next version of one both use it.
import { useState } from 'react';
import type { JSX } from 'react';
import {
  Refused,
  checkSpecVersion,
  createSpec,
  isRefused,
  messageOf,
  startSpecVersion,
  uploadSpecFile,
} from './api.ts';
import { Link, go } from './address.tsx';
import { useAction } from './asking.ts';
import { Field, Note, Title } from './parts.tsx';
import type { Place } from './place.ts';

export function AddSpec({ place }: { place: Place }): JSX.Element {
  return (
    <>
      <div className="head">
        <Title>Add a spec</Title>
        <Link to={place.of('specs')} className="button flat">
          Close
        </Link>
      </div>
      <div className="card">
        <SpecForm
          organization={place.organization.id}
          label="Add the spec"
          done={(id) => {
            go(place.of(`specs/${id}`));
          }}
        />
      </div>
    </>
  );
}

// maxBytes is the most that the control plane takes.
const maxBytes = 10 * 1024 * 1024;

interface SpecFormProps {
  organization: string;
  // spec is the one to give a file. Without it, the form makes a new one.
  spec?: string;
  // address is what the last file was imported from.
  address?: string;
  label: string;
  // done is told the spec whose file is on its way or here.
  done: (spec: string) => void;
}

export function SpecForm({ organization, spec, address = '', label, done }: SpecFormProps): JSX.Element {
  const [name, setName] = useState('');
  // made is the new spec once there is one. Its file may not have come: then the
  // next try is for the same spec.
  const [made, setMade] = useState(spec);
  const [isImport, setIsImport] = useState(spec === undefined || address !== '');
  const [url, setUrl] = useState(address);
  const [file, setFile] = useState<File>();
  const { busy, error, run } = useAction();

  const isTooLarge = file !== undefined && file.size > maxBytes;
  const send = async (): Promise<void> => {
    const source = isImport ? url.trim() : undefined;
    const { version, uploadUrl } =
      made === undefined
        ? await createSpec(organization, name, source)
        : await startSpecVersion(organization, made, source);
    setMade(version.specId);
    if (uploadUrl !== undefined && file !== undefined) {
      await uploadSpecFile(uploadUrl, file);
      await checkSpecVersion(organization, version.id);
    }
    done(version.specId);
  };

  const isAboutName =
    made === undefined && (isRefused(error, 409) || (error instanceof Refused && error.of('body.name') !== ''));
  const isAboutUrl = isImport && error instanceof Refused && error.of('body.from') !== '';
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        if (isImport || !isTooLarge) run(send);
      }}
    >
      {spec === undefined && (
        <Field
          label="Name"
          hint="Such as stripe. Lower-case letters, digits, dots, dashes and underscores."
          wrong={isAboutName ? messageOf(error) : ''}
          value={name}
          maxLength={100}
          autoCapitalize="none"
          spellCheck={false}
          disabled={made !== undefined}
          required
          onChange={(event) => {
            setName(event.target.value);
          }}
        />
      )}
      <fieldset disabled={busy}>
        <legend>Where is its file?</legend>
        <label className="choice">
          <input
            type="radio"
            name="source"
            checked={isImport}
            onChange={() => {
              setIsImport(true);
            }}
          />
          At a web address
        </label>
        <label className="choice">
          <input
            type="radio"
            name="source"
            checked={!isImport}
            onChange={() => {
              setIsImport(false);
            }}
          />
          On this computer
        </label>
      </fieldset>
      {isImport ? (
        <Field
          key="address"
          label="Web address"
          hint="A public https:// address. The other files it points to come too. Every user of the organization can see it, so it should hold no secret."
          wrong={isAboutUrl ? messageOf(error) : ''}
          type="url"
          value={url}
          maxLength={2000}
          placeholder="https://example.com/openapi.yaml"
          required
          onChange={(event) => {
            setUrl(event.target.value);
          }}
        />
      ) : (
        <Field
          key="file"
          label="File"
          hint="OpenAPI 3.0, 3.1 or 3.2, or AsyncAPI 3, in YAML or JSON, of 10 MiB at most."
          wrong={isTooLarge ? 'This file is larger than 10 MiB.' : ''}
          type="file"
          accept=".yaml,.yml,.json"
          required
          onChange={(event) => {
            setFile(event.target.files?.[0]);
          }}
        />
      )}
      {error !== undefined && !isAboutName && !isAboutUrl && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts end">
        <output className="soft">{busy && !isImport && 'Uploading…'}</output>
        <button type="submit" className="go" disabled={busy}>
          {label}
        </button>
      </div>
    </form>
  );
}
