// The health of one proxy in its details: what it tells about itself over a
// time the user picks, from the organization's observability source (proxy
// health Q78 to Q94). Each chart asks its own question, as a panel of a
// dashboard does.
import { useCallback, useState } from 'react';
import type { JSX } from 'react';
import { isRefused, listProxyConfigVersions, messageOf, runQuery } from './api.ts';
import { useAsked } from './asking.ts';
import { Chart } from './chart.tsx';
import type { Line } from './chart.tsx';
import { Note } from './parts.tsx';
import type { Proxy, ProxyConfig, ProxySeries, Query } from './read.ts';

type Measure = Query['measure'];

const minute = 60_000;
const hour = 60 * minute;
const day = 24 * hour;
// mostBack is how far back a custom time may start (Peter, 2026-12-28, Q93).
const mostBack = 30 * day;
// shortest is the shortest custom time: a count over it is one step, and a
// step longer than a minute is at least 5.
const shortest = 5 * minute;

// A choice is the last so many hours, or a custom time.
type Choice = { hours: number } | { from: number; until: number };

const quick = [1, 6, 12, 24];

// A range is the time a question covers, in whole steps.
interface Range {
  from: number;
  until: number;
  step: number;
}

// stepOf is the spacing of the points: a minute up to a day, 5 minutes up
// to a week, 15 beyond, so a month is about 3,000 points a line.
function stepOf(length: number): number {
  if (length <= day) return minute;
  if (length <= 7 * day) return 5 * minute;
  return 15 * minute;
}

// rangeOf is the time of a choice now, ending on a whole minute, and starting
// a whole number of steps before.
function rangeOf(choice: Choice, now: number): Range {
  const latest = Math.floor(now / minute) * minute;
  const until = 'hours' in choice ? latest : Math.min(choice.until, latest);
  const length = 'hours' in choice ? choice.hours * hour : until - choice.from;
  const step = stepOf(length);
  return { from: until - Math.ceil(length / step) * step, until, step };
}

interface Answer {
  // at is when it was asked.
  at: number;
  range: Range;
  series: ProxySeries[];
  why: string;
}

// useAnswer asks one measure of one proxy over a range that ask works out
// each time, and again every so many seconds.
function useAnswer(
  organization: string,
  id: string,
  measure: Measure,
  ask: () => Range,
  every: number,
): Answer | undefined {
  const { answer } = useAsked(
    useCallback(async (): Promise<Answer> => {
      const at = Date.now();
      const range = ask();
      try {
        const { series } = await runQuery(organization, {
          measure,
          serviceInstanceIds: [id],
          from: new Date(range.from).toISOString(),
          until: new Date(range.until).toISOString(),
          stepSeconds: range.step / 1000,
        });
        return { at, range, series, why: '' };
      } catch (error) {
        return {
          at,
          range,
          series: [],
          why: isRefused(error, 502) ? 'The observability source did not answer.' : messageOf(error),
        };
      }
    }, [organization, id, measure, ask]),
    every,
  );
  return answer;
}

// linesOf are the lines of an answer, by the values that split them, in the
// order of their names, so a line keeps its colour.
function linesOf(answer: Answer | undefined, label = ''): Line[] {
  return (answer?.series ?? [])
    .map((series) => ({
      name: nameOf(series, label),
      points: series.points.map(({ at, value }) => ({ at: Date.parse(at), value })),
    }))
    .toSorted((a, b) => a.name.localeCompare(b.name));
}

function nameOf(series: ProxySeries, label: string): string {
  const values = Object.values(series.labels ?? {}).filter((value) => value !== '');
  if (values.length === 0) return label === '' ? 'all' : label;
  return values.map((value) => value.replaceAll('_', ' ')).join(', ');
}

