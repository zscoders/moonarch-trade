"use client";
import { memo, useEffect, useMemo, useRef, useState } from "react";
import { Badge, Card, CardHeader, Choice, Empty } from "../ui/components";
import type { Mode } from "../navigation";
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
  { label: "15m", hours: 0.25 },
  { label: "1H", hours: 1 },
  { label: "4H", hours: 4 },
  { label: "1D", hours: 24 },
];

const Plot = memo(function Plot({
  samples,
  capital,
}: {
  samples: Sample[];
  capital: boolean;
}) {
  const plot = useRef<HTMLDivElement>(null);
  const [width, resize] = useState(600);
  const [selected, inspect] = useState<number | null>(null);
  useEffect(() => {
    const el = plot.current;
    if (!el) return;
    const observer = new ResizeObserver(([entry]) =>
      resize(Math.max(160, entry.contentRect.width)),
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const points = useMemo(
    () =>
      samples.filter(
        (p): p is { time: number; value: number } => p.value !== null,
      ),
    [samples],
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
    bottom = 166;
  const x = (t: number) =>
    first === last
      ? (left + right) / 2
      : left + ((t - first) / (last - first)) * (right - left);
  const y = (v: number) => bottom - ((v - low) / (high - low)) * (bottom - top);
  const index =
    selected == null ? -1 : points.findIndex((p) => p.time === selected);
  const active = points[index];
  const end = points[points.length - 1];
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
  function pointer(clientX: number) {
    const el = plot.current;
    if (!el) return;
    const t =
      first +
      ((clientX - el.getBoundingClientRect().left - left) / (right - left)) *
        (last - first);
    const closest = points.reduce(
      (best, p) => (Math.abs(p.time - t) < Math.abs(best.time - t) ? p : best),
      end,
    );
    inspect(closest.time);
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
      <svg viewBox={`0 0 ${width} 198`} aria-hidden="true">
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
        {segments.map((group) => {
          const start = group[0];
          if (group.length === 1)
            return (
              <circle
                key={start.time}
                cx={x(start.time)}
                cy={y(start.value)}
                r={3}
                fill="var(--primary)"
              />
            );
          const line = group
            .map((p, i) =>
              i && capital
                ? `H${x(p.time)}V${y(p.value)}`
                : `${i ? "L" : "M"}${x(p.time)} ${y(p.value)}`,
            )
            .join(" ");
          return (
            <g key={start.time}>
              <path
                d={line + `V${bottom}H${x(start.time)}Z`}
                fill="url(#price-fill)"
              />
              <path className="series" d={line} />
            </g>
          );
        })}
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
                y="191"
                textAnchor={
                  last === first || f === 0.5
                    ? "middle"
                    : f === 0
                      ? "start"
                      : "end"
                }
              >
                {shortTime.format(t)}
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
  history?: PricePoint[];
  snapshot?: Snapshot | null;
  status: string;
  portfolioStatus: string;
  equity?: PricePoint[];
  initialCapital: number | null;
  createdAt?: string;
  mode: Mode;
  observations?: PricePoint[];
};

export const PriceChart = memo(function PriceChart({
  history = emptyHistory,
  snapshot,
  status,
  portfolioStatus,
  equity = emptyHistory,
  initialCapital,
  createdAt,
  mode,
  observations = emptyHistory,
}: Props) {
  const [hours, setHours] = useState(1);
  const [basis, setBasis] = useState("market");
  const capital = basis === "capital" && mode === "PAPER";
  const market = useMemo(
    () =>
      chartSamples(
        [...history, ...observations],
        snapshot
          ? { at: snapshot.observedAt, price: snapshot.priceUsd }
          : undefined,
      ),
    [history, observations, snapshot],
  );
  const nav = useMemo(
    () =>
      capital
        ? chartSamples(
            equity,
            undefined,
            initialCapital != null && createdAt
              ? { at: createdAt, price: String(initialCapital) }
              : undefined,
          )
        : [],
    [capital, equity, initialCapital, createdAt],
  );
  const series = capital ? nav : market;
  const samples = useMemo(() => {
    const latest = series.at(-1);
    return latest
      ? series.filter((p) => p.time >= latest.time - hours * 3600000)
      : [];
  }, [series, hours]);
  const current = samples.at(-1);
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
      ) : (
        <Empty className="chart-empty">Awaiting recorded samples.</Empty>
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
      {mode === "PAPER" && (
        <div className="chart-basis" role="group" aria-label="Chart series">
          <Choice selected={!capital} onClick={() => setBasis("market")}>
            Market price
          </Choice>
          <Choice selected={capital} onClick={() => setBasis("capital")}>
            Portfolio growth
          </Choice>
        </div>
      )}
    </Card>
  );
});
