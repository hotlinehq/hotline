// A line chart of a proxy's health over the picked time: one line for each
// value of what splits the measure, a recessive grid, a crosshair with the
// values under the pointer, and a legend with each line's last value.
import { useEffect, useId, useRef, useState } from 'react';
import type { JSX } from 'react';

export interface Line {
  name: string;
  // points are in the order of their time, at the start of their step.
  points: readonly { at: number; value: number }[];
}

interface ChartProps {
  title: string;
  lines: readonly Line[];
  from: number;
  until: number;
  step: number;
  // format writes a value with its unit.
  format: (value: number) => string;
  // empty is what the frame says when no line has a point.
  empty: string;
  // why says why there is no chart, such as the source did not answer.
  why?: string | undefined;
  // note is a line below the chart, such as that no limit is set.
  note?: string | undefined;
  // base is 1024 for bytes, so the grid falls on whole KiB, MiB or GiB.
  base?: number;
}

const height = 168;
const top = 10;
const bottom = 22;
const left = 52;
const right = 10;

// Chart draws the lines in a frame of its own size, so its text is never
// stretched.
export function Chart(props: ChartProps): JSX.Element {
  const { title, lines, why, note, empty } = props;
  const [box, width] = useWidth();
  const shown = lines.filter(({ points }) => points.length > 0);
  return (
    <section className="chart" aria-label={title}>
      <h3>{title}</h3>
      <div className="plot" ref={box}>
        {why !== undefined && why !== '' && <p className="empty">{why}</p>}
        {(why === undefined || why === '') && shown.length === 0 && <p className="empty">{empty}</p>}
        {(why === undefined || why === '') && shown.length > 0 && <Plot {...props} lines={shown} width={width} />}
      </div>
      {note !== undefined && <p className="soft small">{note}</p>}
    </section>
  );
}

// useWidth follows the width of an element, so the chart redraws for it.
function useWidth(): [React.RefObject<HTMLDivElement | null>, number] {
  const box = useRef<HTMLDivElement | null>(null);
  const [width, setWidth] = useState(560);
  useEffect(() => {
    const element = box.current;
    const observer =
      element === null || typeof ResizeObserver === 'undefined'
        ? undefined
        : new ResizeObserver(([entry]) => {
            if (entry !== undefined && entry.contentRect.width > 0) setWidth(Math.round(entry.contentRect.width));
          });
    if (element !== null) observer?.observe(element);
    return () => {
      observer?.disconnect();
    };
  }, []);
  return [box, width];
}

function Plot(props: ChartProps & { width: number }): JSX.Element {
  const { title, lines, from, until, step, format, width } = props;
  const [pointed, setPointed] = useState<number | undefined>();
  const fill = `fill${useId().replaceAll(':', '')}`;
  const values = lines.flatMap(({ points }) => points.map(({ value }) => value));
  const ticks = yTicks(Math.max(...values, 0), props.base);
  const most = ticks.at(-1) ?? 1;
  const inner = Math.max(width - left - right, 10);
  const x = (at: number): number => left + ((at - from) / (until - from)) * inner;
  const y = (value: number): number => top + (1 - value / most) * (height - top - bottom);
  const steps = Math.max(Math.round((until - from) / step), 1);
  const single = lines.length === 1;
  const atPointer = pointed === undefined ? [] : lines.map((line) => valueAt(line, pointed));
  return (
    <>
      <svg
        role="img"
        width={width}
        height={height}
        viewBox={`0 0 ${width} ${height}`}
        aria-label={`${title}: ${lines.map((line) => `${line.name} last ${format(line.points.at(-1)?.value ?? 0)}`).join(', ')}`}
        onPointerMove={(event) => {
          const rect = event.currentTarget.getBoundingClientRect();
          const share = (event.clientX - rect.left - left) / inner;
          if (share < 0 || share > 1) {
            setPointed(undefined);
            return;
          }
          setPointed(from + Math.min(Math.floor(share * steps), steps - 1) * step);
        }}
        onPointerLeave={() => {
          setPointed(undefined);
        }}
      >
        {single && (
          <defs>
            <linearGradient id={fill} x1="0" x2="0" y1="0" y2="1">
              <stop offset="0" stopColor="var(--series-1)" stopOpacity="0.22" />
              <stop offset="1" stopColor="var(--series-1)" stopOpacity="0" />
            </linearGradient>
          </defs>
        )}
        {ticks.map((tick) => (
          <g key={tick} className="grid">
            <line x1={left} x2={width - right} y1={y(tick)} y2={y(tick)} />
            <text x={left - 6} y={y(tick)} dy="0.32em" textAnchor="end">
              {format(tick)}
            </text>
          </g>
        ))}
        {xTicks(from, until, inner).map((tick) => (
          <text
            key={tick.at}
            className="axis"
            x={x(tick.at)}
            y={height - 6}
            textAnchor={x(tick.at) > width - right - 24 ? 'end' : 'middle'}
          >
            {tick.text}
          </text>
        ))}
        {lines.map((line, n) => (
          <g key={line.name} className={`series s${(n % 8) + 1}`}>
            {single && <path className="area" d={areaOf(line, step, x, y)} fill={`url(#${fill})`} />}
            <path className="line" d={pathOf(line, step, x, y)} />
          </g>
        ))}
        {pointed !== undefined && (
          <g className="seen">
            <line x1={x(pointed + step / 2)} x2={x(pointed + step / 2)} y1={top} y2={height - bottom} />
            {atPointer.map(
              (value, n) =>
                value !== undefined && (
                  <circle
                    key={lines[n]?.name}
                    className={`s${(n % 8) + 1}`}
                    cx={x(pointed + step / 2)}
                    cy={y(value)}
                    r={4}
                  />
                ),
            )}
          </g>
        )}
      </svg>
      {pointed !== undefined && (
        <div
          className="tip"
          style={{
            left: x(pointed + step / 2) > width / 2 ? undefined : x(pointed + step / 2) + 12,
            right: x(pointed + step / 2) > width / 2 ? width - x(pointed + step / 2) + 12 : undefined,
          }}
        >
          <b>{whenOf(pointed, until - from)}</b>
          {lines.map((line, n) => (
            <span key={line.name}>
              <i className={`swatch s${(n % 8) + 1}`} />
              {single ? '' : `${line.name} `}
              <b>{atPointer[n] === undefined ? 'no data' : format(atPointer[n])}</b>
            </span>
          ))}
        </div>
      )}
      {
        <ul className="legend">
          {lines.map((line, n) => (
            <li key={line.name}>
              <i className={`swatch s${(n % 8) + 1}`} />
              {line.name}
              <span className="soft">{format(line.points.at(-1)?.value ?? 0)}</span>
            </li>
          ))}
        </ul>
      }
    </>
  );
}

