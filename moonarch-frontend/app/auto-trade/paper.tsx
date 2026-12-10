"use client";

import type { ScannerReading } from "./screener";
import { CopyContract } from "../ui/copy-contract";
import { displayUnits, marketCap, usdc } from "../ui/numbers";
import { Button, Card, CardHeader, Badge, Empty } from "../ui/components";
import { startTransition, useEffect, useState, useRef } from "react";
import { useLiveClock } from "../ui/use-live-clock";
import {
  appendObservation,
  type PricePoint,
  type MarketFeed,
} from "./market-data";

export const paperStrategies = [
  "AR-S1/micro-1",
  "AR-S2/micro-candidate-1",
  "AR-Sample/1",
] as const;
export type PaperStrategy = (typeof paperStrategies)[number];
export const strategyName = (policy: string) => policy.split("/")[0];

function exitTerms(profile?: string) {
  if (profile === "adaptive-growth/1") return { limits: "+51% then trail to 10× / −2%", hold: "90 min" };
  if (profile === "paper-growth/2") return { limits: "+51% net / −2%", hold: "90 min" };
  if (profile === "paper-growth/1") return { limits: "$5–$10 net / −2%", hold: "90 min" };
  return { limits: "+3% / −2%", hold: "180 s" };
}

type CapObservation = { usd: number; at: string };
export type Position = {
  entryCapUsd?: number;
  entryMarket?: CapObservation;
  exitMarket?: CapObservation;
  lastQuote?: { value: string; at: string; market?: CapObservation };
  policy?: PaperStrategy;
  researchRun?: string | null;
  id: string;
  screen: string;
  mint: string;
  symbol: string;
  state: string;
  quantity: string;
  openedAt: string;
  closedAt: string | null;
  reason: string;
  issue: string;
  value: string | null;
  valuedAt: string | null;
  realized: string | null;
  version: string;
  buyQuote: string;
  sellQuote: string | null;
  entryNotional?: string;
  exitProfile?: string;
};
type Posting = {
  id: string;
  position: string;
  side: string;
  cash: string;
  reserve: string;
  feeBuffer: string;
  fee: string;
  quantity: string;
  net: string;
};
export type Desk = {
  strategy?: PaperStrategy;
  sessionId: string;
  mode: string;
  state: string;
  version: string;
  sequence: string;
  asOf: string;
  cash: string | null;
  reserve: string | null;
  feeReserve: string | null;
  exposure: string | null;
  equity: string | null;
  realized: string | null;
  fees: string | null;
  growth?: {
    returnTargetPct?: number;
    maxReturnMultiple?: number;
    returnProfileClosed: number;
    returnTargetHits: number;
    modelSupport?: { hasModel: boolean; eligible: number; hasBounds: boolean; trialProbes?: number };
    modelPerformance?: { open: number; closed: number; wins: number; net: string };
    settledEquity: string;
    nextEntry: string;
    profitTargetMin: string;
    profitTargetMax: string;
    milestone: string;
    slotsUsed: number;
    slotsLimit: number;
    positionsAtTarget: number;
    positionsAboveTarget: number;
    closedPositions: number;
  } | null;
  Active: number;
  Closed: number;
  rows: Position[];
  recent: Position[];
  ledger: Posting[];
  history: { at: string; price: string | null }[];
  decisions: {
    screen: string;
    policy: PaperStrategy;
    aiModel?: string | null;
    action: string;
    score: number;
    reason: string;
    at: string;
  }[];
  localDecisions: number;
  budget: {
    cloudEnabled: boolean;
    dailyUsd: string;
    monthlyUsd: string;
    requests: number;
    spentUsd: string;
    reservedUsd: string;
  };
  heartbeat: string | null;
  recoveredAt: string | null;
  auditAt: string | null;
  fault: string;
};
const quoteClock = new Intl.DateTimeFormat("en-GB", { timeStyle: "medium", timeZone: "Asia/Jakarta" });
const quoteTime = (at: string) => quoteClock.format(Date.parse(at)) + " WIB";
export const navAmount = (price: string) => "$" + usdc.format(Number(price));
export const amount = (s: string | null | undefined) =>
  s == null ? "—" : displayUnits(s, 6, usdc);

function TradeValue({ label, units, market }: { label: string; units?: string | null; market?: CapObservation }) {
  return <td className="trade-value" data-label={label}>
    <span className="trade-amount">{units == null ? "—" : amount(units) + " USDC"}</span>{" "}
    <span className="trade-mcap" title="Market capitalization in USD">
      / {market ? marketCap.format(market.usd) : "—"} MCap
    </span>
  </td>;
}

