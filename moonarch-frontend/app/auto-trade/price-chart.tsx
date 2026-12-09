"use client";
import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Badge, Card, CardHeader, Choice, Empty } from "../ui/components";
import { Skeleton } from "../ui/skeleton";
import {
  chartSamples,
  type PricePoint,
  type Sample,
  type Snapshot,
} from "./market-data";

const emptyHistory: PricePoint[] = [];
const money = new Intl.NumberFormat("en-US", {
  style: "currency",
  currency: "USD",
  maximumFractionDigits: 3,
});
const clock = new Intl.DateTimeFormat("en-GB", {
  timeZone: "Asia/Jakarta",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
});
const shortTime = new Intl.DateTimeFormat("en-GB", {
  timeZone: "Asia/Jakarta",
  hour: "2-digit",
  minute: "2-digit",
});
const ranges = [
  { label: "1m", hours: 1 / 60 },
  { label: "15m", hours: 0.25 },
  { label: "1H", hours: 1 },
  { label: "4H", hours: 4 },
  { label: "1D", hours: 24 },
];

function buildPlot(samples: Sample[], capital: boolean, width: number, height: number) {
  const points = samples.filter(
    (p): p is { time: number; value: number } => p.value !== null,
  );
  const first = samples[0].time;
  const last = samples[samples.length - 1].time;
  const values = points.map((p) => p.value);
  const min = Math.min(...values),
    max = Math.max(...values);
  const pad = Math.max((max - min) * 0.16, max * 0.00015, 0.002);
  const high = max + pad,
    low = min - pad;
  const left = 5,
    right = width - 66,
    top = 12,
    bottom = height - 32;
  const x = (t: number) =>
    first === last
      ? (left + right) / 2
      : left + ((t - first) / (last - first)) * (right - left);
  const y = (v: number) => bottom - ((v - low) / (high - low)) * (bottom - top);
  const segments: { time: number; value: number }[][] = [];
  let segment: typeof points | undefined;
  for (const p of samples) {
    if (p.value == null) {
      segment = undefined;
      continue;
    }
    if (
      !segment ||
      (!capital && p.time - segment[segment.length - 1].time > 12 * 60000)
    ) {
      segment = [];
      segments.push(segment);
    }
    segment.push({ time: p.time, value: p.value });
  }
  const paths = segments.map((group) => {
    const start = group[0];
    const cx = x(start.time);
    const cy = y(start.value);
    if (group.length === 1) return { key: start.time, cx, cy };
    const line = group
      .map((p, i) =>
        i && capital
          ? `H${x(p.time)}V${y(p.value)}`
          : `${i ? "L" : "M"}${x(p.time)} ${y(p.value)}`,
      )
      .join(" ");
    return { key: start.time, line, fill: line + `V${bottom}H${cx}Z` };
  });
  return { points, first, last, high, low, left, right, top, bottom, x, y, paths };
}

