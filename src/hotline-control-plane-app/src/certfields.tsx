// Where a certificate is chosen in the form of a proxy config, and where its details are.
// Each place that chooses one leads to its details, and each certificate says what it is
// used for.
import { Fragment, useEffect, useState } from 'react';
import type { JSX } from 'react';
import { Link } from './address.tsx';
import {
  certId,
  isIssued,
  isSameSource,
  keyLeaves,
  needs,
  newCert,
  renamed,
  signing,
  sourceOf,
  usesOf,
} from './certs.ts';
import type { CertKind, Place as Spot } from './certs.ts';
import { Card, Fold, SettingField, Stage, Choice, countSet, moved, storeOptions } from './fields.tsx';
import type { Option } from './fields.tsx';
import { Field, Icon, Note } from './parts.tsx';
import type { Place } from './place.ts';
import type { SecretStore } from './read.ts';
import { isValues, movedTo, referenceOf, referenceTo, valueAt, withValue } from './settings.ts';
import type { PartLine, Reference, SettingLines } from './settings.ts';

// CertBook is what every place that chooses a certificate needs of the form around it.
export interface CertBook {
  lines: SettingLines;
  stores: readonly SecretStore[];
  // change gets the lines as they are then, so that two changes at once both hold.
  change: (next: (now: SettingLines) => Partial<SettingLines>) => void;
  // from is where somebody came from to a certificate, to lead them back.
  from: { key: number; at: Spot } | undefined;
  setFrom: (from: { key: number; at: Spot } | undefined) => void;
}

const nameIn =
  (stores: readonly SecretStore[]) =>
  (id: string): string =>
    stores.find((store) => store.id === id)?.name ?? id;

// goTo takes the keyboard and the eyes to a card of the form, once it is there.
function goTo(id: string, inside = ''): void {
  requestAnimationFrame(() => {
    const card = document.getElementById(id);
    const target = inside === '' ? card : card?.querySelector<HTMLInputElement>(inside);
    card?.scrollIntoView({ block: 'start' });
    target?.focus({ preventScroll: true });
    if (target instanceof HTMLInputElement) target.select();
  });
}

function SpotLink({ at, says }: { at: Spot; says: string }): JSX.Element {
  return (
    <button
      type="button"
      className="flat link"
      onClick={() => {
        goTo(at.id);
      }}
    >
      {says}
    </button>
  );
}

const adding: Record<string, CertKind> = { '+issued': 'issued', '+pair': 'pair' };

interface CertFieldProps {
  book: CertBook;
  // at is the card that the choice stands in.
  at: Spot;
  label: string;
  hint: string;
  // signs says whether the certificate signs others there, or is shown as it is.
  signs: boolean;
  none?: string;
  value: unknown;
  change: (value: unknown) => void;
}

// CertField chooses a certificate, of those that can do what it is for, and says what
// follows from it.
export function CertField({ book, at, label, hint, signs, none = 'None', value, change }: CertFieldProps): JSX.Element {
  const { lines, stores } = book;
  const can = (line: PartLine): boolean => (signs ? !keyLeaves(line) : !isIssued(line));
  const options: Option[] = [
    ...lines.certs
      .filter((line) => can(line) || line.name === value)
      .map((line) => ({ value: line.name, label: `${line.name}, ${sourceOf(line, nameIn(stores))}` })),
    ...(signs && stores.length > 0 ? [{ value: '+issued', label: 'Add one issued by a secret store…' }] : []),
    { value: '+pair', label: 'Add one from files or variables…' },
  ];
  return (
    <>
      <SettingField
        label={label}
        hint={hint}
        expects="Expects the name of a certificate."
        kind={{ is: 'choice', options, byDefault: none }}
        value={value}
        change={(now) => {
          const kind = typeof now === 'string' ? adding[now] : undefined;
          if (kind === undefined) {
            change(now);
            return;
          }
          const line = newCert(kind, lines.certs, stores[0]?.id ?? '');
          book.change(({ certs }) => ({ certs: [...certs, line] }));
          change(line.name);
          book.setFrom({ key: line.key, at });
          goTo(certId(line), 'input');
        }}
      />
      <About book={book} at={at} signs={signs} value={value} />
    </>
  );
}

