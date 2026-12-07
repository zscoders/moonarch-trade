"use client";

import { useEffect, useState } from "react";
import { Badge, Button, Card, CardHeader, Empty, Note } from "../ui/components";

type Scan = {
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
  counts: { discovered: number; smallCap: number; midCap: number; scanning: number; candidates: number; rejected: number };
  recent: Scan[];
  watchlist: Scan[];
};

const time = new Intl.DateTimeFormat("en-GB", { timeStyle: "medium", timeZone: "Asia/Jakarta" });
const dollars = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", notation: "compact", maximumFractionDigits: 1 });
const change = new Intl.NumberFormat("en-US", { signDisplay: "exceptZero", maximumFractionDigits: 2 });
const tokenName = (scan: Scan) => scan.symbol || scan.mint.slice(0, 8);
const gateName = (code: string) => code.toLowerCase().replaceAll("_", " ");
const evidence = (row: Scan) => "/api/tokens?" + new URLSearchParams({ mint: row.mint, snapshot: row.snapshot });

function ScreenRow({ scan }: { scan: Scan }) {
  const blocks = scan.gates.filter((gate) => gate.status !== "PASS");
  const first = blocks.find((gate) => gate.status === "RISK") ?? blocks[0];
  return (
    <details className="scan-row">
      <summary>
        <time dateTime={scan.asOf} title={new Date(scan.asOf).toLocaleString()}>{time.format(new Date(scan.asOf))}</time>
        <span className="scan-token"><strong>{tokenName(scan)}</strong><small>#{scan.snapshot} · {scan.dex}</small></span>
        <span className="scan-reason">{first ? gateName(first.code) : scan.verdict === "PASS" ? "Required checks passed" : "See screening evidence"}{blocks.length > 1 && <small> +{blocks.length - 1}</small>}</span>
        <Badge tone={scan.verdict === "PASS" ? "good" : "bad"}>{scan.verdict}</Badge>
      </summary>
      <div className="scan-evidence">
        {blocks.map((gate) => (
          <p key={gate.group + gate.code + gate.reason}>
            <strong>{gate.status === "RISK" ? "Risk" : "Unverified"} · {gate.group}</strong> {gate.reason}
          </p>
        ))}
        <a href={evidence(scan)} target="_blank" rel="noreferrer">Snapshot #{scan.snapshot} evidence ↗</a>
      </div>
    </details>
  );
}

export type ScannerReading = { data: Scanner; receivedAt: number };

export function Screener({ clock, pushed, streaming }: { clock: number; pushed: ScannerReading | null; streaming: boolean }) {
  const [polled, setRead] = useState<ScannerReading | null>(null);
  const streamFresh = streaming && !!pushed && clock - pushed.receivedAt < 22_000;
  const read = pushed && (!polled || Date.parse(pushed.data.asOf) >= Date.parse(polled.data.asOf)) ? pushed : polled;
  const [offline, setOffline] = useState(false);
  const [all, setAll] = useState(false);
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
  else if (!data) watchEmpty = "Loading momentum observations…";
  else if (data.watchlist.length && !watches.length)
    watchEmpty = "Watch observations expired. Waiting for the next market reading.";
  else if (!rows.some((row) => freshPair(row) && row.marketCapUsd != null && row.change5mPct != null && row.buys5m != null && row.sells5m != null))
    watchEmpty = "Waiting for recent screens with a fresh market cap, price change and trade counts.";
  return (
    <div className="grid gtrade market-scanner">
      <Card aria-labelledby="scanner-title">
        <CardHeader title="Market scanner" id="scanner-title">
          <Badge tone={(offline && !streamFresh) || delayed ? "warn" : latest ? "good" : ""}>{status}</Badge>
        </CardHeader>
        {data && <div className="scan-stats"><span><strong>{data.counts.discovered}</strong> pools discovered</span><span title="Market cap at discovery, $100k to under $1M"><strong>{data.counts.smallCap}</strong> small-cap</span><span title="Market cap at discovery, $1M to $50M"><strong>{data.counts.midCap}</strong> mid-cap</span><span><strong>{data.screens15m}</strong> screens · 15m</span><span><strong>{data.pools15m}</strong> pools · 15m</span><span><strong>{data.counts.scanning}</strong> awaiting screening</span></div>}
        {!!data?.discoveries?.length && <details className="scan-discoveries">
          <summary>Latest pool discovery · {data.discoveries[0].symbol || data.discoveries[0].pool.slice(0, 8)} · {time.format(new Date(data.discoveries[0].at))} WIB</summary>
          {data.discoveries.map((p) => <p key={p.sequence}><time dateTime={p.at}>{time.format(new Date(p.at))}</time> · {p.symbol || p.pool.slice(0, 8)} · {p.dex}</p>)}
        </details>}
        {rows.length ? (
          <>
            <div className="scan-columns scan-labels" aria-hidden="true"><span>Time · WIB</span><span>Token / screen</span><span>Gate result</span><span>Shield</span></div>
            {(all ? rows : rows.slice(0, 4)).map((scan) => <ScreenRow key={scan.snapshot} scan={scan} />)}
            {rows.length > 4 && <Button variant="quiet" className="scan-more" aria-expanded={all} onClick={() => setAll(!all)}>{all ? "Show latest four" : "Show all " + rows.length + " screens"}</Button>}
          </>
        ) : <Empty role="status">{offline ? "Screening feed unavailable. Reconnecting…" : data ? "Awaiting the first completed screen." : "Loading recorded screens…"}</Empty>}
      </Card>
      <Card aria-labelledby="watch-title">
        <CardHeader title="Momentum watch" id="watch-title"><Badge tone={offline ? "warn" : ""}>{offline ? "Disconnected" : "5 min"}</Badge></CardHeader>
        <Note>$100k–$50M cap · Rising price and more buys than sells over 5m. Ranked by price change.</Note>
        {watches.length ? (
          <div className="tablewrap watch-table"><table>
            <thead><tr><th>Token</th><th>Mcap</th><th>5m</th><th>Shield</th></tr></thead>
            <tbody>{watches.map((scan) => (
              <tr key={scan.pool}>
                <td><a href={evidence(scan)} target="_blank" rel="noreferrer" aria-label={"View " + tokenName(scan) + " screening evidence"}>{tokenName(scan)} ↗</a><small>{scan.dex} · {time.format(new Date(scan.pairAt!))} WIB</small></td>
                <td>{scan.marketCapUsd == null ? "—" : dollars.format(scan.marketCapUsd)}</td>
                <td className="green">{scan.change5mPct == null ? "—" : change.format(scan.change5mPct) + "%"}</td>
                <td><Badge tone={scan.verdict === "PASS" ? "good" : "bad"}>{scan.verdict}</Badge></td>
              </tr>
            ))}</tbody>
          </table></div>
        ) : <Empty>{watchEmpty}</Empty>}
        {data && <Note className="watch-counts">Latest AR-Shield result per pool · {data.counts.candidates} passed · {data.counts.rejected} blocked</Note>}
      </Card>
    </div>
  );
}
