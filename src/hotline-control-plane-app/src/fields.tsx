// The fields of a proxy config: one for each kind of value, each of which may also be
// read by the proxy on its machine (Peter, 2026-12-31, config page Q2 and Q3).
import { useEffect, useId, useRef, useState } from 'react';
import type { JSX, KeyboardEvent, ReactNode } from 'react';
import { Icon } from './parts.tsx';
import { nextKey, referenceOf, referenceTo } from './settings.ts';
import type { PairLine, Reference } from './settings.ts';

export interface Option {
  value: string;
  label: string;
}

// Kind says what a field holds, and how it is shown. A default is what the proxy
// takes when the field is empty, shown greyed in it.
export type Kind =
  | { is: 'text'; example?: string }
  | { is: 'number'; byDefault?: number }
  | { is: 'duration'; byDefault: string }
  | { is: 'size'; byDefault?: string }
  | { is: 'choice'; options: readonly Option[]; byDefault: string }
  | { is: 'tick'; on: string }
  | { is: 'chips'; example: string; numbers?: boolean; byDefault?: string }
  | { is: 'ticks'; options: readonly Option[] }
  | { is: 'checklist'; options: readonly string[]; says: (count: number) => string };

interface SettingProps {
  label: string;
  hint?: string;
  // expects says, for a value read on the proxy's machine, what the proxy finds there.
  expects: string;
  kind: Kind;
  value: unknown;
  required?: boolean;
  // change gets undefined when the setting goes, so that the proxy's default holds.
  change: (value: unknown) => void;
}

// SettingField is one field. A small button at the end of its label says where its value
// comes from: typed here, or read from a variable or a file on the proxy's machine.
export function SettingField({
  label,
  hint = '',
  expects,
  kind,
  value,
  required = false,
  change,
}: SettingProps): JSX.Element {
  const id = useId();
  const reference = referenceOf(value);
  // typed is the value as it was typed when the field went to the proxy's machine,
  // and comes back when it is typed here again, while the form stays open.
  const [typed, setTyped] = useState<unknown>(undefined);
  const pick = (from: 'here' | Reference['from']): void => {
    if (from === 'here') change(typed);
    else if (reference === undefined) {
      setTyped(value);
      change(referenceTo({ from, where: '' }));
    } else change(referenceTo({ from, where: reference.where }));
  };
  const isTick = kind.is === 'tick' && reference === undefined;
  const typedField = <Typed id={id} label={label} kind={kind} value={value} required={required} change={change} />;
  return (
    <div className={`field setting${reference === undefined ? '' : ' from'}`}>
      <div className="label">
        {isTick ? (
          typedField
        ) : (
          <label htmlFor={id} id={`${id}-label`}>
            {label}
          </label>
        )}
        <Source label={label} reference={reference} pick={pick} />
      </div>
      {reference === undefined ? (
        !isTick && typedField
      ) : (
        <Where
          id={id}
          label={label}
          described={`${id}-more`}
          reference={reference}
          change={(where) => {
            change(referenceTo({ from: reference.from, where }));
          }}
        />
      )}
      <small id={`${id}-more`} className="soft">
        {reference === undefined ? hint : `${expects} The proxy checks it when it reads it.`}
      </small>
    </div>
  );
}

const sources = [
  { from: 'here', says: 'Type the value here' },
  { from: 'env', says: "Read from a variable on the proxy's machine" },
  { from: 'file', says: "Read from a file on the proxy's machine" },
] as const;

