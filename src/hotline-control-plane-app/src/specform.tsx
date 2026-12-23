// The form that gives a spec its file, from a web address or from the user's
// computer. A new spec and the next version of one both use it.
import { useEffect, useRef, useState } from 'react';
import type { JSX } from 'react';
import {
  Refused,
  checkSpecVersion,
  createSpec,
  listSpecs,
  listSpecVersions,
  isRefused,
  messageOf,
  startSpecVersion,
  uploadSpecFile,
} from './api.ts';
import { Link, go } from './address.tsx';
import { useAction } from './asking.ts';
import { Field, Note, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { SpecVersion } from './read.ts';
import { isWorking } from './specstate.tsx';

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

function wrongSize(bytes: number): string {
  if (bytes === 0) return 'This file is empty.';
  return bytes > maxBytes ? 'This file is larger than 10 MiB.' : '';
}

const nameRule = 'Lower-case letters, digits, dots, dashes and underscores.';

interface Try {
  // before is the latest version there was, none for a name that was free.
  before: SpecVersion | undefined;
  name: string;
  source: string | File;
}

const isNewSince = (before: SpecVersion | undefined, latest: SpecVersion): boolean =>
  latest.id !== before?.id || latest.state !== before.state;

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
  // tried is the last try. It may have gone through although no answer came.
  const [tried, setTried] = useState<Try>();
  const { busy, error, run } = useAction();
  // isHere is false once the user left the form: then its upload still ends, and
  // takes them nowhere.
  const isHere = useRef(false);
  useEffect(() => {
    isHere.current = true;
    return () => {
      isHere.current = false;
    };
  }, []);

  const wrongFile = file === undefined ? '' : wrongSize(file.size);
  const choose = (isAddress: boolean): void => {
    setIsImport(isAddress);
    setFile(undefined);
  };
  const send = async (): Promise<void> => {
    const source = isImport ? url.trim() : file;
    if (source === undefined) return;
    const latest =
      made === undefined
        ? (await listSpecs(organization)).find((each) => each.specName === name)
        : (await listSpecVersions(organization, made))[0];
    // The server says no for certain below 500. Any other failure leaves it open.
    const isUnsure = error !== undefined && !(error instanceof Refused && error.status < 500);
    const isSame = tried?.name === name && tried.source === source;
    if (isUnsure && latest !== undefined && isSame && isNewSince(tried.before, latest)) {
      // A new spec with this name is most likely ours, but another admin may have made
      // it. So its page says how it stands, and nothing is put in the place of its file.
      // With another file or address the server says that the name is taken.
      if (made === undefined || isWorking(latest) || latest.state === 'ready') {
        if (isHere.current) done(latest.specId);
        return;
      }
    }
    setTried({ before: latest, name, source });

    // The file is read first, as it may have changed since it was chosen.
    const content = typeof source === 'string' ? undefined : new Blob([await source.arrayBuffer()]);
    const from = typeof source === 'string' ? source : undefined;
    const { version, uploadUrl } =
      made === undefined
        ? await createSpec(organization, name, from)
        : await startSpecVersion(organization, made, from);
    setMade(version.specId);
    if (uploadUrl !== undefined && content !== undefined) {
      await uploadSpecFile(uploadUrl, content);
      await checkSpecVersion(organization, version.id);
    }
    if (isHere.current) done(version.specId);
  };

  // The control plane tells of a pattern, and this is what it means.
  const isWrong = (place: string): boolean => error instanceof Refused && error.of(place) !== '';
  let wrongName = isWrong('body.name') ? `Begin with a letter or a digit. ${nameRule}` : '';
  if (made === undefined && isRefused(error, 409)) wrongName = messageOf(error);
  const wrongUrl = isWrong('body.from') ? 'The address has to begin with https:// and be public.' : '';
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        if (wrongFile === '') run(send);
      }}
    >
      {spec === undefined && (
        <Field
          label="Name"
          hint={`Such as stripe. ${nameRule}`}
          wrong={wrongName}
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
              choose(true);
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
              choose(false);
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
          wrong={wrongUrl}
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
          wrong={wrongFile}
          type="file"
          accept=".yaml,.yml,.json"
          required
          onClick={(event) => {
            // So the same file can be chosen again after it changed.
            event.currentTarget.value = '';
            setFile(undefined);
          }}
          onChange={(event) => {
            setFile(event.target.files?.[0]);
          }}
        />
      )}
      {error !== undefined && wrongName === '' && wrongUrl === '' && <Note kind="failed">{messageOf(error)}</Note>}
      <div className="acts end">
        <output className="soft">{busy && !isImport && 'Uploading…'}</output>
        <button type="submit" className="go" disabled={busy}>
          {label}
        </button>
      </div>
    </form>
  );
}