// totalsOf adds up the points of each series of a one-step count, by the
// value of one label, and the values of another label within it.
function totalsOf(answer: Answer | undefined, by: string, within: string): Map<string, Map<string, number>> {
  const totals = new Map<string, Map<string, number>>();
  for (const series of answer?.series ?? []) {
    const key = series.labels?.[by] ?? '';
    const part = series.labels?.[within] ?? '';
    const sum = series.points.reduce((all, { value }) => all + value, 0);
    const parts = totals.get(key) ?? new Map<string, number>();
    parts.set(part, (parts.get(part) ?? 0) + sum);
    totals.set(key, parts);
  }
  return totals;
}

// lastOf is the newest value of each series, by the value of one label.
function lastOf(answer: Answer | undefined, by: string): Map<string, number> {
  return new Map(
    (answer?.series ?? []).flatMap((series) => {
      const last = series.points.at(-1);
      return last === undefined ? [] : [[series.labels?.[by] ?? '', last.value]];
    }),
  );
}

const compact = new Intl.NumberFormat(undefined, { notation: 'compact', maximumSignificantDigits: 3 });
const count = (value: number): string => compact.format(value);
const cores = (value: number): string => (value === 0 ? '0' : compact.format(value));

function seconds(value: number): string {
  if (value === 0) return '0';
  if (value < 1) return `${compact.format(value * 1000)} ms`;
  if (value < 120) return `${compact.format(value)} s`;
  return `${compact.format(value / 60)} min`;
}

function bytes(value: number): string {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let n = 0;
  let scaled = value;
  while (scaled >= 1024 && n < units.length - 1) {
    scaled /= 1024;
    n += 1;
  }
  return `${compact.format(scaled)} ${units[n] ?? 'B'}`;
}

// units are those of a Go duration, such as 1m30s, in milliseconds.
const units: Record<string, number> = { ns: 1e-6, us: 1e-3, µs: 1e-3, μs: 1e-3, ms: 1, s: 1000, m: minute, h: hour };

// intervalOf is how often a proxy config has the proxy send its own numbers:
// its telemetry.otlp.metricInterval, read as Go reads a duration, and a
// minute when it is not set or not known.
function intervalOf(config: ProxyConfig | undefined): number {
  const otlp: unknown = config?.telemetry?.['otlp'];
  const text: unknown = typeof otlp === 'object' && otlp !== null ? Reflect.get(otlp, 'metricInterval') : undefined;
  const part = /(\d+\.?\d*|\.\d+)(ns|us|µs|μs|ms|s|m|h)/gy;
  if (typeof text !== 'string') return minute;
  const unsigned = text.replace(/^\+/, '');
  let length = 0;
  let read = 0;
  for (const [whole, amount = '0', unit = 's'] of unsigned.matchAll(part)) {
    length += Number(amount) * (units[unit] ?? 0);
    read += whole.length;
  }
  return read === unsigned.length && length > 0 ? length : minute;
}

// sendsHealth says whether a proxy config has the proxy send its own numbers.
const sendsHealth = (config: ProxyConfig): boolean => typeof config.telemetry?.['otlp'] === 'object';

// useRunning is the version of its proxy config that a proxy runs, when it
// has one and it is known: a proxy whose newest one failed, or that has not
// answered yet, runs another one. A saved version never changes, so once
// known it is asked for once an hour only; until then, every minute, as a
// question may fail.
function useRunning(organization: string, proxy: Proxy): ProxyConfig | undefined {
  const { proxyConfigId: config, proxyConfigVersion: version, state } = proxy;
  const runs = state === 'applied' || state === 'orphaned';
  const [known, setKnown] = useState(false);
  const { answer } = useAsked(
    useCallback(async () => {
      if (config === undefined || !runs) return undefined;
      const versions = await listProxyConfigVersions(organization, config);
      return versions.find((each) => each.version === version);
    }, [organization, config, version, runs]),
    known ? 3600 : 60,
  );
  // An answer kept from before, when a later question failed, may be of the
  // version the proxy ran before.
  const current = answer !== undefined && answer.id === config && answer.version === version;
  // Set while drawing, as React allows for what an earlier draw found.
  if (known !== current) setKnown(current);
  return current ? answer : undefined;
}

