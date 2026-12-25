// The requests a second of each proxy on a page, from the organization's
// observability source: a small chart of the last hour on each line.
import { useCallback, useRef, useState } from 'react';
import type { JSX } from 'react';
import { isRefused, messageOf, runQuery } from './api.ts';
import { useAsked } from './asking.ts';
import type { Point, ProxySeries } from './read.ts';

const minute = 60_000;
const hour = 60 * minute;
// askedAgain is how many minutes before the last question each later one asks
// again: a proxy sends its counts at the end of a minute, so they may come
// after a question about that minute.
const askedAgain = 2;

// Rates are what the source said of the proxies last asked of it, by their
// service.instance.id, a point a minute in the hour before until. why is empty
// when it answered, and says why there is no data when it did not.
export interface Rates {
  organization: string;
  asked: string;
  until: number;
  points: ReadonlyMap<string, Point[]>;
  why: string;
}

// useRates asks for the last hour of a page's proxies at once, and then each
// minute only for the minutes since, so a page is one question a minute. A
// proxy new to the page, such as one that just connected, has the whole hour
// asked again at once, while the others keep their charts.
export function useRates(organization: string, ids: readonly string[]): Rates | undefined {
  // asked is the page's proxies, each once and in one order, as one text, so
  // that the list fetched again every 5 seconds is a new question only when
  // other proxies are on it.
  const asked = JSON.stringify([...new Set(ids)].toSorted());
  const kept = useRef<Rates | undefined>(undefined);
  // latest numbers the questions, so that a slow answer to an earlier one,
  // such as of another page, never takes the place of what is kept.
  const latest = useRef(0);
  const { answer } = useAsked(
    useCallback(async (): Promise<Rates> => {
      const parsed: unknown = JSON.parse(asked);
      const serviceInstanceIds = Array.isArray(parsed) ? parsed.filter((id) => typeof id === 'string') : [];
      const until = Math.floor(Date.now() / minute) * minute;
      const before = kept.current?.organization === organization ? kept.current : undefined;
      const from = fromOf(before, serviceInstanceIds, until);
      latest.current += 1;
      const number = latest.current;
      let got: Rates;
      try {
        const { series } =
          serviceInstanceIds.length === 0
            ? { series: [] }
            : await runQuery(organization, {
                measure: 'requestsPerSecond',
                serviceInstanceIds,
                from: new Date(from).toISOString(),
                until: new Date(until).toISOString(),
                stepSeconds: minute / 1000,
              });
        const points = merged(before?.points, series, serviceInstanceIds, from, until);
        got = { organization, asked, until, points, why: '' };
      } catch (error) {
        got = { organization, asked, until: 0, points: new Map(), why: whyNot(error) };
      }
      if (number === latest.current) kept.current = got;
      return got;
    }, [organization, asked]),
    60,
  );
  if (answer?.organization !== organization) return undefined;
  // Why another page got no answer says nothing of this one.
  if (answer.why !== '' && answer.asked !== asked) return undefined;
  return answer;
}

// fromOf is the first minute to ask: the start of the hour when a proxy is
// new, or the last question went unanswered, otherwise the last minutes again.
function fromOf(before: Rates | undefined, ids: readonly string[], until: number): number {
  const first = until - hour;
  if (before === undefined || ids.some((id) => !before.points.has(id))) return first;
  return Math.max(first, before.until - askedAgain * minute);
}

// merged gives each proxy asked its points of the hour before until: those it
// had from before from, then those of the answer.
function merged(
  before: ReadonlyMap<string, Point[]> | undefined,
  series: readonly ProxySeries[],
  ids: readonly string[],
  from: number,
  until: number,
): Map<string, Point[]> {
  const first = until - hour;
  const isOlder = ({ at }: Point): boolean => Date.parse(at) >= first && Date.parse(at) < from;
  return new Map(
    ids.map((id) => [
      id,
      [
        ...(before?.get(id) ?? []).filter(isOlder),
        ...(series.find((each) => each.serviceInstanceId === id)?.points ?? []),
      ],
    ]),
  );
}

function whyNot(error: unknown): string {
  if (isRefused(error, 502)) return 'The observability source did not answer.';
  return messageOf(error);
}

const amount = new Intl.NumberFormat(undefined, { notation: 'compact', maximumSignificantDigits: 3 });

const timeOf = (at: string): string => new Date(at).toLocaleTimeString(undefined, { timeStyle: 'short' });

// Rate is the cell of one proxy: its chart, or why it has none.
export function Rate({ id, rates }: { id: string; rates: Rates | undefined }): JSX.Element {
  return (
    <span className="below rate" data-name="Requests a second">
      <RateOf id={id} rates={rates} />
    </span>
  );
}

function RateOf({ id, rates }: { id: string; rates: Rates | undefined }): JSX.Element {
  if (id === '') return <span className="soft">No telemetry ID</span>;
  if (rates?.why !== undefined && rates.why !== '') return <span className="soft">No data</span>;
  const points = rates?.points.get(id);
  if (rates === undefined || points === undefined) return <span className="soft">Asking</span>;
  if (points.length === 0) return <span className="soft">Nothing sent</span>;
  return <Chart points={points} until={rates.until} />;
}

const width = 100;
const height = 24;
// edge keeps the line, 2 pixels thick, inside the chart.
const edge = 2;

// Chart draws a line of the points, broken where a minute has none.
function Chart({ points, until }: { points: Point[]; until: number }): JSX.Element {
  // pointed is the minute under the pointer. Its point is found in the points
  // of now, so a refresh that changes that minute shows at once.
  const [pointed, setPointed] = useState<number | undefined>();
  const first = until - hour;
  const most = Math.max(...points.map(({ value }) => value));
  const x = (at: string): number => ((Date.parse(at) - first) / hour) * width;
  const y = (value: number): number => height - edge - (most === 0 ? 0 : (value / most) * (height - 2 * edge));
  const line = points
    .map(({ at, value }, i) => {
      const joined = i > 0 && Date.parse(at) - Date.parse(points[i - 1]?.at ?? '') === minute;
      return `${joined ? 'L' : 'M'}${x(at).toFixed(1)} ${y(value).toFixed(1)}${joined ? '' : 'h0'}`;
    })
    .join(' ');
  const last = points.at(-1) ?? { at: '', value: 0 };
  const seen = points.find((point) => Date.parse(point.at) === pointed);
  const shown = seen ?? last;
  return (
    <>
      <svg
        className="rate"
        role="img"
        viewBox={`0 0 ${width} ${height}`}
        width={width}
        height={height}
        aria-label={`Requests a second in the last hour: now ${amount.format(last.value)}, at most ${amount.format(most)}`}
        onPointerMove={(event) => {
          const box = event.currentTarget.getBoundingClientRect();
          setPointed(first + Math.floor(((event.clientX - box.left) / box.width) * 60) * minute);
        }}
        onPointerLeave={() => {
          setPointed(undefined);
        }}
      >
        {seen !== undefined && <line className="seen" x1={x(seen.at)} x2={x(seen.at)} y1={0} y2={height} />}
        <path d={line} />
      </svg>
      <span className="amount">
        {seen !== undefined && <span className="soft">{timeOf(seen.at)} </span>}
        {`${amount.format(shown.value)}/s`}
      </span>
    </>
  );
}
