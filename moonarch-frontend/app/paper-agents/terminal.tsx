"use client";

import { useMemo, useState, type CSSProperties } from "react";
import { useLiveClock } from "../ui/use-live-clock";
import { Badge, Card } from "../ui/components";
import { human, name, usd, rationale, type Board } from "./model";
import { TokenChart } from "./token-chart";
import {
  mergeEvents,
  type AgentEvent,
  type AgentScan,
  type Token,
  type useAgentStream,
} from "./use-agent-stream";

const profiles = [
  { policy: "AR-Blitz/2", role: "Momentum", color: "#f4bc60", icon: "↗" },
  { policy: "AR-Sage/2", role: "Pullback", color: "#88baff", icon: "↳" },
  { policy: "AR-Hype/2", role: "Trending", color: "#da9afb", icon: "✳" },
  { policy: "AR-Hex/2", role: "On-chain", color: "#56d8b4", icon: "⬡" },
  { policy: "AR-Ghost/2", role: "Accumulation", color: "#a7abe9", icon: "◎" },
];
const jakartaTime = new Intl.DateTimeFormat("en-GB", {
  timeZone: "Asia/Jakarta",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
});
const tokenKey = (asset: Token) => asset.mint + "/" + asset.pool;
const validToken = (asset: Token | undefined | null): asset is Token =>
  !!asset?.pool && !!asset.mint;
const tokenName = (asset: Token) => asset.symbol || asset.mint.slice(0, 7);
const eventLabel = (evt: AgentEvent) =>
  evt.kind === "scan"
    ? "Scan · " + evt.action
    : evt.kind === "fill"
      ? "Paper " + evt.action.toLowerCase()
      : evt.action === "BUY" ? "Buy intent" : evt.action;

type Props = {
  board: Board | null;
  stream: ReturnType<typeof useAgentStream>;
  selected: string;
  onSelect: (policy: string) => void;
};

function elapsed(now: number, at: number) {
  if (!now || !at) return "—";
  const seconds = Math.max(0, Math.floor((now - at) / 1000));
  return seconds < 60 ? seconds + "s ago" : Math.floor(seconds / 60) + "m ago";
}

function ScannerStatus({
  board,
  latest,
  receivedAt,
}: {
  board: Board | null;
  latest?: AgentScan;
  receivedAt: number;
}) {
  const now = useLiveClock((t) => t);
  const at = Date.parse(latest?.at ?? board?.latestScreenAt ?? "");
  return (
    <div className="pa-scanner">
      <span>
        <b>V2 · Paper only</b> Scanner {latest && tokenName(latest) + " · "}
        {elapsed(now, at)}
      </span>
      {board && (
        <span>
          15m · {board.tokens15m} tokens · {board.screens15m} scans ·{" "}
          {board.full15m} full screens
        </span>
      )}
      <span>
        {receivedAt
          ? "Last WebSocket message " + elapsed(now, receivedAt)
          : "Waiting for stream"}
      </span>
    </div>
  );
}

function activePool(scans: AgentScan[], now: number) {
  const seen = new Set<string>();
  let active: AgentScan | undefined;
  for (const scan of scans) {
    if (!validToken(scan) || seen.has(scan.pool)) continue;
    seen.add(scan.pool);
    if (scan.dex !== "pumpswap" && scan.dex !== "orca") continue;
    if (scan.trades5m <= 0 || now - Date.parse(scan.at) > 300000) continue;
    if (!active || scan.trades5m > active.trades5m) active = scan;
  }
  return active;
}