export function Health({ organization, proxy }: { organization: string; proxy: Proxy }): JSX.Element {
  const id = proxy.serviceInstanceId;
  const [choice, setChoice] = useState<Choice>({ hours: 1 });
  const running = useRunning(organization, proxy);
  const interval = intervalOf(running);
  if (id === '') {
    return (
      <section className="health" aria-label="Health">
        <h2>Health</h2>
        <p className="soft">It has not said its service.instance.id, so its health numbers cannot be found.</p>
      </section>
    );
  }
  return (
    <section className="health" aria-label="Health">
      <div className="head">
        <h2>Health</h2>
        <Picker choice={choice} pick={setChoice} />
      </div>
      {running !== undefined && !sendsHealth(running) && (
        <Note kind="failed">
          {`Its proxy config, ${running.name} version ${running.version}, sends none of the proxy's own health numbers. `}
          Change the config and tick “Also send the proxy&apos;s own health numbers here” at the OTel storage of the
          observability source.
        </Note>
      )}
      <Now organization={organization} proxy={proxy} interval={interval} />
      <Over key={JSON.stringify(choice)} organization={organization} id={id} choice={choice} />
    </section>
  );
}

// Picker takes the last hour, 6, 12 or 24 hours, or any time in the last 30
// days (Q82, Q93).
function Picker({ choice, pick }: { choice: Choice; pick: (choice: Choice) => void }): JSX.Element {
  const [custom, setCustom] = useState(false);
  // now is when Custom was pressed, so the fields offer what is true then.
  const [now, setNow] = useState(0);
  const [from, setFrom] = useState('');
  const [until, setUntil] = useState('');
  const start = Date.parse(from);
  const end = Date.parse(until);
  const problem =
    Number.isNaN(start) || Number.isNaN(end)
      ? 'Pick a start and an end.'
      : end - start < shortest
        ? 'The end is at least 5 minutes after the start.'
        : start < now - mostBack
          ? 'The start is at most 30 days ago.'
          : '';
  return (
    <div className="picker">
      <fieldset className="tally small" aria-label="Time">
        {quick.map((hours) => (
          <button
            key={hours}
            type="button"
            aria-pressed={'hours' in choice && choice.hours === hours && !custom}
            onClick={() => {
              setCustom(false);
              pick({ hours });
            }}
          >
            {hours === 1 ? 'Last hour' : `${hours} h`}
          </button>
        ))}
        <button
          type="button"
          aria-pressed={custom || !('hours' in choice)}
          onClick={() => {
            const pressed = Date.now();
            setNow(pressed);
            setFrom(localOf(pressed - day));
            setUntil(localOf(pressed));
            setCustom(true);
          }}
        >
          Custom
        </button>
      </fieldset>
      {custom && (
        <form
          className="custom"
          onSubmit={(event) => {
            event.preventDefault();
            if (problem === '') pick({ from: start, until: end });
          }}
        >
          <label className="field">
            From
            <input
              type="datetime-local"
              value={from}
              min={localOf(now - mostBack + minute - 1)}
              max={localOf(now)}
              onChange={(event) => {
                setFrom(event.target.value);
              }}
            />
          </label>
          <label className="field">
            Until
            <input
              type="datetime-local"
              value={until}
              max={localOf(now)}
              onChange={(event) => {
                setUntil(event.target.value);
              }}
            />
          </label>
          <button type="submit" className="button" disabled={problem !== ''}>
            Show
          </button>
          {problem !== '' && <span className="soft small">{problem}</span>}
        </form>
      )}
    </div>
  );
}

// localOf is a time as a datetime-local field takes it, on a whole minute.
function localOf(at: number): string {
  const local = new Date(Math.floor(at / minute) * minute - new Date(at).getTimezoneOffset() * minute);
  return local.toISOString().slice(0, 16);
}

