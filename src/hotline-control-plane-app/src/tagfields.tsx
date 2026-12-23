// The lines of a form in which a user gives tags to something.
import type { JSX } from 'react';
import { Icon } from './parts.tsx';
import type { Tags } from './read.ts';

export interface TagLine {
  // key tells the lines apart while their text changes.
  key: number;
  name: string;
  value: string;
  // isTyped is false while the tag is as it was saved. A program may have saved
  // spaces in it, and those stay.
  isTyped: boolean;
}

const empty = (key: number): TagLine => ({ key, name: '', value: '', isTyped: true });

// linesOf has a line for each tag, and an empty one when there is none.
export function linesOf(tags: Tags): TagLine[] {
  const lines = Object.entries(tags).map(([name, value], key) => ({ key, name, value, isTyped: false }));
  return lines.length === 0 ? [empty(0)] : lines;
}

// tagOf is a line without the spaces somebody typed around it.
const tagOf = ({ name, value, isTyped }: TagLine): readonly [string, string] =>
  isTyped ? [name.trim(), value.trim()] : [name, value];

// tagsIn are the tags of the lines that are not empty.
export function tagsIn(lines: readonly TagLine[]): Tags {
  return Object.fromEntries(lines.map(tagOf).filter(([name, value]) => name !== '' || value !== ''));
}

// repeated says that a name is there twice, as only one of the two would count.
export function repeated(lines: readonly TagLine[]): string {
  const names = lines.map((line) => tagOf(line)[0]).filter((name) => name !== '');
  const twice = names.find((name, n) => names.indexOf(name) !== n);
  return twice === undefined ? '' : `The name ${twice} is there twice.`;
}

interface TagFieldsProps {
  legend: string;
  hint: string;
  wrong: string;
  lines: TagLine[];
  setLines: (lines: TagLine[]) => void;
}

export function TagFields({ legend, hint, wrong, lines, setLines }: TagFieldsProps): JSX.Element {
  const change = (key: number, part: Partial<TagLine>): void => {
    setLines(lines.map((line) => (line.key === key ? { ...line, ...part, isTyped: true } : line)));
  };
  return (
    <fieldset>
      <legend>{legend}</legend>
      <small className="soft">{hint}</small>
      {lines.map((line) => (
        <div key={line.key} className="pair">
          <input
            aria-label="Tag name"
            placeholder="env"
            value={line.name}
            onChange={(event) => {
              change(line.key, { name: event.target.value });
            }}
          />
          <input
            aria-label="Tag value"
            placeholder="prod"
            value={line.value}
            onChange={(event) => {
              change(line.key, { value: event.target.value });
            }}
          />
          <button
            type="button"
            aria-label="Remove the tag"
            onClick={() => {
              setLines(lines.filter((other) => other.key !== line.key));
            }}
          >
            <Icon of="close" />
          </button>
        </div>
      ))}
      {wrong !== '' && <small className="wrong">{wrong}</small>}
      <div>
        <button
          type="button"
          onClick={() => {
            setLines([...lines, empty(Math.max(-1, ...lines.map((line) => line.key)) + 1)]);
          }}
        >
          Add a tag
        </button>
      </div>
    </fieldset>
  );
}