export function portfolioValuationAt(positions: Position[], now: number) {
  let latest: string | null = null;
  for (const position of positions) {
    if (position.state === "BUY_PENDING") continue;
    if (position.value == null || !position.valuedAt) return null;
    const at = Date.parse(position.valuedAt);
    if (!Number.isFinite(at) || now - at > 2000) return null;
    if (latest === null || at > Date.parse(latest)) latest = position.valuedAt;
  }
  return latest;
}
export function useDesk(
  id: string | undefined,
  mode: string,
  includeMarket: boolean,
  includeScanner = false,
) {
  const [scanner, setScanner] = useState<ScannerReading | null>(null);
  const [market, setMarket] = useState<MarketFeed | null>(null);
  const [portfolio, set] = useState<{
    desk: Desk; valuations: PricePoint[]; lastEquity?: PricePoint; receivedAt: number;
  } | null>(null);
  const [connection, state] = useState("Connecting");
  const [notice, message] = useState("");
  const [busy, lock] = useState(false);
  const current = useRef("");
  const request = useRef({ intent: "", key: "" });
  useEffect(() => {
    if (!id) return;
    const session = id;
    let active = true,
      latestSequence = BigInt(-1),
      latestAt = 0;
    current.current = id;
    const abort = new AbortController();
    const params = new URLSearchParams({ mode, sessionId: id });
    if (includeScanner) params.set("scanner", "1");
    if (includeMarket) params.set("market", "1");
    let valuations: PricePoint[] = [];
    let lastEquity: PricePoint | undefined;
    let lastQuotes = new Map<string, NonNullable<Position["lastQuote"]>>();
    let sourceRows: Position[] | undefined;
    let displayRows: Position[] = [];
    let observations: PricePoint[] = [];
    let lastFrame = 0;
    let lastPoll = 0;
    function accept(p: Desk) {
      const seq = BigInt(p.sequence),
        at = Date.parse(p.asOf);
      if (
        active &&
        p.sessionId === session &&
        p.mode === mode &&
        (seq > latestSequence || (seq === latestSequence && at >= latestAt))
      ) {
        latestSequence = seq;
        latestAt = at;
        const holding = p.rows.some(row => row.state !== "BUY_PENDING");
        const valuedAt = holding ? portfolioValuationAt(p.rows, at) : p.asOf;
        if (p.equity != null && valuedAt) {
          lastEquity = { at: valuedAt, price: String(Number(p.equity) / 1e6) };
          const previous = valuations.at(-1);
          if (includeMarket && (holding || previous?.price !== lastEquity.price ||
            at - Date.parse(previous.at) >= 15000))
            valuations = appendObservation(valuations, valuedAt, lastEquity.price);
        } else {
          const archived = p.history.findLast(point => point.price != null);
          if (archived && (!lastEquity || Date.parse(archived.at) > Date.parse(lastEquity.at)))
            lastEquity = archived;
          const missingQuote = p.rows.some(row => row.state !== "BUY_PENDING" &&
            (!row.valuedAt || row.value == null || row.state === "STRANDED" || at - Date.parse(row.valuedAt) > 15000));
          if (includeMarket && missingQuote && valuations.at(-1)?.price !== null)
            valuations = appendObservation(valuations, p.asOf, null);
        }
        // Keep display quotes separate from the executable fields on the wire.
        if (sourceRows !== p.rows) {
          const nextQuotes = new Map<string, NonNullable<Position["lastQuote"]>>();
          displayRows = p.rows.map(row => {
            const key = row.id + "/" + row.quantity;
            const quote = row.value != null && row.valuedAt
              ? { value: row.value, at: row.valuedAt, market: row.exitMarket }
              : lastQuotes.get(key);
            if (!quote) return row;
            nextQuotes.set(key, quote);
            return { ...row, lastQuote: quote };
          });
          sourceRows = p.rows;
          lastQuotes = nextQuotes;
        }
        const receivedAt = Date.now();
        startTransition(() => set({ desk: { ...p, rows: displayRows }, valuations, lastEquity, receivedAt }));
        return true;
      }
      return false;
    }
    let stream: EventSource;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let streaming = false;
    function connect() {
      if (!active) return;
      let previous: Desk | null = null;
      stream = new EventSource("/api/paper/stream?" + params + "&compact=1");
      stream.onmessage = (e) => {
        if (!active) return;
        try {
          const frame = JSON.parse(e.data);
          if (
            frame.payload?.sessionId !== session ||
            frame.payload.mode !== mode
          )
            return;
          const payload = frame.payload;
          if (frame.type === "portfolio.update") {
            if (!previous || payload.sequence !== previous.sequence) {
              reconnect();
              return;
            }
            payload.history ??= previous.history;
            payload.rows ??= previous.rows;
            payload.recent ??= previous.recent;
            payload.ledger ??= previous.ledger;
            payload.decisions ??= previous.decisions;
          }
          previous = payload;
          accept(payload);
          startTransition(() => {
            if (includeScanner && frame.scanner) setScanner({ data: frame.scanner, receivedAt: Date.now() });
            if (includeMarket && frame.market?.lastAttempt) {
              const feed: MarketFeed = frame.market;
              if (feed.snapshot) {
                observations = appendObservation(observations, feed.snapshot.observedAt, feed.snapshot.priceUsd);
              }
              setMarket({ ...feed, history: observations });
            }
            state("Streaming");
          });
          lastFrame = Date.now();
          streaming = true;
        } catch {
          reconnect();
        }
      };
      stream.onerror = reconnect;
    }
    function reconnect() {
      stream.close();
      streaming = false;
      if (!active) return;
      state(Date.now() - lastPoll < 12000 ? "Polling" : "Reconnecting");
      clearTimeout(retry);
      // An HTTP error during API restart can close EventSource permanently.
      retry = setTimeout(connect, 3000);
    }
    connect();
    let reading = false;
    async function snapshot() {
      if (streaming) {
        if (Date.now() - lastFrame < 8000) return;
        reconnect();
      }
      if (reading) return;
      reading = true;
      try {
        const r = await fetch("/api/paper?" + params, {
          cache: "no-store",
          signal: abort.signal,
        });
        if (!r.ok) throw Error("Portfolio unavailable");
        if (accept(await r.json())) {
          lastPoll = Date.now();
          if (!streaming) state("Polling");
        }
      } catch {
        if (active && !streaming) state("Reconnecting");
      } finally {
        reading = false;
      }
    }
    void snapshot();
    const timer = setInterval(snapshot, 4000);
    return () => {
      active = false;
      current.current = "";
      clearInterval(timer);
      clearTimeout(retry);
      stream.close();
      abort.abort();
    };
  }, [id, mode, includeMarket, includeScanner]);
  const desk = portfolio?.desk;
  const data = desk?.sessionId === id && desk?.mode === mode ? desk : null;
  const connected = useLiveClock(now =>
    !!data && !!portfolio && (!now || now - portfolio.receivedAt < 12000),
    !!data,
  );
  async function command(
    action: string,
    pos?: Position,
    strategy?: PaperStrategy,
  ) {
    if (!data || busy) return;
    const version = pos?.version ?? data.version;
    const intent = [id, action, version, pos?.id, strategy].join("/");
    if (request.current.intent !== intent)
      request.current = { intent, key: crypto.randomUUID() };
    lock(true);
    message("");
    try {
      const r = await fetch("/api/paper", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          mode,
          sessionId: id,
          requestId: request.current.key,
          action,
          strategy,
          position: pos?.id,
          version,
        }),
      });
      if (!r.ok)
        throw Error(
          r.status === 409
            ? "State changed or engine not ready. Review the latest snapshot."
            : "Command unavailable. Retry.",
        );
      if (current.current === id) {
        message(
          strategy
            ? `Simulation strategy set to ${strategyName(strategy)}.`
            : "Simulation command accepted.",
        );
        request.current = { intent: "", key: "" };
      }
    } catch (e) {
      if (current.current === id)
        message(e instanceof Error ? e.message : "Command unavailable.");
    } finally {
      if (current.current === id) lock(false);
    }
  }
  return { data, valuations: data ? portfolio?.valuations : undefined, lastEquity: data ? portfolio?.lastEquity : undefined, market, scanner, connected, connection: data && !connected ? "Disconnected" : connection, command, notice, busy };
}
export function Trades({
  desk,
  closed,
  screeningCounts,
  command,
}: {
  desk: Desk | null;
  closed: boolean;
  screeningCounts?: { candidates: number; rejected: number; scanning: number };
  command: (action: string, p: Position) => void;
}) {
  const [older, setOlder] = useState<{
    rows: Position[];
    next: string;
    through: string;
    more: boolean;
  } | null>(null);
  const [error, setError] = useState(false);
  const [loading, setLoading] = useState(false);
  const [inspected, inspect] = useState<string | null>(null);
  const rows = closed ? (older?.rows ?? desk?.recent) : desk?.rows;
  const now = useLiveClock(time => time, !closed && !!rows?.length);
  async function next() {
    if (!desk || !rows?.length) return;
    setLoading(true);
    setError(false);
    try {
      const p = new URLSearchParams({
        sessionId: desk.sessionId,
        mode: desk.mode,
        stage: "CLOSED",
        after: rows[rows.length - 1].id,
        through: older?.through ?? desk.sequence,
      });
      const r = await fetch("/api/paper?" + p);
      if (!r.ok) throw Error();
      setOlder(await r.json());
    } catch {
      setError(true);
    } finally {
      setLoading(false);
    }
  }
  if (!rows) return <Empty>Session positions are unavailable.</Empty>;
  const columns = closed
    ? ["Token", "Entry value", "Exit value", "Exit reason", "Net realized P&L", "State", "Detail"]
    : [
        "Token / strategy",
        "Entry value",
        "Exit value",
        "Net P&L",
        "TP / SL",
        "Hold",
        "State",
        "Detail",
      ];
  const selected = rows.find((p) => p.id === inspected);
  const updatedAt = selected?.lastQuote?.at ?? selected?.valuedAt;
  const exitMarket = selected?.lastQuote?.market ?? selected?.exitMarket;
  const latestDecision = desk?.decisions?.[0];
  let emptyMessage = "No active trades in this session.";
  if (closed) {
    emptyMessage = "No reconciled exits in this session.";
  } else if (desk?.fault) {
    emptyMessage = `Entries are blocked. Engine fault: ${desk.fault.replaceAll("_", " ").toLowerCase()}.`;
  } else if (desk && desk.state !== "RUNNING") {
    emptyMessage = `No active trades. The ${desk.mode === "PAPER" ? "Paper" : "Live Market"} engine is ${desk.state.replaceAll("_", " ").toLowerCase()}. Open Auto Trade to resume entries.`;
  } else if (latestDecision?.action === "WAIT" && latestDecision.policy === desk?.strategy) {
    emptyMessage = `No active trades. Latest entry decision at ${quoteTime(latestDecision.at)}: WAIT (${latestDecision.reason.replaceAll("_", " ").toLowerCase()}).`;
  } else if (desk?.strategy === paperStrategies[0] && desk.state === "RUNNING" && screeningCounts?.candidates === 0) {
    const { rejected, scanning } = screeningCounts;
    emptyMessage = rejected
      ? `Waiting for a pool to pass AR-Shield. Open Rejected to inspect the checks for ${rejected} screened ${rejected === 1 ? "pool" : "pools"}.`
      : "Waiting for the first pool to pass AR-Shield.";
    if (scanning) emptyMessage += ` Awaiting screening: ${scanning}.`;
  }
  function values(p: Position) {
    const fresh =
      p.value != null &&
      p.valuedAt != null &&
      now - Date.parse(p.valuedAt) <= 2000;
    const quoted = closed ? p.value : p.lastQuote?.value;
    const proceeds = quoted == null ? null : BigInt(quoted) - BigInt(1000);
    const net = closed
      ? p.realized == null
        ? null
        : BigInt(p.realized)
      : proceeds === null
        ? null
        : proceeds - BigInt(p.entryNotional ?? "1000000") - BigInt(1000);
    return { fresh, proceeds, net };
  }
  function signed(v: bigint | null) {
    return v === null ? "—" : (v > 0 ? "+" : "") + amount(v.toString());
  }
  return (
    <div>
      <div className="tablewrap trade-list">
        <table className="activity-table lifecycle-table">
          <thead>
            <tr>
              {columns.map((col) => (
                <th key={col}>{col.toUpperCase()}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((p) => {
              const { proceeds, net } = values(p);
              const elapsed = Math.max(
                0,
                Math.floor((now - Date.parse(p.openedAt)) / 1000),
              );
              const age =
                Math.floor(elapsed / 60) +
                ":" +
                String(elapsed % 60).padStart(2, "0");
              return (
                <tr key={p.id}>
                  <td className="token-cell">
                    <span className="coin">{p.symbol?.[0] || "·"}</span>
                    {p.symbol || p.mint.slice(0, 8)}
                    <div className="tiny">
                      {strategyName(p.policy ?? paperStrategies[0])} · Solana
                    </div>
                    <CopyContract mint={p.mint} symbol={p.symbol} />
                  </td>
                  <TradeValue label="Entry value" units={p.entryNotional ?? "1000000"} market={p.entryMarket} />
                  <TradeValue label="Exit value" units={proceeds?.toString()} market={closed ? p.exitMarket : p.lastQuote?.market} />
                  {closed && <td data-label="Exit reason">{p.reason.replaceAll("_", " ")}</td>}
                  <td data-label={closed ? "Net realized P&L" : "Net P&L"} className={net === null ? "" : net < 0 ? "red" : "green"}>
                    {signed(net)}
                  </td>
                  {!closed && (
                    <>
                      <td data-label="TP / SL">{exitTerms(p.exitProfile).limits}</td>
                      <td data-label="Hold">{age}</td>
                    </>
                  )}
                  <td data-label="State">
                    <Badge
                      tone={
                        p.state === "STRANDED"
                          ? "bad"
                          : p.state.endsWith("PENDING")
                            ? "warn"
                            : "good"
                      }
                    >
                      {p.state}
                    </Badge>
                  </td>
                  <td className="trade-inspect">
                    <Button
                      variant="quiet"
                      aria-expanded={p.id === inspected}
                      aria-label={"Inspect position " + p.id}
                      onClick={() => inspect(p.id === inspected ? null : p.id)}
                    >
                      {p.id === inspected ? "Hide" : "Inspect"}
                    </Button>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {!rows.length && <Empty>{emptyMessage}</Empty>}
      {selected && (
        <div className="trade-detail paper-position">
          <CardHeader title={(selected.symbol || "Position #" + selected.id) + " details"}>
            <small className="tiny position-update">
              {updatedAt ? <>Quote updated <time dateTime={updatedAt}>{quoteTime(updatedAt)}</time></> : "Awaiting first quote"}
            </small>
          </CardHeader>
          <dl className="kv">
            <dt>Position / screen</dt>
            <dd>
              #{selected.id} · {selected.policy ?? paperStrategies[0]} · #
              {selected.screen}
            </dd>
            <dt>Mint</dt>
            <dd>{selected.mint}</dd>
            <dt>Simulated quantity</dt>
            <dd>{selected.quantity} raw units</dd>
            <dt>Entry / modeled fee per fill</dt>
            <dd>{amount(selected.entryNotional ?? "1000000")} USDC / 0.001 USDC</dd>
            {selected.entryMarket && <>
              <dt>Entry market cap</dt>
              <dd>{marketCap.format(selected.entryMarket.usd)} · {quoteTime(selected.entryMarket.at)}</dd>
            </>}
            {exitMarket && <>
              <dt>{closed ? "Exit market cap" : "Observed market cap"}</dt>
              <dd>{marketCap.format(exitMarket.usd)} · {quoteTime(exitMarket.at)}</dd>
            </>}
            {selected.entryCapUsd && exitMarket && <>
              <dt>Market cap relative to entry</dt>
              <dd>{(exitMarket.usd / selected.entryCapUsd).toFixed(2)}×</dd>
            </>}
            <dt>Exit profile</dt>
            <dd>{selected.exitProfile ?? "micro/1"}</dd>
            <dt>TP / SL / hold limit</dt>
            <dd>{exitTerms(selected.exitProfile).limits} / {exitTerms(selected.exitProfile).hold}</dd>
            {selected.exitProfile === "adaptive-growth/1" && <>
              <dt>Adaptive exit</dt>
              <dd>At +51% net, hold while market cap is at least 1.5× entry, five-minute price is rising and buys exceed sells. Trail 80% of peak net gain. At 10× market cap, sell if the quote still clears +51%. A 10× net position value also triggers a full exit.</dd>
            </>}
            {selected.exitProfile === "paper-growth/1" && <>
              <dt>Momentum exit</dt>
              <dd>At $5 net, fresh momentum can extend the hold. The exit threshold follows 80% of peak net profit with a $5 floor, up to the $10 target.</dd>
            </>}
            <dt>Opened</dt>
            <dd>{new Date(selected.openedAt).toLocaleString()}</dd>
            {selected.closedAt && (
              <>
                <dt>Closed</dt>
                <dd>{new Date(selected.closedAt).toLocaleString()}</dd>
              </>
            )}
            <dt>Exit reason</dt>
            <dd>{selected.reason || "Monitoring"}</dd>
            <dt>Quote status</dt>
            <dd>
              {selected.issue ||
                (closed
                  ? "Reconciled"
                  : values(selected).fresh
                    ? "Fresh"
                    : "Awaiting fresh quote")}
            </dd>
            <dt>Buy / sell quote IDs</dt>
            <dd>
              {selected.buyQuote} / {selected.sellQuote ?? "—"}
            </dd>
            {closed && (
              <>
                <dt>Gross exit proceeds</dt>
                <dd>{amount(selected.value)} USDC</dd>
                <dt>Reconciled residual</dt>
                <dd>0 raw units</dd>
              </>
            )}
          </dl>
          {!closed &&
            !selected.reason &&
            ["OPEN", "STRANDED"].includes(selected.state) && (
              <Button onClick={() => command("exit", selected)}>
                Full simulated exit
              </Button>
            )}
        </div>
      )}
      {closed && (older ? older.more : (desk?.Closed ?? 0) > rows.length) && (
        <Button disabled={loading} onClick={next}>
          Older exits
        </Button>
      )}
      {older && <Button onClick={() => setOlder(null)}>Latest exits</Button>}
      {error && <p role="alert">Could not read older exits.</p>}
    </div>
  );
}
export function EngineHealth({
  desk,
  connection,
}: {
  desk: Desk | null;
  connection: string;
}) {
  const overdue = useLiveClock(now => !!desk?.heartbeat && now - Date.parse(desk.heartbeat) > 12000, !!desk?.heartbeat);
  return (
    <Card id="engine-health">
      <CardHeader title="Engine health" />
      <dl className="kv">
        <dt>Portfolio stream</dt>
        <dd>{connection}</dd>
        <dt>Exit worker</dt>
        <dd>
          {!desk?.heartbeat
            ? "Awaiting heartbeat"
            : overdue
              ? "Overdue"
              : "Healthy"}
        </dd>
        <dt>Recovery completed</dt>
        <dd>
          {desk?.recoveredAt
            ? new Date(desk.recoveredAt).toLocaleTimeString()
            : "—"}
        </dd>
        <dt>Ledger audit</dt>
        <dd>{desk?.fault || (desk?.auditAt ? "Reconciled" : "—")}</dd>
      </dl>
    </Card>
  );
}

export function AiUsage({ desk }: { desk: Desk | null }) {
  return (
    <Card id="ai-usage">
      <CardHeader title="AI usage &amp; cost" />
      <dl className="kv">
        <dt>Cloud inference</dt>
        <dd>
          {desk?.budget
            ? desk.budget.cloudEnabled
              ? "Enabled"
              : "Disabled"
            : "—"}
        </dd>
        <dt>Cloud requests / spend (month UTC)</dt>
        <dd>
          {desk?.budget
            ? `${desk.budget.requests} / $${desk.budget.spentUsd}`
            : "—"}
        </dd>
        <dt>Pending charges (month UTC)</dt>
        <dd>{desk?.budget ? `$${desk.budget.reservedUsd}` : "—"}</dd>
        <dt>Daily / monthly budget</dt>
        <dd>
          {desk?.budget
            ? `$${desk.budget.dailyUsd} / $${desk.budget.monthlyUsd}`
            : "—"}
        </dd>
        <dt>Session decisions</dt>
        <dd>{desk?.localDecisions ?? "—"}</dd>
      </dl>
    </Card>
  );
}

export function PaperLedger({ desk }: { desk: Desk | null }) {
  if (!desk) return null;
  return (
    <Card className="stack" id="paper-ledger">
      <CardHeader title={desk.mode === "PAPER" ? "Paper ledger" : "Live Market simulation ledger"} />
      {desk.ledger.length ? (
        <div className="tablewrap">
          <table className="activity-table">
            <thead>
              <tr>
                {[
                  "Posting",
                  "Position",
                  "Fill",
                  "Cash Δ",
                  "Reserve Δ",
                  "Fee buffer Δ",
                  "Fee",
                  "Token units Δ",
                ].map((t) => (
                  <th key={t}>{t}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {desk.ledger.map((l) => (
                <tr key={l.id}>
                  <td>#{l.id}</td>
                  <td>#{l.position}</td>
                  <td>{l.side}</td>
                  <td>{amount(l.cash)}</td>
                  <td>{amount(l.reserve)}</td>
                  <td>{amount(l.feeBuffer)}</td>
                  <td>{amount(l.fee)}</td>
                  <td>{l.quantity}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <Empty>Awaiting the first simulated fill.</Empty>
      )}
    </Card>
  );
}