// Over is everything that covers the picked time.
function Over({ organization, id, choice }: { organization: string; id: string; choice: Choice }): JSX.Element {
  // A chart of the last hour moves each minute; a longer one each 5, as a
  // minute changes little of it; a custom time, which ends in the past,
  // once a day.
  const every = 'hours' in choice ? (choice.hours === 1 ? 60 : 300) : 86_400;
  const range = useCallback(() => rangeOf(choice, Date.now()), [choice]);
  const whole = useCallback(() => {
    const { from, until } = rangeOf(choice, Date.now());
    return { from, until, step: until - from };
  }, [choice]);
  const inProgress = useAnswer(organization, id, 'callsInProgress', range, every);
  const slowest = useAnswer(organization, id, 'slowestCallSeconds', range, every);
  const processors = useAnswer(organization, id, 'processorsInUse', range, every);
  const used = useAnswer(organization, id, 'memoryUsedBytes', range, every);
  const limit = useAnswer(organization, id, 'memoryLimitBytes', range, every);
  const skipped = useAnswer(organization, id, 'specChecksSkipped', range, every);
  const panics = useAnswer(organization, id, 'panicsCaught', range, every);
  const tls = useAnswer(organization, id, 'appTLSFailures', whole, every);
  const lost = useAnswer(organization, id, 'recordsLost', whole, every);
  const [opened] = useState(() => Date.now());
  const shown = inProgress?.range ?? rangeOf(choice, opened);
  const frame = { from: shown.from, until: shown.until, step: shown.step, empty: 'No data yet' };
  const memory = [...linesOf(used, 'used'), ...linesOf(limit, 'limit')];
  const failures = new Map([...totalsOf(tls, 'error.type', '')].map(([reason, parts]) => [reason, parts.get('') ?? 0]));
  return (
    <>
      <div className="charts">
        <Chart title="Calls in progress" lines={linesOf(inProgress)} format={count} why={inProgress?.why} {...frame} />
        <Chart
          title="Slowest 5 percent of calls"
          lines={linesOf(slowest)}
          format={seconds}
          why={slowest?.why}
          {...frame}
        />
        <Chart
          title="Processors in use"
          lines={linesOf(processors, 'cores')}
          format={cores}
          why={processors?.why}
          {...frame}
        />
        <Chart
          title="Memory"
          lines={memory}
          format={bytes}
          base={1024}
          why={used?.why === '' ? limit?.why : used?.why}
          note={
            memory.length > 0 && limit?.why === '' && limit.series.length === 0 ? 'No memory limit set.' : undefined
          }
          {...frame}
        />
        <Chart
          title="Spec checks skipped, too busy"
          lines={linesOf(skipped, 'skipped')}
          format={count}
          why={skipped?.why}
          {...frame}
        />
        <Chart title="Panics caught" lines={linesOf(panics)} format={count} why={panics?.why} {...frame} />
      </div>
      <div className="boxes">
        <Counted title="TLS failures from apps" why={tls?.why} counts={failures} asked={tls !== undefined} />
        <Exporters lost={lost} />
      </div>
    </>
  );
}

// Counted is a count by reason, or a calm "None" (Q82).
function Counted(props: {
  title: string;
  why: string | undefined;
  counts: Map<string, number>;
  asked: boolean;
}): JSX.Element {
  const { title, why, counts, asked } = props;
  const some = [...counts].filter(([, value]) => value > 0).toSorted(([a], [b]) => a.localeCompare(b));
  return (
    <section className="box" aria-label={title}>
      <h3>{title}</h3>
      {why !== undefined && why !== '' && <p className="soft">{why}</p>}
      {(why === undefined || why === '') && !asked && <p className="soft">Asking</p>}
      {(why === undefined || why === '') && asked && some.length === 0 && <p className="fine">None</p>}
      {some.length > 0 && (
        <dl className="counts">
          {some.map(([reason, value]) => (
            <div key={reason}>
              <dt>{reason === '' ? 'other' : reason.replaceAll('_', ' ')}</dt>
              <dd className="bad">{count(value)}</dd>
            </div>
          ))}
        </dl>
      )}
    </section>
  );
}

