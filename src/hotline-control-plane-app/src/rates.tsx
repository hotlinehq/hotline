// The requests a second of each proxy on a page, from the organization's
// observability source: a small chart of the last hour on each line.
import { useCallback, useRef, useState } from 'react';
import type { JSX } from 'react';
import { isRefused, messageOf, runQuery } from './api.ts';
import { useAsked } from './asking.ts';
import type { Point } from './read.ts';

const minute = 60_000;
const hour = 60 * minute;
// askedAgain is how many minutes before the last question each later one asks
// again: a proxy sends its counts at the end of a minute, so they may come
// after a question about that minute.
const askedAgain = 2;

// Rates are what the source said of the proxies of one page, by their
// service.instance.id, a point a minute in the hour before until.
export interface Rates {
  asked: string;
  until: number;
  points: ReadonlyMap<string, Point[]>;
}

// useRates asks for the last hour at once, and then each minute only for the
// minutes since, so a page of proxies is one question a minute. why is empty
// while the source answers, and says why there is no data when it does not.
export function useRates(organization: string, ids: readonly string[]): { rates: Rates | undefined; why: string } {
  // asked tells the pages apart: their proxies are asked again from the start.
  const asked = JSON.stringify(ids);
  const kept = useRef<Rates | undefined>(undefined);
  const { answer, error } = useAsked(
    useCallback(async (): Promise<Rates> => {
      const until = Math.floor(Date.now() / minute) * minute;
      const first = until - hour;
      const before = kept.current?.asked === asked ? kept.current : undefined;
      const from = Math.max(first, (before?.until ?? first) - askedAgain * minute);
      const parsed: unknown = JSON.parse(asked);
      const serviceInstanceIds = Array.isArray(parsed) ? parsed.filter((id) => typeof id === 'string') : [];
      const points = new Map<string, Point[]>();
      if (serviceInstanceIds.length > 0) {
        const { series } = await runQuery(organization, {
          measure: 'requestsPerSecond',
          serviceInstanceIds,
          from: new Date(from).toISOString(),
          until: new Date(until).toISOString(),
          stepSeconds: minute / 1000,
        });
        for (const id of serviceInstanceIds) {
          const older = (before?.points.get(id) ?? []).filter(
            ({ at }) => Date.parse(at) >= first && Date.parse(at) < from,
          );
          const newer = series.find((each) => each.serviceInstanceId === id)?.points ?? [];
          points.set(id, [...older, ...newer]);
        }
      }
      kept.current = { asked, until, points };
      return kept.current;
    }, [organization, asked]),
    60,
  );
  if (error !== undefined) return { rates: undefined, why: whyNot(error) };
  return { rates: answer?.asked === asked ? answer : undefined, why: '' };
}

function whyNot(error: unknown): string {
  if (isRefused(error, 502)) return 'The observability source did not answer.';
  return messageOf(error);
}

const amount = new Intl.NumberFormat(undefined, { notation: 'compact', maximumSignificantDigits: 3 });

const timeOf = (at: string): string => new Date(at).toLocaleTimeString(undefined, { timeStyle: 'short' });

// Rate is the cell of one proxy: its chart, or why it has none.
export function Rate({ id, rates, why }: { id: string; rates: Rates | undefined; why: string }): JSX.Element {
  return (
    <span className="below rate" data-name="Requests a second">
      <RateOf id={id} rates={rates} why={why} />
    </span>
  );
}

function RateOf({ id, rates, why }: { id: string; rates: Rates | undefined; why: string }): JSX.Element {
  if (id === '') return <span className="soft">No telemetry ID</span>;
  if (why !== '') return <span className="soft">No data</span>;
  if (rates === undefined) return <span className="soft">Asking</span>;
  const points = rates.points.get(id) ?? [];
  if (points.length === 0) return <span className="soft">Nothing sent</span>;
  return <Chart points={points} until={rates.until} />;
}

const width = 100;
const height = 24;
// edge keeps the line, 2 pixels thick, inside the chart.
const edge = 2;

// Chart draws a line of the points, broken where a minute has none.
function Chart({ points, until }: { points: Point[]; until: number }): JSX.Element {
  const [seen, setSeen] = useState<Point | undefined>();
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
          const at = first + Math.floor(((event.clientX - box.left) / box.width) * 60) * minute;
          setSeen(points.find((point) => Date.parse(point.at) === at));
        }}
        onPointerLeave={() => {
          setSeen(undefined);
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
