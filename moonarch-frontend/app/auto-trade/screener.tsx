"use client";

import { memo, useEffect, useState } from "react";
import { Badge, Card, CardHeader, Empty, Note } from "../ui/components";
import { Icon } from "../ui/icons";
import { CopyContract } from "../ui/copy-contract";
import { marketCap } from "../ui/numbers";
import { useLiveClock } from "../ui/use-live-clock";
import { Skeleton } from "../ui/skeleton";

type Scan = {
  sampleEligible: boolean;
  momentumScan?: boolean;
  queueScan?: boolean;
  preflightReason?: string;
  paperAction?: string;
  paperReason?: string;
  liveSignal?: string;
  liveReason?: string;
  snapshot: string;
  mint: string;
  pool: string;
  symbol: string;
  dex: string;
  asOf: string;
  pairAt: string | null;
  verdict: "PASS" | "BLOCK";
  gates: { group: string; status: "PASS" | "RISK" | "UNKNOWN"; code: string; reason: string }[];
  marketCapUsd: number | null;
  change5mPct: number | null;
  change1hPct: number | null;
  buys5m: number | null;
  sells5m: number | null;
};
type Scanner = {
  asOf: string;
  through: string;
  discoveries: { sequence: string; pool: string; symbol: string; dex: string; at: string }[];
  screens15m: number;
  pools15m: number;
  preflight15m?: number;
  queueChecks15m?: number;
  counts: { discovered: number; smallCap: number; midCap: number; scanning: number; candidates: number; rejected: number };
  recent: Scan[];
  watchlist: Scan[];
};

const time = new Intl.DateTimeFormat("en-GB", { timeStyle: "medium", timeZone: "Asia/Jakarta" });
const count = new Intl.NumberFormat("en-US");
const change = new Intl.NumberFormat("en-US", { signDisplay: "exceptZero", maximumFractionDigits: 2 });
const tokenName = (scan: Scan) => scan.symbol || scan.mint.slice(0, 8);
const gateName = (code: string) => code.toLowerCase().replaceAll("_", " ");
const evidence = (row: Scan) => "/api/tokens?" + new URLSearchParams({ mint: row.mint, snapshot: row.snapshot });

function paperOutcome(scan: Scan) {
  if (scan.preflightReason) return "Skipped before full screening · " + gateName(scan.preflightReason);
  switch (scan.paperReason) {
    case "SLOT_OCCUPIED_AT_SIGNAL": return "Slot occupied at BUY signal";
    case "NO_ENTRY_RECORDED": return "BUY signal expired without a recorded entry";
    case "AWAITING_ENTRY": return "BUY signal awaiting entry";
    case "AR_SHIELD_BLOCK": return "Skipped by AR-Shield";
  }
  if (scan.paperAction) return [scan.paperAction, scan.paperReason && gateName(scan.paperReason)].filter(Boolean).join(" · ");
  if (scan.verdict === "BLOCK" && !scan.sampleEligible) return "Skipped by AR-Shield";
  return "No AR-S2 result recorded";
}

function liveOutcome(scan: Scan) {
  if (scan.verdict !== "PASS") return "Full AR-Shield pass required";
  if (!scan.liveSignal) return "No AR-S2 signal recorded";
  return [scan.liveSignal, scan.liveReason && gateName(scan.liveReason)].filter(Boolean).join(" · ");
}

const ScreenRow = memo(function ScreenRow({ scan }: { scan: Scan }) {
  const blocks = scan.gates.filter((gate) => gate.status !== "PASS");
  const first = blocks.find((gate) => gate.status === "RISK") ?? blocks[0];
  const [expanded, setExpanded] = useState(false);
  const name = tokenName(scan);
  const reason = scan.preflightReason ? gateName(scan.preflightReason) : first ? gateName(first.code) : scan.verdict === "PASS" ? "Required checks passed" : "See screening evidence";
  const observed = time.format(new Date(scan.asOf));
  return (
    <>
      <tr>
        <td><strong className="feed-symbol" title={name}>{name}</strong><CopyContract mint={scan.mint} symbol={name} />{(scan.momentumScan || scan.queueScan) && <small className="feed-meta">{scan.queueScan ? "Queue scan" : "Momentum scan"}</small>}</td>
        <td>
          <button type="button" className="gate-detail" aria-expanded={expanded}
            aria-label={`Inspect screen #${scan.snapshot} for ${name}`} title={reason} onClick={() => setExpanded(!expanded)}>
            <Icon name="chevron" size={12} /><span>{reason}</span>{blocks.length > 1 && <small>+{blocks.length - 1}</small>}
          </button>
          <small className="feed-meta">PAPER · {paperOutcome(scan)}</small>
          <small className="feed-meta">#{scan.snapshot} · {scan.dex}<time className="inline-time" dateTime={scan.asOf}> · {observed}</time></small>
        </td>
        <td className="feed-shield"><Badge tone={scan.verdict === "PASS" ? "good" : "bad"}>{scan.verdict}</Badge></td>
        <td className="scan-time"><time dateTime={scan.asOf}>{observed}</time></td>
      </tr>
      {expanded && <tr><td colSpan={4} className="evidence-cell">
        <div className="scan-evidence">
          <strong>Live AR-S2 · {liveOutcome(scan)}</strong>
          {scan.sampleEligible && <strong>Sample eligible</strong>}
          {blocks.map(gate => <p key={gate.group + gate.code + gate.reason}>
            <strong>{gate.status === "RISK" ? "Risk" : "Unverified"} · {gate.group}</strong> {gate.reason}
          </p>)}
          <a href={evidence(scan)} target="_blank" rel="noreferrer">Snapshot #{scan.snapshot} evidence ↗</a>
        </div>
      </td></tr>}
    </>
  );
});