// Source is the button and the menu that pick where a value comes from (Q3).
function Source({
  label,
  reference,
  pick,
}: {
  label: string;
  reference: Reference | undefined;
  pick: (from: 'here' | Reference['from']) => void;
}): JSX.Element {
  const [open, setOpen] = useState(false);
  const menu = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  // close gives the focus back to the button, so the keyboard goes on from there.
  const close = (): void => {
    setOpen(false);
    trigger.current?.focus();
  };
  const now = reference?.from ?? 'here';
  useEffect(() => {
    if (open) menu.current?.querySelector<HTMLButtonElement>('[aria-checked="true"]')?.focus();
  }, [open]);
  const keys = (event: KeyboardEvent<HTMLDivElement>): void => {
    const items = [...(menu.current?.querySelectorAll<HTMLButtonElement>('button') ?? [])];
    const at = items.findIndex((item) => item === document.activeElement);
    if (event.key === 'Tab') {
      setOpen(false);
      return;
    }
    if (event.key === 'Escape') close();
    else if (event.key === 'ArrowDown') items[(at + 1) % items.length]?.focus();
    else if (event.key === 'ArrowUp') items[(at + items.length - 1) % items.length]?.focus();
    else return;
    event.preventDefault();
  };
  const said = sources.find(({ from }) => from === now)?.says ?? '';
  return (
    <span
      className="sourcing"
      onBlur={(event) => {
        // Focus that leaves the button and its menu closes the menu.
        if (!(event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget))) setOpen(false);
      }}
    >
      <button
        ref={trigger}
        type="button"
        className={`flat source${reference === undefined ? '' : ' on'}`}
        title="Value source"
        aria-label={`Value source for ${label}, now: ${said}`}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => {
          setOpen(!open);
        }}
      >
        <Icon of="token" />
      </button>
      {open && (
        <div
          ref={menu}
          role="menu"
          tabIndex={-1}
          className="menu"
          aria-label={`Value source for ${label}`}
          onKeyDown={keys}
        >
          {sources.map(({ from, says }) => (
            <button
              key={from}
              type="button"
              role="menuitemradio"
              aria-checked={from === now}
              onClick={() => {
                close();
                if (from !== now) pick(from);
              }}
            >
              <span aria-hidden="true">{from === now ? '✓' : ''}</span>
              {says}
            </button>
          ))}
        </div>
      )}
    </span>
  );
}

interface TypedProps {
  id: string;
  label: string;
  kind: Kind;
  value: unknown;
  required: boolean;
  change: (value: unknown) => void;
}

const textOf = (value: unknown): string =>
  typeof value === 'string' ? value : typeof value === 'number' ? value.toString() : '';
const orNone = (text: string): string | undefined => (text.trim() === '' ? undefined : text.trim());

// Typed is a field as it is typed in, by its kind.
function Typed({ id, label, kind, value, required, change }: TypedProps): JSX.Element {
  switch (kind.is) {
    case 'text':
      return (
        <input
          id={id}
          value={textOf(value)}
          placeholder={kind.example}
          required={required}
          spellCheck={false}
          onChange={(event) => {
            change(event.target.value === '' ? undefined : event.target.value);
          }}
        />
      );
    case 'number':
      return (
        <input
          id={id}
          type="number"
          min={1}
          step={1}
          value={textOf(value)}
          placeholder={kind.byDefault?.toLocaleString('en')}
          onChange={(event) => {
            change(event.target.value === '' ? undefined : Number(event.target.value));
          }}
        />
      );
    case 'duration':
      return (
        <Amount id={id} label={label} value={value} byDefault={kind.byDefault} units={durations} change={change} />
      );
    case 'size':
      return (
        <Amount id={id} label={label} value={value} byDefault={kind.byDefault ?? ''} units={sizes} change={change} />
      );
    case 'choice':
      return (
        <select
          id={id}
          value={textOf(value)}
          onChange={(event) => {
            change(event.target.value === '' ? undefined : event.target.value);
          }}
        >
          <option value="">{kind.byDefault}</option>
          {withChosen(kind.options, textOf(value)).map((option) => (
            <option key={option.value} value={option.value}>
              {option.label}
            </option>
          ))}
        </select>
      );
    case 'tick':
      return (
        <label className="pick tick">
          <input
            type="checkbox"
            checked={String(value) === kind.on}
            onChange={(event) => {
              change(event.target.checked ? kind.on : undefined);
            }}
          />
          {label}
        </label>
      );
    case 'chips':
      return <Chips id={id} label={label} kind={kind} value={value} change={change} />;
    case 'ticks':
      return <Ticks label={label} options={kind.options} value={value} change={change} />;
    case 'checklist':
      return <Checklist label={label} kind={kind} value={value} change={change} />;
  }
}