// Exporters shows each exporter that lost records over the picked time, by
// reason, and how long its oldest waiting item has waited now (Q84).
function Exporters({ lost }: { lost: Answer | undefined }): JSX.Element {
  const losses = totalsOf(lost, 'hotline.exporter', 'hotline.drop.reason');
  const some = [...losses].filter(([, reasons]) => [...reasons.values()].some((value) => value > 0));
  return (
    <section className="box" aria-label="Records lost">
      <h3>Records lost</h3>
      {lost?.why !== undefined && lost.why !== '' && <p className="soft">{lost.why}</p>}
      {lost === undefined && <p className="soft">Asking</p>}
      {lost?.why === '' && some.length === 0 && <p className="fine">None</p>}
      {some.map(([exporter, reasons]) => (
        <div key={exporter} className="exporter">
          <code>{exporter}</code>
          <dl className="counts">
            {[...reasons]
              .filter(([, value]) => value > 0)
              .map(([reason, value]) => (
                <div key={reason}>
                  <dt>{reason.replaceAll('_', ' ')}</dt>
                  <dd className="bad">{count(value)}</dd>
                </div>
              ))}
          </dl>
        </div>
      ))}
    </section>
  );
}

// Now is what is true of the proxy now, whatever time is picked: when it
// last sent, its config, its certificates and its exporters' waits.
function Now({ organization, proxy, interval }: { organization: string; proxy: Proxy; interval: number }): JSX.Element {
  const id = proxy.serviceInstanceId;
  // recent is long enough to hold more than three sends, so a proxy that
  // missed three still has a last point, and at least ten minutes. It ends
  // after this minute, so a send in it counts.
  const recent = useCallback((): Range => {
    const until = Math.floor(Date.now() / minute) * minute + minute;
    // At most a week, as a question of a point a minute holds 11,000 at most.
    const length = Math.min(7 * day, Math.max(10 * minute, Math.ceil((4 * interval) / minute) * minute));
    return { from: until - length, until, step: minute };
  }, [interval]);
  const sent = useAnswer(organization, id, 'lastSentAt', recent, 30);
  const certificates = useAnswer(organization, id, 'certificateExpiry', recent, 60);
  const waits = useAnswer(organization, id, 'oldestWaitSeconds', recent, 60);
  return (
    <div className="tiles">
      <LastData answer={sent} interval={interval} />
      <LastConfig proxy={proxy} />
      <Certificates answer={certificates} />
      <Waits answer={waits} />
    </div>
  );
}

// late is how late a send may come before it counts as missed: the time it
// takes to reach the observability source.
const late = 15_000;

// LastData is when the proxy last sent, amber after one missed send and red
// after three (Q90).
function LastData({ answer, interval }: { answer: Answer | undefined; interval: number }): JSX.Element {
  if (answer === undefined) return <Tile title="Last data received" state="" value="Asking" />;
  if (answer.why !== '') return <Tile title="Last data received" state="bad" value="Not known" detail={answer.why} />;
  // Each point's value is the time of the newest send in its minute, in
  // seconds since 1970.
  const newest = Math.max(...answer.series.flatMap(({ points }) => points.map(({ value }) => value * 1000)));
  if (!Number.isFinite(newest)) {
    return <Tile title="Last data received" state="bad" value="None lately" detail="It sends no health numbers." />;
  }
  const since = answer.at - newest;
  const state = since > 3 * interval + late ? 'bad' : since > interval + late ? 'warn' : 'fine';
  const ago = Math.max(Math.round(since / minute), 0);
  return (
    <Tile
      title="Last data received"
      state={state}
      value={new Date(newest).toLocaleTimeString(undefined, { timeStyle: 'short' })}
      detail={state === 'fine' ? 'Just now' : `${ago} minute${ago === 1 ? '' : 's'} ago`}
    />
  );
}