export type ScannerReading = { data: Scanner; receivedAt: number };

function DiscoveryList({ pools }: { pools: Scanner["discoveries"] }) {
  const [mints, setMints] = useState<Record<string, string>>({});
  const newest = pools[0].sequence;
  const oldest = pools[pools.length - 1].sequence;
  useEffect(() => {
    const controller = new AbortController();
    const params = new URLSearchParams({
      source: "discovery", after: String(BigInt(oldest) - BigInt(1)), through: newest, limit: "4",
    });
    async function read() {
      try {
        const res = await fetch("/api/replay?" + params, { signal: controller.signal });
        if (!res.ok) return;
        const page: { events: { sequence: string; kind: string; payload: { baseToken?: { address?: string } } }[] } = await res.json();
        const found: Record<string, string> = {};
        for (const event of page.events) {
          const mint = event.payload?.baseToken?.address;
          if (event.kind === "pool.discovered" && mint) found[event.sequence] = mint;
        }
        if (!controller.signal.aborted) setMints(found);
      } catch { /* Discovery rows stay readable if the archive is offline. */ }
    }
    void read();
    return () => controller.abort();
  }, [newest, oldest]);
  const latest = pools[0];
  return <details className="scan-discoveries">
    <summary>Latest pool discovery · {latest.symbol || latest.pool.slice(0, 8)} · {time.format(new Date(latest.at))} WIB</summary>
    {pools.map(p => <p key={p.sequence}>
      <time dateTime={p.at}>{time.format(new Date(p.at))}</time> · {p.symbol || p.pool.slice(0, 8)} · {p.dex}{" "}
      {mints[p.sequence] && <CopyContract mint={mints[p.sequence]} symbol={p.symbol} />}
    </p>)}
  </details>;
}