// About says what follows from the certificate chosen at a place, and leads to its details.
function About({
  book,
  at,
  signs,
  value,
}: Pick<CertFieldProps, 'book' | 'at' | 'signs' | 'value'>): JSX.Element | null {
  const { lines, stores } = book;
  const isRecords = at === signing;
  const line = lines.certs.find(({ name }) => name === value);
  if (line === undefined)
    return isRecords && value === undefined ? (
      <div className="about">
        <Note kind="info">
          Nothing outside proves that the key is yours, so somebody could replace both the records and the key unseen.
        </Note>
      </div>
    ) : null;
  const issuer = valueAt(line.value, ['issued', 'secretStore']);
  const isWrong = signs && keyLeaves(line);
  const hasBackup = line.value['fallback'] !== undefined;
  return (
    <div className="about">
      <Note kind={isWrong ? 'failed' : isIssued(line) && !hasBackup ? 'refused' : 'info'}>
        <p>
          {isIssued(line) ? (
            <AboutIssued
              line={line}
              store={typeof issuer === 'string' ? nameIn(stores)(issuer) : 'the secret store'}
              isRecords={isRecords}
            />
          ) : isWrong ? (
            <b>Its key must never leave the store.</b>
          ) : keyLeaves(line) ? (
            'Its key is read from a secret store.'
          ) : (
            "Its key is on the proxy's machine. It works when every secret store is down."
          )}
        </p>
        <div>
          <button
            type="button"
            className="flat link"
            onClick={() => {
              book.setFrom({ key: line.key, at });
              goTo(certId(line), 'input');
            }}
          >
            {`Change ${line.name}`}
          </button>
        </div>
      </Note>
    </div>
  );
}

function AboutIssued({ line, store, isRecords }: { line: PartLine; store: string; isRecords: boolean }): JSX.Element {
  const backup = line.value['fallback'];
  return (
    <>
      {isRecords ? `${store} vouches for each new key. ` : `${store} signs a certificate for each site. `}
      {`The key it signs with never leaves ${store}. `}
      {typeof backup === 'string' ? (
        `While ${store} is down, ${backup} does it${isRecords ? ', so whoever checks the records must trust that one too' : ''}.`
      ) : (
        <b>{`There is no backup for when ${store} is down.`}</b>
      )}
    </>
  );
}

// Certs are the details of each certificate. Where it is used is chosen in the steps
// above it.
export function Certs({ book, place }: { book: CertBook; place: Place }): JSX.Element {
  const [open, setOpen] = useState(false);
  const { lines, stores, change } = book;
  const add = (kind: CertKind): void => {
    setOpen(false);
    const line = newCert(kind, lines.certs, stores[0]?.id ?? '');
    change(({ certs }) => ({ certs: [...certs, line] }));
    goTo(certId(line), 'input');
  };
  return (
    <Stage legend="Certificates" status={{ done: true, says: lines.certs.length.toLocaleString() }}>
      <small className="soft">
        The details of each certificate. Where it is used is chosen in the steps above. Each comes from files or
        variables on the proxy&apos;s machine, or from a <Link to={place.of('secret-stores')}>secret store</Link>.
      </small>
      {lines.certs.map((line) => (
        <CertCard key={line.key} book={book} line={line} />
      ))}
      <div className="adding">
        <button
          type="button"
          aria-expanded={open}
          onClick={() => {
            setOpen(!open);
          }}
        >
          Add a certificate <Icon of="down" />
        </button>
        {open && (
          <div className="menu kinds" aria-label="Kinds of certificate">
            <button
              type="button"
              onClick={() => {
                add('pair');
              }}
            >
              <b>A certificate and its key</b>
              <small className="soft">Read from files, variables or a secret store.</small>
            </button>
            {stores.length > 0 && (
              <button
                type="button"
                onClick={() => {
                  add('issued');
                }}
              >
                <b>Issued by a secret store</b>
                <small className="soft">
                  The store signs, for the sites apps call or for records. The key it signs with never leaves it.
                </small>
              </button>
            )}
          </div>
        )}
      </div>
    </Stage>
  );
}