export function AgentTerminal({ board, stream, selected, onSelect }: Props) {
  const [pinned, setPinned] = useState<Token | null>(null);
  const [filter, setFilter] = useState<"all" | "decision" | "fill" | "scan">(
    "all",
  );
  const [followLatest, setFollowLatest] = useState(false);
  const events = useMemo(
    () => mergeEvents(stream.events, board?.events ?? [], 160),
    [stream.events, board?.events],
  );
  const fills = useMemo(
    () =>
      mergeEvents(
        stream.fills,
        (board?.events ?? []).filter((e) => e.kind === "fill"),
        400,
      ),
    [stream.fills, board?.events],
  );
  const scans = useMemo(
    () => mergeEvents(stream.scans, board?.scans ?? [], 120),
    [stream.scans, board?.scans],
  );
  const scanEvents = scans.map((scan): AgentEvent => ({
    ...scan,
    kind: "scan",
    id: "scan." + scan.id,
    policy: "Scanner",
    action: scan.full ? "Full" : "Skipped",
    reason: scan.full ? "" : scan.reason,
    net: null,
  }));
  const now = useLiveClock((t) => t);
  const decisions = (board?.agents ?? [])
    .flatMap((book) => book.decisions)
    .sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
  const assets = new Map<string, Token>();
  for (const asset of [
    ...events,
    ...decisions,
    ...scans,
    board?.latestToken,
    pinned,
  ]) {
    if (validToken(asset) && !assets.has(tokenKey(asset)))
      assets.set(tokenKey(asset), asset);
  }
  const latest = events.find(validToken) ?? decisions.find(validToken);
  const focused =
    pinned ??
    (followLatest ? latest : activePool(scans, now)) ??
    latest ??
    assets.values().next().value;
  const activity =
    filter === "fill"
      ? fills
      : filter === "scan"
        ? scanEvents
        : filter === "decision"
          ? events.filter((e) => e.kind === "decision")
          : mergeEvents(events, scanEvents, 160);
  function focusEvent(event: AgentEvent) {
    if (event.kind !== "scan") onSelect(event.policy);
    if (validToken(event)) setPinned(event);
  }
  return (
    <section className="pa-terminal" aria-label="Live paper trading terminal">
      <ScannerStatus
        board={board}
        latest={scans[0]}
        receivedAt={stream.receivedAt}
      />
      <div className="pa-grid">
        <div className="pa-rail" aria-label="Paper trading agents">
          {profiles.map((profile) => {
            const book = board?.agents.find((b) => b.policy === profile.policy);
            const last = events.find((e) => e.policy === profile.policy);
            const current = book?.positions.find((p) => p.state !== "CLOSED");
            const recent = book?.decisions[0];
            const lastDecision = events.find((e) => e.policy === profile.policy && e.kind === "decision");
            const decision = lastDecision && (!recent || Date.parse(lastDecision.at) >= Date.parse(recent.at)) ? lastDecision : recent;
            const latestScan = scans.find((s) => s.full);
            const pending = latestScan && board && book?.state === "RUNNING" && book.healthy && !book.fault &&
              Date.parse(latestScan.at) >= Date.parse(board.startedAt) &&
              now - Date.parse(latestScan.at) < 10000 &&
              BigInt(latestScan.id) > BigInt(decision?.screen ?? "0");
            const fill = last?.kind === "fill" && (!decision || Date.parse(last.at) >= Date.parse(decision.at)) ? last : undefined;
            const holding = current && !(fill?.action === "SELL" && fill.screen === current.screen);
            const asset = holding ? current : pending ? latestScan : fill ?? decision;
            const status = holding ? (current.state === "OPEN" ? "HOLD" : current.state.replaceAll("_"," "))
              : pending ? "ANALYZING" : fill?.action ?? (decision?.action === "BUY" ? "BUY PENDING" : decision?.action);
            const scored = holding || pending || fill ? undefined : decision;
            const detail = holding
              ? current.reason ? human(current.reason) : "Monitoring paper position"
              : pending ? "Scoring market data" : fill ? human(fill.reason) || "Paper fill confirmed"
              : scored ? rationale(scored) : "Waiting for market data";
            const score = scored?.score;
            return (
              <button
                type="button"
                className="pa-agent"
                key={profile.policy}
                aria-pressed={selected === profile.policy}
                style={{ "--agent": profile.color } as CSSProperties}
                onClick={() => {
                  onSelect(profile.policy);
                  if (validToken(asset)) setPinned(asset);
                }}
              >
                <span className="pa-agent-head">
                  <span className="pa-icon" aria-hidden="true">
                    {profile.icon}
                  </span>
                  <strong>{name(profile.policy).replace("AR-", "")}</strong>
                  <small>{profile.role}</small>
                </span>
                <span className="pa-agent-state">
                  {book
                    ? book.fault ||
                      (book.healthy ? human(book.state) : "worker delayed")
                    : "Loading"}
                  <b>
                    {book ? usd(book.realized) : "—"} <small>USDC net</small>
                  </b>
                </span>
                <span className="pa-agent-last" key={last?.id ?? "idle"}>
                  {asset ? status + " · " + tokenName(asset) : "Awaiting first screen"}
                </span>
                <span className="pa-agent-scan" title={detail} key={decision?.screen}>
                  {score != null && <b>{score}/100 · </b>}
                  {detail}
                </span>
                <span className="pa-score-track" aria-hidden="true">
                  <span style={{ width: (score ?? 0) + "%" }} />
                  <i style={{ left: (book?.threshold ?? 100) + "%" }} />
                </span>
              </button>
            );
          })}
        </div>
        <Card className="pa-market">
          <div className="pa-panel-head">
            <div>
              <small>Token chart</small>
              <h2>{focused ? tokenName(focused) : "Waiting for a token"}</h2>
            </div>
            <select
              aria-label="Chart token and pool"
              value={pinned ? tokenKey(pinned) : followLatest ? "latest" : ""}
              onChange={(e) => {
                setFollowLatest(e.target.value === "latest");
                setPinned(assets.get(e.target.value) ?? null);
              }}
            >
              <option value="">Most active · 5m</option>
              <option value="latest">Latest agent event</option>
              {[...assets].map(([key, asset]) => (
                <option key={key} value={key}>
                  {tokenName(asset)} · {asset.pool.slice(0, 6)}
                </option>
              ))}
            </select>
          </div>
          {focused ? (
            <TokenChart key={tokenKey(focused)} token={focused} fills={fills} />
          ) : (
            <div className="pa-chart-wait">
              The first screened pool will appear here.
            </div>
          )}
        </Card>
        <Card className="pa-tape">
          <div className="pa-panel-head">
            <h2>Activity tape</h2>
            <Badge tone={stream.status === "Live" ? "success" : "neutral"}>
              {stream.status}
            </Badge>
          </div>
          <div className="pa-filters" aria-label="Activity filters">
            {(["all", "scan", "decision", "fill"] as const).map((f) => (
              <button
                key={f}
                type="button"
                aria-pressed={filter === f}
                onClick={() => setFilter(f)}
              >
                {f === "all"
                  ? "All"
                  : f === "fill"
                    ? "Fills"
                    : f === "scan"
                      ? "Scans"
                      : "Decisions"}
              </button>
            ))}
          </div>
          <div className="pa-events" aria-label="Recent agent activity">
            {!activity.length && (
              <p>
                {stream.status === "Live"
                  ? filter === "fill"
                    ? "Waiting for a paper fill."
                    : filter === "scan"
                      ? "Waiting for a market scan."
                      : "Waiting for a decision."
                  : "Connecting to the agent feed…"}
              </p>
            )}
            {activity.slice(0, 50).map((evt) => (
              <button
                type="button"
                key={evt.id}
                className="pa-event"
                data-side={evt.kind === "fill" ? evt.action : evt.kind}
                onClick={() => focusEvent(evt)}
              >
                <span>
                  <b>{eventLabel(evt)}</b>
                  <time dateTime={evt.at} title="Asia/Jakarta">
                    {jakartaTime.format(new Date(evt.at))}
                  </time>
                </span>
                <strong>
                  {name(evt.policy).replace("AR-", "")} <i>·</i>{" "}
                  {tokenName(evt)}
                </strong>
                {(evt.reason || evt.net !== null) && (
                  <small>
                    {[
                      evt.score != null ? evt.score + "/100" : "",
                      rationale(evt),
                      evt.net !== null ? usd(evt.net) + " USDC net" : "",
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </small>
                )}
              </button>
            ))}
          </div>
        </Card>
      </div>
    </section>
  );
}