// withChosen adds what is chosen to the options, when it is none of them.
export const withChosen = (options: readonly Option[], chosen: string): Option[] =>
  chosen === '' || options.some(({ value }) => value === chosen)
    ? [...options]
    : [...options, { value: chosen, label: chosen }];

const durations: readonly Option[] = [
  { value: 'ms', label: 'milliseconds' },
  { value: 's', label: 'seconds' },
  { value: 'm', label: 'minutes' },
  { value: 'h', label: 'hours' },
];
const sizes: readonly Option[] = ['KiB', 'MiB', 'GiB', 'TiB'].map((unit) => ({ value: unit, label: unit }));

// amountOf splits a value such as 30s or 1GiB into its number and its unit.
function amountOf(text: string, units: readonly Option[]): { number: string; unit: string } | undefined {
  const match = /^(\d+(?:\.\d+)?)([a-zA-Z]+)$/.exec(text.trim());
  if (match === null || !units.some(({ value }) => value === match[2])) return undefined;
  return { number: match[1] ?? '', unit: match[2] ?? '' };
}

// Amount is a number and its unit. A value written another way, such as 1m30s, is
// shown as it is written.
function Amount({
  id,
  label,
  value,
  byDefault,
  units,
  change,
}: {
  id: string;
  label: string;
  value: unknown;
  byDefault: string;
  units: readonly Option[];
  change: (value: unknown) => void;
}): JSX.Element {
  const text = textOf(value);
  const fallback = amountOf(byDefault, units) ?? { number: '', unit: units[1]?.value ?? '' };
  const amount = amountOf(text, units);
  const [unit, setUnit] = useState(amount?.unit ?? fallback.unit);
  if (text !== '' && amount === undefined)
    return (
      <input
        id={id}
        value={text}
        spellCheck={false}
        onChange={(event) => {
          change(orNone(event.target.value));
        }}
      />
    );
  const number = amount?.number ?? '';
  return (
    <div className="amount">
      <input
        id={id}
        type="number"
        min={0}
        step="any"
        value={number}
        placeholder={fallback.number}
        onChange={(event) => {
          change(event.target.value === '' ? undefined : `${event.target.value}${amount?.unit ?? unit}`);
        }}
      />
      <select
        aria-label={`${label}: unit`}
        value={amount?.unit ?? unit}
        onChange={(event) => {
          setUnit(event.target.value);
          if (number !== '') change(`${number}${event.target.value}`);
        }}
      >
        {units.map((each) => (
          <option key={each.value} value={each.value}>
            {each.label}
          </option>
        ))}
      </select>
    </div>
  );
}

const listOf = (value: unknown): unknown[] => (Array.isArray(value) ? value : []);

// Chips is a list of short values, each typed and added with Enter.
function Chips({
  id,
  label,
  kind,
  value,
  change,
}: {
  id: string;
  label: string;
  kind: Extract<Kind, { is: 'chips' }>;
  value: unknown;
  change: (value: unknown) => void;
}): JSX.Element {
  const items = listOf(value).map(textOf);
  const [typing, setTyping] = useState('');
  const add = (): void => {
    const text = typing.trim();
    if (text === '' || items.includes(text)) return;
    const item = kind.numbers === true && /^\d+$/.test(text) ? Number(text) : text;
    change([...listOf(value), item]);
    setTyping('');
  };
  return (
    <div className="chips">
      {items.map((item, at) => (
        <span key={item} className="chip">
          {item}
          <button
            type="button"
            className="flat"
            aria-label={`Remove ${item} from ${label}`}
            onClick={() => {
              change(listOf(value).filter((_, n) => n !== at));
            }}
          >
            <Icon of="close" />
          </button>
        </span>
      ))}
      <input
        id={id}
        value={typing}
        placeholder={
          items.length > 0 || kind.byDefault === undefined
            ? kind.example
            : Array.isArray(value)
              ? `None. ${kind.example}`
              : kind.byDefault
        }
        inputMode={kind.numbers === true ? 'numeric' : undefined}
        spellCheck={false}
        onChange={(event) => {
          setTyping(event.target.value);
        }}
        onKeyDown={(event) => {
          if (event.key !== 'Enter' && event.key !== ',') return;
          event.preventDefault();
          add();
        }}
        onBlur={add}
      />
      {kind.byDefault !== undefined && Array.isArray(value) && items.length === 0 && (
        <button
          type="button"
          className="flat link"
          onClick={() => {
            change(undefined);
          }}
        >
          {`Use ${kind.byDefault}`}
        </button>
      )}
    </div>
  );
}