function valueAt(line: Line, at: number): number | undefined {
  return line.points.find((point) => point.at === at)?.value;
}

// pathOf draws a line through the middle of each step, broken where a step
// has no point, and a dot for a step alone.
function pathOf(line: Line, step: number, x: (at: number) => number, y: (value: number) => number): string {
  return line.points
    .map(({ at, value }, n) => {
      const joined = n > 0 && at - (line.points[n - 1]?.at ?? 0) === step;
      return `${joined ? 'L' : 'M'}${x(at + step / 2).toFixed(1)} ${y(value).toFixed(1)}${joined ? '' : 'h0'}`;
    })
    .join(' ');
}

// areaOf fills below each unbroken run of points.
function areaOf(line: Line, step: number, x: (at: number) => number, y: (value: number) => number): string {
  const runs: { at: number; value: number }[][] = [];
  line.points.forEach((point, n) => {
    const joined = n > 0 && point.at - (line.points[n - 1]?.at ?? 0) === step;
    if (joined) runs.at(-1)?.push(point);
    else runs.push([point]);
  });
  return runs
    .filter((run) => run.length > 1)
    .map((run) => {
      const first = x((run[0]?.at ?? 0) + step / 2);
      const last = x((run.at(-1)?.at ?? 0) + step / 2);
      const along = run.map(({ at, value }) => `L${x(at + step / 2).toFixed(1)} ${y(value).toFixed(1)}`).join(' ');
      return `M${first.toFixed(1)} ${y(0)} ${along} L${last.toFixed(1)} ${y(0)} Z`;
    })
    .join(' ');
}

// yTicks are round values from 0 to at least most, three or four of them,
// round in powers of base when it is given, such as 1024 for bytes.
function yTicks(most: number, base?: number): number[] {
  if (most <= 0) return [0, 1];
  if (base !== undefined) {
    const unit = base ** Math.max(Math.floor(Math.log(most) / Math.log(base)), 0);
    return yTicks(most / unit).map((tick) => tick * unit);
  }
  const rough = most / 3;
  const power = 10 ** Math.floor(Math.log10(rough));
  const size = [1, 2, 5, 10].map((each) => each * power).find((each) => each >= rough) ?? power * 10;
  const ticks = [];
  for (let tick = 0; tick < most + size / 2; tick += size) ticks.push(tick);
  if ((ticks.at(-1) ?? 0) < most) ticks.push((ticks.at(-1) ?? 0) + size);
  return ticks;
}

const minute = 60_000;
const hour = 60 * minute;
const day = 24 * hour;
const spacings = [5, 10, 15, 30, 60, 120, 180, 360, 720, 1440, 2880, 10080].map((minutes) => minutes * minute);

// xTicks are times on round minutes, hours or days, about one every 90
// pixels, in the browser's time zone.
function xTicks(from: number, until: number, inner: number): { at: number; text: string }[] {
  const wanted = Math.max(Math.floor(inner / 90), 2);
  const spacing = spacings.find((each) => (until - from) / each <= wanted) ?? spacings.at(-1) ?? day;
  const ticks = [];
  if (spacing >= day) {
    // Days go by the calendar, so a change of the clocks moves no tick off
    // midnight.
    const at = new Date(from);
    at.setHours(24, 0, 0, 0);
    for (; at.getTime() <= until; at.setDate(at.getDate() + spacing / day)) {
      ticks.push({ at: at.getTime(), text: dayOf(at.getTime()) });
    }
    return ticks;
  }
  const zone = new Date(from).getTimezoneOffset() * minute;
  for (let at = Math.ceil((from - zone) / spacing) * spacing + zone; at <= until; at += spacing) {
    ticks.push({ at, text: clockOf(at) });
  }
  return ticks;
}

const clockOf = (at: number): string => new Date(at).toLocaleTimeString(undefined, { timeStyle: 'short' });
const dayOf = (at: number): string => new Date(at).toLocaleDateString(undefined, { month: 'short', day: 'numeric' });

// whenOf is a time under the pointer, with its day when the chart covers
// more than one.
function whenOf(at: number, length: number): string {
  return length > day ? `${dayOf(at)}, ${clockOf(at)}` : clockOf(at);
}
