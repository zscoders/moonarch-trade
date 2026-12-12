"use client";

import { Badge, Button, Card, CardHeader, Note } from "../ui/components";
import { useLiveClock } from "../ui/use-live-clock";
import { date, human, usd, type Book } from "./model";

export type BlitzRun = Pick<Book, "sessionId" | "version" | "state" | "fault" | "healthy" | "equity" | "realized" | "fees" | "open" | "closed" | "wins" | "evaluated"> & {
  startedAt: string;
  endsAt: string;
  ended: boolean;
  nextEntry: number;
  settled: number;
  signals: number;
  targets: number;
  entries10m: number;
  curve: number[];
  lastDecision: { action: string; reason: string; at: string; symbol: string; score: number } | null;
  trades: { id: string; openedAt: string; closedAt: string | null; symbol: string; size: number; net: number | null; state: string; reason: string }[];
};

function countdown(seconds: number) {
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    .map((n) => String(n).padStart(2, "0")).join(":");
}

function BalanceChart({ curve }: { curve: number[] }) {
  const values = [30_000_000, ...curve];
  const low = Math.min(...values);
  const span = Math.max(...values) - low;
  const y = (v: number) => span ? 64 - (v - low) * 56 / span : 36;
  const points = values.map((v, i) => [i * 400 / Math.max(1, curve.length), y(v)].join(",")).join(" ");
  return <div className="b24-chart">
    <span>Settled balance · USDC</span>
    <svg viewBox="0 0 400 72" role="img" aria-label={curve.length ? "Balance after each closed position" : "Awaiting first closed position"} preserveAspectRatio="none">
      <path d={`M0 ${y(values[0])} H400`} stroke="currentColor" strokeDasharray="4 4" opacity=".6" />
      <polyline points={points} fill="none" stroke={values[values.length - 1] >= values[0] ? "#56d8b4" : "#f17e94"} strokeWidth="2" vectorEffect="non-scaling-stroke" />
    </svg>
    <div><span>Start 30.00</span><span>{curve.length ? usd(values[values.length - 1]) : "No closed trades"}</span></div>
  </div>;
}

export function Blitz24({ run, pending, error, notice, toggle }: {
  run: BlitzRun;
  pending: boolean;
  error: boolean;
  notice: string;
  toggle: () => void;
}) {
  const remaining = useLiveClock((t) => t ? Math.max(0, Math.ceil((Date.parse(run.endsAt) - t) / 1000)) : null);
  const ended = run.ended || remaining === 0;
  const running = run.state === "RUNNING";
  const status = error ? "Data delayed" : ended ? run.open ? "Awaiting settlement" : "Complete"
    : run.fault || (!run.healthy ? "Worker delayed" : running ? "Running" : "Paused");
  const latest = run.lastDecision;
  const size = !ended && !run.open && run.nextEntry > 0 ? run.nextEntry : null;
  return <Card className="stack">
    <CardHeader title="Blitz · 24h compounding"><Badge tone="accent">Paper only</Badge></CardHeader>
    <div className="b24-state">
      <strong>{status}{!ended && remaining !== null ? " · " + countdown(remaining) + " left" : ""}</strong>
      <span>{date(run.startedAt)} – {date(run.endsAt)}</span>
    </div>
    <div className="b24-overview">
      <BalanceChart curve={run.curve} />
      <div className="b24-metrics">
        <div>Settled · USDC<strong>{usd(run.settled)}</strong></div>
        <div>Realized · USDC<strong>{usd(run.realized)}</strong></div>
        <div>Net return<strong>{(run.realized / 300000).toFixed(2)}%</strong></div>
        <div>Equity · USDC<strong>{usd(run.equity)}</strong></div>
        <div>Entries · 10m<strong>{run.entries10m} / 5</strong></div>
        <div>Target hits<strong>{run.targets} / {run.closed}</strong></div>
      </div>
    </div>
    <Note>Separate 30 USDC account. One position at a time, sized at ⅓ of settled balance.
      {" "}Target +50% net · Stop −2% · Time limit 100s · Earlier security exits can apply.
      {" "}Each exit requires a fresh sell quote. Pausing leaves the 24h clock running.</Note>
    <div className="b24-state">
      <strong>{ended ? run.open ? "Entries closed · Exit pending" : "Final balance " + usd(run.settled) + " USDC"
        : run.open ? "Monitoring open position" : run.entries10m >= 5 ? "10-minute limit reached"
        : size ? "Entry " + usd(size) + " · Target +" + usd(Math.ceil(size / 2)) + " USDC" : "Capital unavailable"}</strong>
      {!ended && <Button disabled={pending || error || (!running && (!run.healthy || !!run.fault))} onClick={toggle}>{running ? "Pause Blitz 24h" : "Resume Blitz 24h"}</Button>}
    </div>
    {notice && <Note role="status">{notice}</Note>}
    <Note>{run.evaluated} scored · {run.signals} signals · {run.closed} closed · {run.wins} wins · {usd(run.fees)} USDC fees</Note>
    {latest && <Note>Latest · {date(latest.at)} · {latest.symbol} · {latest.score}/100 · {latest.action === "BUY" ? "BUY INTENT" : latest.action} · {human(latest.reason)}</Note>}
    {!!run.trades.length && <details className="pa-archive"><summary>Recent Blitz 24h positions</summary>
      <div className="tablewrap"><table><thead><tr><th>Opened</th><th>Token</th><th>Entry · USDC</th><th>State</th><th>Exit reason</th><th>Net · USDC</th></tr></thead>
        <tbody>{run.trades.map(t => <tr key={t.id}><td>{date(t.openedAt)}</td><td>{t.symbol}</td><td>{usd(t.size)}</td><td>{human(t.state)}</td><td>{human(t.reason) || "—"}</td><td>{t.net === null ? "—" : usd(t.net)}</td></tr>)}</tbody></table></div>
    </details>}
  </Card>;
}