// Ticks are a few choices that may all hold, all of them when none is written.
function Ticks({
  label,
  options,
  value,
  change,
}: {
  label: string;
  options: readonly Option[];
  value: unknown;
  change: (value: unknown) => void;
}): JSX.Element {
  const chosen = Array.isArray(value) ? value.map(textOf) : options.map((option) => option.value);
  return (
    <fieldset className="ticks" aria-label={label}>
      {options.map((option) => (
        <label key={option.value} className="pick tick">
          <input
            type="checkbox"
            checked={chosen.includes(option.value)}
            // The last one stays: sending nothing is no setting, and none would mean all.
            disabled={chosen.length === 1 && chosen.includes(option.value)}
            onChange={(event) => {
              const now = options
                .map((each) => each.value)
                .filter((each) => (each === option.value ? event.target.checked : chosen.includes(each)));
              change(now.length === options.length ? undefined : now);
            }}
          />
          {option.label}
        </label>
      ))}
    </fieldset>
  );
}

// Checklist is a long list of ticks behind a button that says how many are ticked.
function Checklist({
  label,
  kind,
  value,
  change,
}: {
  label: string;
  kind: Extract<Kind, { is: 'checklist' }>;
  value: unknown;
  change: (value: unknown) => void;
}): JSX.Element {
  const chosen = listOf(value).map(textOf);
  const all = [...kind.options, ...chosen.filter((each) => !kind.options.includes(each))];
  return (
    <details className="checklist">
      <summary>
        {kind.says(chosen.length)} <span className="link">Choose</span>
      </summary>
      <fieldset aria-label={label}>
        {all.map((name) => (
          <label key={name} className="pick tick">
            <input
              type="checkbox"
              checked={chosen.includes(name)}
              onChange={(event) => {
                change(event.target.checked ? [...chosen, name] : chosen.filter((each) => each !== name));
              }}
            />
            <code>{name}</code>
          </label>
        ))}
      </fieldset>
    </details>
  );
}

// Fold holds the rare settings of a card, closed, and says how many of them are set.
export function Fold({ set, children }: { set: number; children: ReactNode }): JSX.Element {
  return (
    <details className="fold">
      <summary>{set === 0 ? 'More settings' : `More settings, ${set.toString()} set`}</summary>
      <div className="fields">{children}</div>
    </details>
  );
}

// countSet counts the settings that are written, of those given.
export const countSet = (...values: unknown[]): number => values.filter((value) => value !== undefined).length;

// Stage is one of the four stages a call goes through in the proxy (Q6), with what it
// still needs on its right.
export function Stage({
  legend,
  status,
  hint,
  children,
}: {
  legend: string;
  status: { done: boolean; says: string };
  hint?: string;
  children: ReactNode;
}): JSX.Element {
  return (
    <fieldset className="stage-of">
      <legend>
        <span>{legend}</span>
        <span className={status.done ? 'done' : 'needs'}>{status.says}</span>
      </legend>
      {hint !== undefined && <small className="soft">{hint}</small>}
      {children}
    </fieldset>
  );
}

// Card is one item of a list, titled by what it is, never by where it stands.
export function Card({
  title,
  remove,
  children,
}: {
  title: string;
  remove: () => void;
  children: ReactNode;
}): JSX.Element {
  return (
    <fieldset className="item" aria-label={title}>
      <div className="title">
        <h3>{title}</h3>
        <button type="button" className="flat" aria-label={`Remove: ${title}`} onClick={remove}>
          Remove
        </button>
      </div>
      {children}
    </fieldset>
  );
}