function lowerBound(points: { time: number }[], time: number) {
  let lo = 0;
  let hi = points.length;
  while (lo < hi) {
    const mid = Math.floor((lo + hi) / 2);
    if (points[mid].time < time) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

function nearestIndex(points: { time: number }[], time: number) {
  const next = lowerBound(points, time);
  if (next === points.length) return next - 1;
  return next > 0 && time - points[next - 1].time < points[next].time - time ? next - 1 : next;
}

const Plot = memo(function Plot({
  samples,
  capital,
}: {
  samples: Sample[];
  capital: boolean;
}) {
  const plot = useRef<HTMLDivElement>(null);
  const [{ width, height }, resize] = useState({ width: 600, height: 198 });
  const [selected, inspect] = useState<number | null>(null);
  useEffect(() => {
    const el = plot.current;
    if (!el) return;
    const observer = new ResizeObserver(([{ contentRect }]) => {
      resize({ width: contentRect.width, height: contentRect.height });
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const { points, first, last, high, low, left, right, top, bottom, x, y, paths } =
    useMemo(() => buildPlot(samples, capital, width, height), [samples, capital, width, height]);
  const nearest = selected === null ? -1 : nearestIndex(points, selected);
  const index = points[nearest]?.time === selected ? nearest : -1;
  const active = points[index];
  const end = points[points.length - 1];
  function pointer(clientX: number) {
    const el = plot.current;
    if (!el) return;
    const t =
      first +
      ((clientX - el.getBoundingClientRect().left - left) / (right - left)) *
        (last - first);
    inspect(points[nearestIndex(points, t)].time);
  }
  return (
    <div
      className="chart-plot"
      ref={plot}
      role="slider"
      tabIndex={0}
      aria-label={
        capital ? "Inspect portfolio valuations" : "Inspect SOL / USDC prices"
      }
      aria-valuemin={1}
      aria-valuemax={points.length}
      aria-valuenow={index < 0 ? points.length : index + 1}
      aria-valuetext={
        money.format((active ?? end).value) +
        " at " +
        clock.format((active ?? end).time) +
        " WIB"
      }
      onPointerMove={(e) => pointer(e.clientX)}
      onPointerDown={(e) => pointer(e.clientX)}
      onPointerLeave={() => inspect(null)}
      onBlur={() => inspect(null)}
      onKeyDown={(e) => {
        const i = index < 0 ? points.length - 1 : index;
        switch (e.key) {
          case "ArrowLeft":
          case "ArrowDown":
            inspect(points[Math.max(0, i - 1)].time);
            break;
          case "ArrowRight":
          case "ArrowUp":
            inspect(points[Math.min(points.length - 1, i + 1)].time);
            break;
          case "Home":
            inspect(points[0].time);
            break;
          case "End":
            inspect(end.time);
            break;
          case "Escape":
            inspect(null);
            break;
          default:
            return;
        }
        e.preventDefault();
      }}
    >
      <svg viewBox={`0 0 ${width} ${height}`} aria-hidden="true">
        <defs>
          <linearGradient id="price-fill" x1="0" y1="0" x2="0" y2="1">
            <stop stopColor="var(--primary)" stopOpacity=".22" />
            <stop offset="1" stopColor="var(--primary)" stopOpacity=".015" />
          </linearGradient>
        </defs>
        {[0, 1, 2, 3, 4].map((i) => {
          const at = top + ((bottom - top) * i) / 4;
          return (
            <g key={i}>
              <path className="gridline" d={`M${left} ${at}H${right}`} />
              <text x={width - 3} y={at + 4} textAnchor="end">
                {money.format(high - ((high - low) * i) / 4)}
              </text>
            </g>
          );
        })}
        {paths.map((path) => path.line === undefined ? (
          <circle key={path.key} cx={path.cx} cy={path.cy} r={3} fill="var(--primary)" />
        ) : (
          <g key={path.key}>
            <path d={path.fill} fill="url(#price-fill)" />
            <path className="series" d={path.line} />
          </g>
        ))}
        <circle
          cx={x(end.time)}
          cy={y(end.value)}
          r="6"
          fill="var(--primary)"
          opacity=".16"
        />
        <circle
          cx={x(end.time)}
          cy={y(end.value)}
          r="3"
          fill="var(--primary)"
        />
        {(last === first ? [0] : width < 380 ? [0, 1] : [0, 0.5, 1]).map(
          (f) => {
            const t = first + f * (last - first);
            return (
              <text
                key={f}
                x={x(t)}
                y={height - 7}
                textAnchor={
                  last === first || f === 0.5
                    ? "middle"
                    : f === 0
                      ? "start"
                      : "end"
                }
              >
                {(last - first <= 60000 ? clock : shortTime).format(t)}
              </text>
            );
          },
        )}
        {active && (
          <g>
            <path
              className="crosshair"
              d={`M${x(active.time)} ${top}V${bottom}`}
            />
            <circle
              cx={x(active.time)}
              cy={y(active.value)}
              r="4"
              fill="var(--foreground)"
            />
          </g>
        )}
      </svg>
      {active && (
        <div
          className="chart-tip"
          style={{
            left: Math.max(4, Math.min(width - 132, x(active.time) + 8)),
          }}
        >
          <strong>{money.format(active.value)}</strong>
          <span>{clock.format(active.time)} WIB</span>
        </div>
      )}
    </div>
  );
});

type Props = {
  marketPending: boolean;
  portfolioPending: boolean;
  portfolioFirst: boolean;
  history?: PricePoint[];
  snapshot?: Snapshot | null;
  status: string;
  portfolioStatus: string;
  equity?: PricePoint[];
  valuations?: PricePoint[];
  asOf?: string;
  initialCapital: number | null;
  createdAt?: string;
  observations?: PricePoint[];
};

export const PriceChart = memo(function PriceChart({
  marketPending,
  portfolioPending,
  portfolioFirst,
  history = emptyHistory,
  snapshot,
  status,
  portfolioStatus,
  equity = emptyHistory,
  valuations = emptyHistory,
  asOf,
  initialCapital,
  createdAt,
  observations = emptyHistory,
}: Props) {
  const initialCapitalHours = portfolioFirst ? 15 / 60 : 1 / 60;
  const [marketHours, setMarketHours] = useState(1);
  const [capitalHours, setCapitalHours] = useState(initialCapitalHours);
  const [basis, setBasis] = useState(portfolioFirst ? "capital" : "market");
  // Next keeps visited pages mounted. Restore the Auto Trade view when it is hidden.
  useLayoutEffect(() => {
    if (portfolioFirst) return () => {
      setCapitalHours(initialCapitalHours);
      setBasis("capital");
    };
  }, [portfolioFirst, initialCapitalHours]);
  const capital = basis === "capital";
  const hours = capital ? capitalHours : marketHours;
  const setHours = capital ? setCapitalHours : setMarketHours;
  const market = useMemo(
    () =>
      capital ? [] : chartSamples(
        [...history, ...observations],
        snapshot
          ? { at: snapshot.observedAt, price: snapshot.priceUsd }
          : undefined,
      ),
    [capital, history, observations, snapshot],
  );
  const nav = useMemo(
    () =>
      capital
        ? chartSamples(
            [...equity, ...valuations],
            undefined,
            initialCapital != null && createdAt
              ? { at: createdAt, price: String(initialCapital) }
              : undefined,
          )
        : [],
    [capital, equity, valuations, initialCapital, createdAt],
  );
  const series = capital ? nav : market;
  const endTime = capital && asOf ? Date.parse(asOf) : series.at(-1)?.time;
  const start = endTime == null ? series.length : lowerBound(series, endTime - hours * 3600000);
  const samples = useMemo(() => series.slice(start), [series, start]);
  const current = series.findLast(p => p.value != null);
  const hasPoints = samples.some((p) => p.value != null);
  const state = capital ? portfolioStatus : status;
  return (
    <Card id="portfolio" className="price-card" aria-labelledby="chart-heading">
      <CardHeader
        id="chart-heading"
        title={capital ? "Portfolio growth" : "SOL / USDC price history"}
      >
        <Badge
          tone={["Current", "Streaming"].includes(state) ? "good" : "warn"}
        >
          <span className="status-light" />
          {state}
        </Badge>
      </CardHeader>
      <div className="quote-row">
        <div>
          <div className="overline">
            {capital ? "Last recorded NAV" : "Reference price"}
          </div>
          <strong className="quote">
            {current?.value != null ? money.format(current.value) : "—"}
          </strong>
        </div>
        <div className="segmented" role="group" aria-label="Chart time range">
          {ranges.map((r) => (
            <Choice
              key={r.label}
              selected={hours === r.hours}
              onClick={() => setHours(r.hours)}
            >
              {r.label}
            </Choice>
          ))}
        </div>
      </div>
      {hasPoints ? (
        <Plot key={basis + hours} samples={samples} capital={capital} />
      ) : (capital ? portfolioPending : marketPending) ? (
        <div className="chart-empty"><Skeleton label="Loading chart observations" /></div>
      ) : (
        <Empty className="chart-empty">{capital && current ? "No recorded valuation in this time range." : "Awaiting recorded samples."}</Empty>
      )}
      <div className="chart-caption">
        <span>
          {capital ? "Executable NAV · USDC parity" : "Orca · DEX Screener"}
        </span>
        <span>
          {current
            ? clock.format(current.time) + " WIB"
            : "Awaiting observation"}
        </span>
      </div>
        <div className="chart-basis" role="group" aria-label="Chart series">
          <Choice selected={!capital} onClick={() => setBasis("market")}>
            Market price
          </Choice>
          <Choice selected={capital} onClick={() => setBasis("capital")}>
            Portfolio growth
          </Choice>
        </div>
    </Card>
  );
});
