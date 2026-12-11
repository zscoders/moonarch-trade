"use client";

import { useState, type CSSProperties } from "react";
import { Badge, Card } from "../ui/components";
import { human, name, usd, type Board } from "./model";
import { TokenChart } from "./token-chart";
import {
  type AgentEvent,
  type Token,
  type useAgentStream,
} from "./use-agent-stream";

const profiles = [
  { policy: "AR-Blitz/1", role: "Momentum", color: "#f4bc60", icon: "↗" },
  { policy: "AR-Sage/1", role: "Pullback", color: "#88baff", icon: "↳" },
  { policy: "AR-Hype/1", role: "Trending", color: "#da9afb", icon: "✳" },
  { policy: "AR-Hex/1", role: "On-chain", color: "#56d8b4", icon: "⬡" },
  { policy: "AR-Ghost/1", role: "Confirmation", color: "#a7abe9", icon: "◎" },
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
  evt.kind === "fill"
    ? "Paper " + evt.action.toLowerCase()
    : evt.action + " decision";

type Props = {
  board: Board | null;
  stream: ReturnType<typeof useAgentStream>;
  selected: string;
  onSelect: (policy: string) => void;
};

export function AgentTerminal({ board, stream, selected, onSelect }: Props) {
  const [pinned, setPinned] = useState<Token | null>(null);
  const [filter, setFilter] = useState<"all" | "decision" | "fill">("all");
  const decisions = (board?.agents ?? [])
    .flatMap((book) => book.decisions)
    .sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
  const assets = new Map<string, Token>();
  for (const asset of [
    ...stream.events,
    ...decisions,
    board?.latestToken,
    pinned,
  ]) {
    if (validToken(asset) && !assets.has(tokenKey(asset)))
      assets.set(tokenKey(asset), asset);
  }
  const focused = pinned ?? assets.values().next().value;
  const activity =
    filter === "fill"
      ? stream.fills
      : stream.events.filter((e) => filter === "all" || e.kind === filter);
  function focusEvent(event: AgentEvent) {
    onSelect(event.policy);
    if (validToken(event)) setPinned(event);
  }
  return (
    <section className="pa-terminal" aria-label="Live paper trading terminal">
      <div className="pa-grid">
        <div className="pa-rail" aria-label="Paper trading agents">
          {profiles.map((profile) => {
            const book = board?.agents.find((b) => b.policy === profile.policy);
            const last = stream.events.find((e) => e.policy === profile.policy);
            const asset = last ?? book?.decisions[0];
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
                  {last
                    ? eventLabel(last) + " · " + tokenName(last)
                    : "Awaiting activity"}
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
              value={pinned ? tokenKey(pinned) : ""}
              onChange={(e) => setPinned(assets.get(e.target.value) ?? null)}
            >
              <option value="">Follow latest</option>
              {[...assets].map(([key, asset]) => (
                <option key={key} value={key}>
                  {tokenName(asset)} · {asset.pool.slice(0, 6)}
                </option>
              ))}
            </select>
          </div>
          {focused ? (
            <TokenChart
              key={tokenKey(focused)}
              token={focused}
              fills={stream.fills}
            />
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
            {(["all", "decision", "fill"] as const).map((f) => (
              <button
                key={f}
                type="button"
                aria-pressed={filter === f}
                onClick={() => setFilter(f)}
              >
                {f === "all" ? "All" : f === "fill" ? "Fills" : "Decisions"}
              </button>
            ))}
          </div>
          <div className="pa-events" aria-label="Recent agent activity">
            {!activity.length && (
              <p>
                {stream.status === "Live"
                  ? filter === "fill"
                    ? "Waiting for a paper fill."
                    : "Waiting for a decision."
                  : "Connecting to the agent feed…"}
              </p>
            )}
            {activity.slice(0, 50).map((evt) => (
              <button
                type="button"
                key={evt.id}
                className="pa-event"
                data-side={evt.kind === "fill" ? evt.action : "decision"}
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
                      human(evt.reason),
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