interface PairsProps {
  label: string;
  // name and value say each row's fields, for those who cannot see them.
  name: { label: string; example: string };
  value: { label: string; example: string };
  add: string;
  // secret says that a value is never written here, only where the proxy finds it,
  // as for a header (Q3).
  secret?: boolean;
  rows: readonly PairLine[];
  change: (rows: PairLine[]) => void;
}

// Pairs are names that people pick, each with its value, as rows with a remove button.
export function Pairs({ label, name, value, add, secret = false, rows, change }: PairsProps): JSX.Element {
  // The value each row had typed before it was read on the machine, to give back
  // when it is typed here again (decision 60).
  const [typed, setTyped] = useState<Readonly<Record<number, unknown>>>({});
  const changed = (key: number, part: Partial<PairLine>): void => {
    change(rows.map((row) => (row.key === key ? { ...row, ...part } : row)));
  };
  return (
    <fieldset className="field pairs" aria-label={label}>
      {rows.length > 0 && <span>{label}</span>}
      {rows.map((row) => {
        const reference = referenceOf(row.value);
        return (
          <div key={row.key} className={`pair${secret ? ' header' : ' valued'}`}>
            <input
              aria-label={name.label}
              placeholder={name.example}
              value={row.name}
              required
              spellCheck={false}
              onChange={(event) => {
                changed(row.key, { name: event.target.value });
              }}
            />
            {secret && (
              <select
                aria-label={`Where the value of ${row.name} is`}
                value={reference?.from ?? 'env'}
                onChange={(event) => {
                  const from = event.target.value === 'file' ? 'file' : 'env';
                  changed(row.key, { value: referenceTo({ from, where: reference?.where ?? '' }) });
                }}
              >
                <option value="env">Read from a variable</option>
                <option value="file">Read from a file</option>
              </select>
            )}
            {reference === undefined ? (
              <input
                aria-label={value.label}
                placeholder={value.example}
                value={textOf(row.value)}
                onChange={(event) => {
                  changed(row.key, { value: event.target.value });
                }}
              />
            ) : (
              <Where
                label={value.label}
                reference={reference}
                tagged={!secret}
                change={(where) => {
                  changed(row.key, { value: referenceTo({ from: reference.from, where }) });
                }}
              />
            )}
            {!secret && (
              <Source
                label={row.name === '' ? value.label : row.name}
                reference={reference}
                pick={(from) => {
                  if (reference === undefined) setTyped({ ...typed, [row.key]: row.value });
                  changed(row.key, {
                    value:
                      from === 'here' ? (typed[row.key] ?? '') : referenceTo({ from, where: reference?.where ?? '' }),
                  });
                }}
              />
            )}
            <button
              type="button"
              aria-label={`Remove ${row.name === '' ? 'the row' : row.name}`}
              onClick={() => {
                change(rows.filter(({ key }) => key !== row.key));
              }}
            >
              <Icon of="close" />
            </button>
          </div>
        );
      })}
      <div>
        <button
          type="button"
          className="flat link"
          onClick={() => {
            change([
              ...rows,
              { key: nextKey(rows), name: '', value: secret ? referenceTo({ from: 'env', where: '' }) : '' },
            ]);
          }}
        >
          {add}
        </button>
      </div>
    </fieldset>
  );
}

// Where is the name of the variable or the path of the file that the proxy reads a
// value from, tagged so that a glance tells it from a value typed here.
function Where({
  id,
  label,
  described,
  reference,
  tagged = true,
  change,
}: {
  id?: string;
  label: string;
  described?: string;
  reference: Reference;
  tagged?: boolean;
  change: (where: string) => void;
}): JSX.Element {
  const isVariable = reference.from === 'env';
  return (
    <div className="where">
      {tagged && <span className="tag">{isVariable ? 'variable' : 'file'}</span>}
      <input
        id={id}
        aria-describedby={described}
        aria-label={`${label}: ${isVariable ? 'name of the variable' : 'path of the file'}`}
        placeholder={isVariable ? 'NAME' : '/etc/hotline/value'}
        value={reference.where}
        required
        spellCheck={false}
        onChange={(event) => {
          change(event.target.value);
        }}
      />
    </div>
  );
}