function CertCard({ book, line }: { book: CertBook; line: PartLine }): JSX.Element {
  const { lines, change, from, setFrom } = book;
  const [isStuck, setStuck] = useState(false);
  const uses = usesOf(line.name, lines);
  const signs = uses.some((use) => use.signs);
  const set = (value: PartLine['value']): void => {
    change(({ certs }) => ({ certs: certs.map((each) => (each.key === line.key ? { ...each, value } : each)) }));
  };
  return (
    <Card
      id={certId(line)}
      title={line.name}
      about={
        <small className="soft">
          {uses.length === 0 ? 'Not used yet' : 'Used for '}
          {uses.map(({ at, what }, n) => (
            <Fragment key={`${at.id} ${what}`}>
              {n > 0 && ', '}
              <SpotLink at={at} says={what} />
            </Fragment>
          ))}
        </small>
      }
      remove={() => {
        if (uses.length > 0) setStuck(true);
        else change(({ certs }) => ({ certs: certs.filter(({ key }) => key !== line.key) }));
      }}
    >
      {isStuck && uses.length > 0 && (
        <Note kind="refused">
          {`Cannot go while it is used for ${uses.map(({ what }) => what).join(', ')}. Pick another one there first.`}
        </Note>
      )}
      {signs && keyLeaves(line) && (
        <Note kind="failed">
          {`${line.name} signs other certificates, so its key must never leave the store. Let the store issue them, or read the key from a file or a variable.`}
        </Note>
      )}
      {from?.key === line.key && (
        <div>
          <button
            type="button"
            className="flat link"
            onClick={() => {
              setFrom(undefined);
              goTo(from.at.id);
            }}
          >
            {`Back to ${from.at.title}`}
          </button>
        </div>
      )}
      {isIssued(line) ? (
        <IssuedFields
          book={book}
          line={line}
          set={set}
          isRecords={uses.length > 0 && uses.every(({ at }) => at === signing)}
        />
      ) : (
        <PairFields book={book} line={line} set={set} />
      )}
    </Card>
  );
}

// NameField gives a certificate a name of its own. What names it follows, so a name that
// another one has is not taken over: the two would become one.
function NameField({ book, line }: { book: CertBook; line: PartLine }): JSX.Element {
  const { change, lines } = book;
  const { key, name } = line;
  const [typed, setTyped] = useState(name);
  const wanted = typed.trim();
  const isTaken = lines.certs.some((other) => other.key !== key && other.name === wanted);
  const wrong = isTaken ? 'Another certificate has this name.' : '';
  useEffect(() => {
    if (wanted !== '' && wanted !== name && !isTaken) change((now) => renamed(now, key, wanted));
  }, [change, isTaken, key, name, wanted]);
  return (
    <Field
      label="Name"
      ref={(input) => input?.setCustomValidity(wrong)}
      value={typed}
      wrong={wrong}
      required
      spellCheck={false}
      onChange={(event) => {
        setTyped(event.target.value);
      }}
    />
  );
}

interface CertFieldsProps {
  book: CertBook;
  line: PartLine;
  set: (value: PartLine['value']) => void;
}

// leadsTo says whether the backups of a certificate come to another one, which would make
// a circle of them.
function leadsTo(from: PartLine, to: PartLine, certs: readonly PartLine[]): boolean {
  const seen = new Set<number>();
  for (let at: PartLine | undefined = from; at !== undefined && !seen.has(at.key);) {
    if (at.key === to.key) return true;
    seen.add(at.key);
    const next: unknown = at.value['fallback'];
    at = certs.find(({ name }) => name === next);
  }
  return false;
}