// LastConfig is what the proxy said of its config over OpAMP (Q86).
function LastConfig({ proxy }: { proxy: Proxy }): JSX.Element {
  switch (proxy.state) {
    case 'applied':
      return <Tile title="Last config" state="fine" value="Applied" detail={`Version ${proxy.proxyConfigVersion}`} />;
    case 'failed':
      return <Tile title="Last config" state="bad" value="Failed" detail={proxy.problem} />;
    case 'sent':
      return <Tile title="Last config" state="" value="Sent" detail="No answer yet" />;
    case 'refused':
      return <Tile title="Last config" state="bad" value="Refused" detail={proxy.problem} />;
    case 'orphaned':
      return <Tile title="Last config" state="warn" value="No config for its tags" />;
    case 'idle':
      return <Tile title="Last config" state="" value="Idle" detail="No config for its tags" />;
  }
}

// Certificates are the days left of each certificate, amber under 30 and red
// under 7 (Q85).
function Certificates({ answer }: { answer: Answer | undefined }): JSX.Element {
  const ends = [...lastOf(answer, 'hotline.certificate.use')].toSorted(([a], [b]) => a.localeCompare(b));
  if (answer === undefined) return <Tile title="Certificates" state="" value="Asking" />;
  if (answer.why !== '') return <Tile title="Certificates" state="bad" value="Not known" detail={answer.why} />;
  if (ends.length === 0) return <Tile title="Certificates" state="" value="None" />;
  return (
    <section className="tile" aria-label="Certificates">
      <h3>Certificates</h3>
      <dl className="counts">
        {ends.map(([use, notAfter]) => {
          const days = Math.floor((notAfter * 1000 - answer.at) / day);
          const state = days < 7 ? 'bad' : days < 30 ? 'warn' : 'fine';
          return (
            <div key={use}>
              <dt>{use}</dt>
              <dd className={state}>{days < 0 ? 'Expired' : `${days} day${days === 1 ? '' : 's'} left`}</dd>
            </div>
          );
        })}
      </dl>
    </section>
  );
}

// Waits is how long the oldest item waiting for each exporter has waited.
function Waits({ answer }: { answer: Answer | undefined }): JSX.Element {
  const waits = [...lastOf(answer, 'hotline.exporter')].toSorted(([a], [b]) => a.localeCompare(b));
  if (answer === undefined) return <Tile title="Oldest waiting record" state="" value="Asking" />;
  if (answer.why !== '')
    return <Tile title="Oldest waiting record" state="bad" value="Not known" detail={answer.why} />;
  if (waits.length === 0) return <Tile title="Oldest waiting record" state="" value="No exporter" />;
  return (
    <section className="tile" aria-label="Oldest waiting record">
      <h3>Oldest waiting record</h3>
      <dl className="counts">
        {waits.map(([exporter, wait]) => (
          <div key={exporter}>
            <dt>
              <code>{exporter}</code>
            </dt>
            <dd className={wait > 60 ? 'warn' : ''}>{wait === 0 ? 'None waiting' : seconds(wait)}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

function Tile(props: {
  title: string;
  state: '' | 'fine' | 'warn' | 'bad';
  value: string;
  detail?: string;
}): JSX.Element {
  const { title, state, value, detail } = props;
  return (
    <section className={`tile ${state}`} aria-label={title}>
      <h3>{title}</h3>
      <p className="value">
        {state !== '' && <i className={`dot ${state}`} aria-hidden="true" />}
        {value}
      </p>
      {detail !== undefined && detail !== '' && <p className="soft small said">{detail}</p>}
    </section>
  );
}