export const Screener = memo(function Screener({ pushed, streaming }: { pushed: ScannerReading | null; streaming: boolean }) {
  const clock = useLiveClock(time => time);
  const [polled, setRead] = useState<ScannerReading | null>(null);
  const streamFresh = streaming && !!pushed && clock - pushed.receivedAt < 22_000;
  const read = pushed && (!polled || Date.parse(pushed.data.asOf) >= Date.parse(polled.data.asOf)) ? pushed : polled;
  const [offline, setOffline] = useState(false);
  useEffect(() => {
    if (streamFresh) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      try {
        const res = await fetch("/api/screener", { cache: "no-store", signal: controller.signal });
        if (!res.ok) throw Error("Screening unavailable");
        const data: Scanner = await res.json();
        if (!controller.signal.aborted) {
          setRead({ data, receivedAt: Date.now() });
          setOffline(false);
        }
      } catch {
        if (!controller.signal.aborted) setOffline(true);
      } finally {
        if (!controller.signal.aborted) timer = setTimeout(poll, 4000);
      }
    }
    void poll();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [streamFresh]);
  const data = read?.data;
  const now = read ? Date.parse(read.data.asOf) + Math.max(0, clock - read.receivedAt) : 0;
  const latest = data?.recent[0];
  const delayed = latest && now - Date.parse(latest.asOf) >= 120_000;
  const status = offline && !streamFresh ? "Disconnected" : !read ? "Connecting" : !latest ? "Awaiting first screen" : delayed ? "No screen in 2 min" : streamFresh ? "Streaming" : "Polling";
  const rows = data?.recent ?? [];
  function freshPair(scan: Scan) {
    const age = scan.pairAt ? now - Date.parse(scan.pairAt) : NaN;
    return age >= 0 && age <= 300_000;
  }
  const watches = data?.watchlist.filter(freshPair) ?? [];
  let watchEmpty = "No fresh pool meets the momentum filters.";
  if (offline && !streamFresh) watchEmpty = "Watchlist connection lost.";
  else if (data?.watchlist.length && !watches.length)
    watchEmpty = "Watch observations expired. Waiting for the next market reading.";
  else if (!rows.some((row) => freshPair(row) && row.marketCapUsd != null && row.change5mPct != null && row.buys5m != null && row.sells5m != null))
    watchEmpty = "Waiting for recent screens with a fresh market cap, price change and trade counts.";
  return (
    <div className="grid gtrade market-scanner">
      <Card className="feed-panel" aria-labelledby="scanner-title">
        <CardHeader title="Market scanner" id="scanner-title">
          <Badge tone={(offline && !streamFresh) || delayed ? "warn" : latest ? "good" : ""}>{status}</Badge>
        </CardHeader>
        <dl className="scan-stats">
          {([
            ["Discovered", data?.counts.discovered, "All discovered pools"],
            ["Small-cap", data?.counts.smallCap, "$100k to under $1M at discovery"],
            ["Mid-cap", data?.counts.midCap, "$1M to $50M at discovery"],
            ["Queued", data?.counts.scanning, "Awaiting screening"],
            ["Checks · 15m", data?.screens15m, "Full screens and early skips in the last 15 minutes"],
            ["Pools · 15m", data?.pools15m, "Distinct pools screened in the last 15 minutes"],
          ] as const).map(([label, value, title]) => <div key={label} title={title}>
            <dt>{label}</dt><dd>{value == null ? "—" : count.format(value)}</dd>
          </div>)}
        </dl>
        {data && <Note>{count.format(data.screens15m - (data.preflight15m ?? 0))} full screens · {count.format(data.preflight15m ?? 0)} early skips · {count.format(data.queueChecks15m ?? 0)} queue checks in 15m</Note>}
        <div className="feed-scroll" role="region" aria-label="Recent screens" tabIndex={0}>
          {!!data?.discoveries?.length && <DiscoveryList pools={data.discoveries} />}
          {rows.length ? (
            <table className="activity-table feed-table scan-table">
              <thead><tr><th scope="col">Token</th><th scope="col">Gate result</th><th scope="col" className="feed-shield">Shield</th><th className="scan-time" scope="col">Time · WIB</th></tr></thead>
              <tbody>{rows.map(scan => <ScreenRow key={scan.snapshot} scan={scan} />)}</tbody>
            </table>
          ) : !data && !offline ? <Skeleton variant="table" label="Loading market scanner" /> :
            <Empty role="status">{offline ? "Screening feed unavailable. Reconnecting…" : "Awaiting the first completed screen."}</Empty>}
        </div>
      </Card>
      <Card className="feed-panel" aria-labelledby="watch-title">
        <CardHeader title="Momentum watch" id="watch-title"><Badge tone={offline && !streamFresh ? "warn" : ""}>{offline && !streamFresh ? "Disconnected" : "5 min"}</Badge></CardHeader>
        <Note>$100k–$50M cap · Rising price and more buys than sells over 5m.</Note>
        <div className="feed-scroll" role="region" aria-label="Momentum rankings" tabIndex={0}>
          {watches.length ? (
            <table className="activity-table feed-table watch-table">
              <thead><tr><th scope="col">Token</th><th scope="col">Mcap</th><th scope="col" aria-sort="descending">5m ↓</th><th scope="col" className="feed-shield">Shield</th></tr></thead>
              <tbody>{watches.map(scan => (
                <tr key={scan.pool}>
                  <td>
                    <a className="feed-symbol" title={tokenName(scan)} href={evidence(scan)} target="_blank" rel="noreferrer" aria-label={"View " + tokenName(scan) + " screening evidence"}>{tokenName(scan)} ↗</a>
                    <CopyContract mint={scan.mint} symbol={tokenName(scan)} />
                    <small className="feed-meta">PAPER · {paperOutcome(scan)}</small>
                  </td>
                  <td title={scan.dex + " · " + time.format(new Date(scan.pairAt!)) + " WIB"}>{scan.marketCapUsd == null ? "—" : marketCap.format(scan.marketCapUsd)}</td>
                  <td className="green">{scan.change5mPct == null ? "—" : change.format(scan.change5mPct) + "%"}</td>
                  <td className="feed-shield"><Badge tone={scan.verdict === "PASS" ? "good" : "bad"}>{scan.verdict}</Badge></td>
                </tr>
              ))}</tbody>
            </table>
          ) : !data && !offline ? <Skeleton variant="table" label="Loading momentum watch" /> : <Empty>{watchEmpty}</Empty>}
        </div>
        <Note className="watch-counts">{data ? `${count.format(data.counts.candidates)} passed · ${count.format(data.counts.rejected)} blocked` : "Awaiting AR-Shield counts"} · Latest result per pool</Note>
      </Card>
    </div>
  );
});