// IssuedFields are those of certificates that a secret store issues, one for each site or
// key.
function IssuedFields({ book, line, set, isRecords }: CertFieldsProps & { isRecords: boolean }): JSX.Element {
  const { lines, stores } = book;
  const at = (name: string): unknown => valueAt(line.value, ['issued', name]);
  const put = (name: string, value: unknown): void => {
    // An empty text stays, as each of them is needed, and so does a value that the
    // proxy reads from elsewhere.
    set({
      ...line.value,
      issued: Object.fromEntries(issuedFields.map((each) => [each, (each === name ? value : at(each)) ?? ''])),
    });
  };
  const named = at('secretStore');
  const store = typeof named === 'string' ? named : '';
  const mount = at('pkiMount');
  const backup = lines.certs.find(({ name }) => name === line.value['fallback']);
  const backups = lines.certs
    .filter((other) => other === backup || (!keyLeaves(other) && !leadsTo(other, line, lines.certs)))
    .map((other) => ({ value: other.name, label: `${other.name}, ${sourceOf(other, nameIn(stores))}` }));
  const storeName = nameIn(stores)(store);
  const engine = (
    <SettingField
      label="Path of the certificate engine"
      hint={
        isRecords
          ? 'OpenBao needs a CEL role for signing records, so this ends in /cel. Your OpenBao admin has it.'
          : 'Your OpenBao admin has it.'
      }
      expects="The path."
      kind={{ is: 'text', example: isRecords ? 'pki/cel' : 'pki' }}
      value={mount}
      required
      change={(path) => {
        put('pkiMount', path);
      }}
    />
  );
  return (
    <>
      <div className="fields">
        <NameField book={book} line={line} />
        {isValues(named) ? (
          // Only an API writes this. The form does not offer it, as it could not tell
          // which stores the proxy then needs.
          <SettingField
            label="Issued by"
            hint="The key it signs with stays in the store."
            expects="The ID of the secret store."
            kind={{ is: 'choice', options: storeOptions(stores), byDefault: 'Pick a secret store' }}
            value={named}
            change={(id) => {
              // Typed here again, it is the first store until another one is picked.
              put('secretStore', id ?? stores[0]?.id);
            }}
          />
        ) : (
          <Choice
            label="Issued by"
            hint="The key it signs with stays in the store."
            value={store}
            options={storeOptions(stores)}
            change={(id) => {
              put('secretStore', id);
            }}
          />
        )}
        <SettingField
          label="Role in the store"
          hint={`${isRecords ? 'Lets it issue for signing records only.' : 'Says which sites it may issue for.'} Your OpenBao admin has it.`}
          expects="The role."
          kind={{ is: 'text', example: 'vendor-hosts' }}
          value={at('pkiRole')}
          required
          change={(role) => {
            put('pkiRole', role);
          }}
        />
        {isRecords && engine}
        <Choice
          label="When the store is down, sign with"
          hint={
            backup === undefined
              ? ''
              : 'Must be an authority, a certificate that can sign others, and trusted like this one.'
          }
          value={backup?.name ?? ''}
          options={[{ value: '', label: isRecords ? 'Nothing' : 'Nothing: calls to new sites fail' }, ...backups]}
          change={(name) => {
            set(withValue(line.value, ['fallback'], name === '' ? undefined : name));
          }}
        />
      </div>
      {backup !== undefined && needs(backup, store) && (
        <Note kind="refused">
          {`${backup.name} needs ${storeName} too, so it is no backup while ${storeName} is down. Files or another store are safer.`}
        </Note>
      )}
      {!isRecords && <Fold set={countSet(mount === 'pki' ? undefined : mount)}>{engine}</Fold>}
    </>
  );
}

const issuedFields = ['secretStore', 'pkiMount', 'pkiRole'];

type Half = 'cert' | 'key';
const halves: readonly Half[] = ['cert', 'key'];

const nowhere: Reference = { from: 'file', where: '' };

// PairFields are those of a certificate and its key: where the proxy reads both, or each.
function PairFields({ book, line, set }: CertFieldsProps): JSX.Element {
  const { stores } = book;
  const at = { cert: referenceOf(line.value['cert']) ?? nowhere, key: referenceOf(line.value['key']) ?? nowhere };
  const [isSplit, setSplit] = useState(!isSameSource(at.cert, at.key));
  const write = (now: Partial<Record<Half, Reference>>): void => {
    const both = { ...at, ...now };
    set({ ...line.value, cert: referenceTo(both.cert), key: referenceTo(both.key) });
  };
  const sourceOptions: Option[] = [
    { value: 'file', label: 'Files' },
    { value: 'env', label: 'Variables' },
    ...stores.map(({ id, name }) => ({ value: id, label: `Secret store ${name}` })),
  ];
  // move reads some halves from another place, where a store calls them cert and key.
  const move = (to: string, parts: readonly Half[]): void => {
    const from = to === 'file' || to === 'env' ? to : 'secretStore';
    write(
      Object.fromEntries(
        parts.map((part) => {
          const reference = movedTo(from, at[part], to);
          return [part, reference.from === 'secretStore' ? { ...reference, field: part } : reference];
        }),
      ),
    );
  };
  const source = (label: string, parts: readonly Half[]): JSX.Element => {
    const reference = at[parts[0] ?? 'cert'];
    return (
      <Choice
        label={label}
        value={reference.from === 'secretStore' ? reference.store : reference.from}
        options={sourceOptions}
        change={(to) => {
          move(to, parts);
        }}
      />
    );
  };
  return (
    <>
      <div className="fields">
        <NameField book={book} line={line} />
        {source(isSplit ? 'Read the certificate from' : 'Read from', isSplit ? ['cert'] : halves)}
      </div>
      <PlaceFields at={at} parts={isSplit ? ['cert'] : halves} write={write} />
      {isSplit && (
        <>
          <div className="fields">{source('Read its key from', ['key'])}</div>
          <PlaceFields at={at} parts={['key']} write={write} />
        </>
      )}
      <div>
        <button
          type="button"
          className="flat link"
          onClick={() => {
            setSplit(!isSplit);
            // One place for both is the one of the certificate.
            if (isSplit && !isSameSource(at.cert, at.key))
              write({
                key: at.cert.from === 'secretStore' ? { ...at.cert, field: 'key' } : { from: at.cert.from, where: '' },
              });
          }}
        >
          {isSplit ? 'Read both from the same place' : 'Read the key from somewhere else'}
        </button>
      </div>
    </>
  );
}

const nouns: Record<Half, string> = { cert: 'the certificate', key: 'its key' };

// PlaceFields say where in the place they are read from the halves of a certificate are:
// a file or a variable for each, or one secret of a store with a field for each.
function PlaceFields({
  at,
  parts,
  write,
}: {
  at: Record<Half, Reference>;
  parts: readonly Half[];
  write: (now: Partial<Record<Half, Reference>>) => void;
}): JSX.Element {
  const first = at[parts[0] ?? 'cert'];
  return (
    <div className="fields">
      {first.from === 'secretStore' && (
        <Field
          label={parts.length > 1 ? 'Path of the secret' : `Path of ${nouns[parts[0] ?? 'cert']}`}
          hint={moved}
          value={first.path}
          placeholder="secret/hotline/proxy"
          required
          spellCheck={false}
          onChange={(event) => {
            const path = event.target.value;
            write(
              Object.fromEntries(
                parts.map((part) => {
                  const reference = at[part];
                  return [part, reference.from === 'secretStore' ? { ...reference, path } : reference];
                }),
              ),
            );
          }}
        />
      )}
      {parts.map((part) => {
        const reference = at[part];
        if (reference.from === 'secretStore')
          return (
            <Field
              key={part}
              label={`Field with ${nouns[part]}`}
              value={reference.field}
              placeholder={part}
              required
              spellCheck={false}
              onChange={(event) => {
                write({ [part]: { ...reference, field: event.target.value } });
              }}
            />
          );
        const isVariable = reference.from === 'env';
        return (
          <Field
            key={part}
            label={isVariable ? `Variable with ${nouns[part]}` : `File of ${nouns[part]}`}
            hint="On the proxy's machine."
            value={reference.where}
            placeholder={
              isVariable
                ? `PROXY_${part.toUpperCase()}`
                : part === 'cert'
                  ? '/etc/hotline/ca.pem'
                  : '/etc/hotline/ca-key.pem'
            }
            required
            spellCheck={false}
            onChange={(event) => {
              write({ [part]: { ...reference, where: event.target.value } });
            }}
          />
        );
      })}
    </div>
  );
}
