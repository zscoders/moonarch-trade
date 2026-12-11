"use client";

import {
  Button,
  ButtonLink,
  Select,
  Input,
  Field,
  Card,
  CardHeader,
  PageHeading,
  Badge,
  Note,
  Metric,
} from "../ui/components";

import { OpenAIIntegration } from "../settings/openai-integration";
import { Wallet } from "../wallet/wallet";
import { SmartMoney } from "../smart-money/activity";
import { PaperAgents } from "../paper-agents/board";
import { Research } from "./research";
import { WorkspaceShell } from "../ui/workspace-shell";
import { Skeleton } from "../ui/skeleton";
import { useLiveClock } from "../ui/use-live-clock";
import { Icon } from "../ui/icons";
import { decimal } from "../ui/numbers";
import {
  menuHref,
  isStage,
  type Menu,
  type Mode,
  type Stage,
} from "../navigation";
import {
  useDesk,
  AiUsage,
  EngineHealth,
  PaperLedger,
  amount,
  navAmount,
  paperStrategies,
  portfolioValuationAt,
  strategyName,
  type PaperStrategy,
} from "./paper";
import { useEffect, useState } from "react";
import { Security } from "./security";
import { Screener } from "./screener";
import { PriceChart } from "./price-chart";
import type { MarketFeed, Snapshot } from "./market-data";
import { Ingestion, type SourceState } from "./ingestion";
import { useRouter, useSearchParams } from "next/navigation";

type MenuProps = { menu: Menu; label: string };
type Session = {
  sessionId: string;
  mode: Mode;
  status: string;
  createdAt: string;
  activeUsd: string | null;
  reserveUsd: string | null;
  feeReserveUsd: string | null;
  entryAllowed: boolean;
  exitAllowed: boolean;
  signingAllowed: boolean;
  autoCompounding: boolean;
};
type Workspace = { sources: SourceState[] | null; session: Session; feed: MarketFeed | null; unavailable?: string[] };
const windows = [
  ["m5", "5 min"],
  ["h1", "1 hour"],
  ["h6", "6 hours"],
  ["h24", "24 hours"],
] as const;
const usd = new Intl.NumberFormat("en-US", {
  style: "currency",
  currency: "USD",
});
const compact = new Intl.NumberFormat("en-US", {
  notation: "compact",
  maximumFractionDigits: 2,
  style: "currency",
  currency: "USD",
});
const wib = new Intl.DateTimeFormat("en-GB", {
  timeStyle: "medium",
  timeZone: "Asia/Jakarta",
});
function time(value?: string | null) {
  return value ? wib.format(new Date(value)) + " WIB" : "—";
}

function FlowTable({ snapshot }: { snapshot?: Snapshot | null }) {
  return (
    <div className="tablewrap">
      <table className="activity-table">
        <thead>
          <tr>
            <th>WINDOW</th>
            <th>DISTRIBUTION</th>
            <th>BUYS</th>
            <th>SELLS</th>
          </tr>
        </thead>
        <tbody>
          {windows.map(([key, label]) => {
            const f = snapshot?.flow?.[key],
              b = f?.buys,
              s = f?.sells;
            return (
              <tr key={key}>
                <td>{label}</td>
                <td>
                  {b != null && s != null && b + s > 0 ? (
                    <span className="bar market-flow">
                      <i style={{ transform: `scaleX(${b / (b + s)})` }} />
                    </span>
                  ) : (
                    "—"
                  )}
                </td>
                <td>{b == null ? "—" : decimal.format(b)}</td>
                <td>{s == null ? "—" : decimal.format(s)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
export default function Terminal({ menu, label }: MenuProps) {
  const mode = useSearchParams().get("mode") === "SHADOW" ? "SHADOW" : "PAPER";
  return <WorkspaceTerminal key={mode} menu={menu} label={label} mode={mode} />;
}

function WorkspaceTerminal({ menu, label, mode }: MenuProps & { mode: Mode }) {
  const router = useRouter();
  const params = useSearchParams();
  const stageParam = params.get("stage");
  const activityStage = isStage(stageParam) ? stageParam : "scanning";
  const hasChart = menu === "overview" || menu === "auto-trade";
  const needsDesk = !["research-lab", "wallet", "smart-money", "paper-agents"].includes(menu);

  const [response, setResponse] = useState<Workspace | null>(null);
  const [failedMode, setFailedMode] = useState<Mode | null>(null);
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      try {
        const res = await fetch("/api/workspace?mode=" + mode, {
          signal: controller.signal,
          cache: "no-store",
        });
        if (!res.ok) throw new Error("Read failed");
        const data: Workspace = await res.json();
        if (data.session.mode !== mode)
          throw new Error("Session mode mismatch");
        if (!controller.signal.aborted) {
          setResponse(previous => ({
            ...data,
            feed: data.feed ?? (previous?.session.mode === mode ? previous.feed : null),
            sources: data.sources ?? (previous?.session.mode === mode ? previous.sources : null),
          }));
          setFailedMode(null);
        }
      } catch {
        if (!controller.signal.aborted) setFailedMode(mode);
      } finally {
        if (!controller.signal.aborted) timer = setTimeout(read, 15000);
      }
    }
    void read();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [mode, refresh]);
  function select(next: Mode) {
    if (mode === next) return;
    const url = new URL(window.location.href);
    url.searchParams.set("mode", next);
    window.history.pushState(null, "", url);
  }
  const data = response?.session.mode === mode ? response : null;
  const session = data?.session;
  const paperDesk = useDesk(
    needsDesk ? session?.sessionId : undefined,
    mode,
    hasChart,
    menu === "auto-trade",
  );
  const archive = data?.feed;
  const update = paperDesk.market;
  const feed =
    update?.lastAttempt &&
    (!archive?.lastAttempt ||
      Date.parse(update.lastAttempt) >= Date.parse(archive.lastAttempt))
      ? update
      : archive;
  const snap = feed?.snapshot;
  const desk = paperDesk.data;
  const growth = desk?.growth;
  let growthExit = "—";
  if (growth?.maxReturnMultiple) {
    growthExit = `+${growth.returnTargetPct}% then trail to ${growth.maxReturnMultiple}×`;
  } else if (growth?.returnTargetPct) {
    growthExit = `+${growth.returnTargetPct}% net`;
  } else if (growth) {
    growthExit = `$${amount(growth.profitTargetMin)}–$${amount(growth.profitTargetMax)} net`;
  }
  const offline = failedMode === mode;
  const engineOffline = needsDesk ? !paperDesk.connected && (offline || !!desk) : offline;
  const feedOffline = offline || !!data?.unavailable?.includes("feed");
  const sourcesOffline = offline || !!data?.unavailable?.includes("sources");
  const workspacePending = !data && !offline;
  const deskPending = !desk && !offline && paperDesk.connection === "Connecting";
  const stale = useLiveClock(clock =>
    !!snap && clock > Date.parse(snap.observedAt) + (feed?.maxAgeSeconds ?? 90) * 1000,
    hasChart && !!snap,
  );
  const marketConnected =
    update && feed === update && paperDesk.connection === "Streaming";
  const status =
    feedOffline && !marketConnected
      ? "Disconnected"
      : !feed
        ? "Connecting"
        : feed.status === "CURRENT" && !stale
          ? "Current"
          : snap
            ? "Stale"
            : feed.status === "STARTING"
              ? "Awaiting feed"
              : "Unavailable";
  const paper = mode === "PAPER";
  const holding = desk?.rows.some((position) => position.state !== "BUY_PENDING");
  const equity = useLiveClock(clock =>
    desk && holding && portfolioValuationAt(desk.rows, clock || Date.parse(desk.asOf)) == null
      ? null
      : desk?.equity,
    hasChart && !!holding,
  );
  const lastEquity = paperDesk.lastEquity;
  const equityNote = equity == null && lastEquity
    ? "Last valuation · " + time(lastEquity.at)
    : "Executable NAV · USDC at modeled parity";
  const money = (s?: string | null) =>
    s == null ? "—" : usd.format(Number(s));
  const capital =
    session?.activeUsd != null &&
    session?.reserveUsd != null &&
    session?.feeReserveUsd != null
      ? Number(session.activeUsd) +
        Number(session.reserveUsd) +
        Number(session.feeReserveUsd)
      : null;
  const state = desk?.state ?? session?.status;
  const engineState = engineOffline
    ? "Disconnected"
    : state
      ? ({
          STANDBY: "Standby",
          RUNNING: "Running",
          PAUSED: "Paused",
          EXIT_ONLY: "Exit only",
          OBSERVING: "Observing",
        }[state] ?? state)
      : "Connecting";
  function selectStage(stage: Stage) {
    router.push(menuHref("trading-activity", mode, stage), { scroll: menu !== "trading-activity" });
  }

  const engine = deskPending ? <Card className="hero"><div className="engine-head"><Skeleton label="Loading autonomous engine" /></div></Card> : (
    <Card className="hero" aria-label="Autonomous engine">
      <div className="engine-head">
        <span className="engine-icon">
          <Icon name="engine" size={24} />
        </span>
        <div>
          <div className="eyebrow">
            Autonomous engine ·{" "}
            {desk?.strategy ? strategyName(desk.strategy) : "—"}
          </div>
          <h2>
            <span
              className={
                "dot " +
                (engineOffline || state !== "RUNNING" ? "idle" : "")
              }
            />
            {engineState}
          </h2>
          <div className="tiny">
            {paper ? "Paper" : "Live Market"} simulation · virtual fills on market quotes
          </div>
          {desk?.strategy === "AR-S2/micro-candidate-1" && (
            <Note>{desk.growth?.modelSupport && !desk.growth.modelSupport.hasModel
              ? "Waiting for the first trained AR-S2 model."
              : desk.growth?.modelSupport?.trialProbes
                ? `AR-S2 tests its entry decisions against live quotes. Its trial reference uses ${desk.growth.modelSupport.trialProbes} labeled historical probes.`
              : desk.growth?.modelSupport && !desk.growth.modelSupport.hasBounds
                ? `AR-S2 is collecting eligible training samples (${desk.growth.modelSupport.eligible}). Paper buys are waiting for model coverage.`
                : "Entries require a model BUY for the current screen."}</Note>
          )}
        </div>
        <ButtonLink
          variant="primary"
          href={menuHref("trading-activity", mode, "rejected")}
        >
          Review decisions <Icon name="arrow" size={15} />
        </ButtonLink>
      </div>
      <div className="hero-controls">
        {desk ? (
          <>
            <Field className="strategy-field">
              Simulation strategy
              <Select
                aria-label="Simulation strategy"
                value={desk.strategy ?? ""}
                disabled={paperDesk.busy || !desk.strategy}
                onChange={(event) =>
                  paperDesk.command(
                    "set-strategy",
                    undefined,
                    event.target.value as PaperStrategy,
                  )
                }
              >
                {!desk.strategy && <option value="">Loading…</option>}
                {paperStrategies.map((policy) => (
                  <option key={policy} value={policy}>
                    {strategyName(policy)}
                  </option>
                ))}
              </Select>
            </Field>
            <Button
              disabled={paperDesk.busy}
              onClick={() =>
                paperDesk.command(desk.state === "RUNNING" ? "pause" : "resume")
              }
            >
              {desk.state === "RUNNING"
                ? "Pause entries"
                : paper ? "Start / resume Paper" : "Start / resume simulation"}
            </Button>
            <Button
              disabled={paperDesk.busy || desk.state === "EXIT_ONLY"}
              onClick={() => paperDesk.command("exit-only")}
            >
              Exit only
            </Button>
          </>
        ) : (
          <Badge>Entries disabled</Badge>
        )}
        <span className="lock-state">
          <Icon name="lock" size={14} />
          Signing locked
        </span>
      </div>
    </Card>
  );
  const metrics = (
    <div className="grid g4 portfolio-metrics">
      <Metric
        loading={workspacePending}
        icon="wallet"
        label="Initial virtual capital"
        value={capital == null ? "—" : usd.format(capital)}
        note="Protected reserve included"
      />
      <Metric
        loading={deskPending}
        icon="trend"
        label="Virtual equity"
        value={equity != null ? "$" + amount(equity) : lastEquity?.price != null ? navAmount(lastEquity.price) : "—"}
        note={equityNote}
      />
      <Metric
        loading={deskPending}
        icon="positions"
        label="Realized net P&L"
        value={desk ? "$" + amount(desk.realized) : "—"}
        tone={
          desk?.realized && Number(desk.realized) !== 0
            ? Number(desk.realized) > 0
              ? "green"
              : "red"
            : ""
        }
        note={
          growth && desk?.strategy === paperStrategies[1]
            ? `Exit per position · ${growthExit}`
            : "After both simulated fill fees"
        }
      />
      <Metric
        loading={deskPending}
        icon="exposure"
        label="Open exposure"
        value={desk ? "$" + amount(desk.exposure) : "—"}
        note={desk?.growth
          ? `${desk.growth.slotsUsed} / ${desk.growth.slotsLimit} position slots used`
          : "Reserved or open notional"}
      />
    </div>
  );
  const chart = (
    <PriceChart
      marketPending={workspacePending && !feed}
      portfolioPending={deskPending}
      portfolioFirst={menu === "auto-trade"}
      history={archive?.history}
      observations={update?.history}
      snapshot={snap}
      portfolioStatus={paperDesk.connection}
      status={status}
      initialCapital={capital}
      createdAt={session?.createdAt}
      equity={desk?.history}
      valuations={paperDesk.valuations}
      asOf={desk?.asOf}
    />
  );
  const controls = deskPending ? <Card><CardHeader title="Engine controls" /><Skeleton label="Loading engine controls" /></Card> : (
    <Card id="engine-controls" className="engine-controls">
      <CardHeader title="Engine controls">
        <Badge tone="violet">SAFE MODE</Badge>
      </CardHeader>
      <div className="tradecontrols">
        <Field>
          Mode
          <Select
            aria-label="Engine mode"
            value={mode}
            onChange={(e) => e.target.value === "PHANTOM" ? router.push("/wallet#phantom-mainnet") : select(e.target.value as Mode)}
          >
            <option value="PAPER">Paper</option>
            <option value="SHADOW">Live Market (simulation)</option>
            <option value="PHANTOM">Solana mainnet · Phantom</option>
          </Select>
        </Field>
        <Field>
          Session capital (USD)
          <Input readOnly value={capital == null ? "—" : capital.toFixed(2)} />
        </Field>
      </div>
      <dl className="kv">
        <dt>Auto compounding</dt>
        <dd>{session ? (
          <span className="compounding-status" data-enabled={session.autoCompounding}>
            <span className="compounding-mark" aria-hidden="true">
              {session.autoCompounding ? <Icon name="check" size={12} /> : "−"}
            </span>
            {session.autoCompounding ? "Enabled" : "Off"}
          </span>
        ) : "—"}</dd>
        <dt>Active strategy</dt>
        <dd>{desk?.strategy ?? "—"}</dd>
        <dt>Anti-rug gate</dt>
        <dd>
          <Badge tone="good">REQUIRED</Badge>
        </dd>
        <dt>Active allocation</dt>
        <dd>
          {desk?.cash ? "$" + amount(desk.cash) : money(session?.activeUsd)}
        </dd>
        <dt>Protected reserve</dt>
        <dd>
          {desk?.reserve
            ? "$" + amount(desk.reserve)
            : money(session?.reserveUsd)}
        </dd>
        <dt>Fee buffer</dt>
        <dd>
          {desk?.feeReserve
            ? "$" + amount(desk.feeReserve)
            : money(session?.feeReserveUsd)}
        </dd>
        {desk?.growth && (
          <>
            <dt>Settled equity / milestone</dt>
            <dd>${amount(desk.growth.settledEquity)} / ${amount(desk.growth.milestone)}</dd>
            <dt>Next simulated entry</dt>
            <dd>{amount(desk.growth.nextEntry)} USDC</dd>
            {desk.growth.modelPerformance && (
              <>
                <dt>AR-S2 forward trades</dt>
                <dd>{desk.growth.modelPerformance.open} open · {desk.growth.modelPerformance.closed} closed</dd>
                <dt>AR-S2 realized net</dt>
                <dd>{amount(desk.growth.modelPerformance.net)} USDC · {desk.growth.modelPerformance.wins} wins</dd>
              </>
            )}
            {desk.growth.returnTargetPct ? <>
              <dt>AR-S2 positions reaching +{desk.growth.returnTargetPct}% net</dt>
              <dd>{desk.growth.returnTargetHits} of {desk.growth.returnProfileClosed} closed under this target</dd>
            </> : <>
              <dt>Closed in target range / above</dt>
              <dd>{desk.growth.positionsAtTarget} / {desk.growth.positionsAboveTarget} · {desk.growth.closedPositions} closed</dd>
            </>}
          </>
        )}
        <dt>Live signer</dt>
        <dd>
          <Badge tone="bad">{session ? "Locked" : "—"}</Badge>
        </dd>
        <dt>Session ID</dt>
        <dd title={session?.sessionId}>
          {session?.sessionId.slice(0, 8) ?? "—"}
        </dd>
      </dl>
      <Note>
        {paper
          ? "Paper capital belongs to this session."
          : "Live Market compounds its own virtual balance."}
      </Note>
    </Card>
  );
  const market = (
    <div className="grid gtrade stack">
      <Card id="pool-activity">
        <CardHeader title="Order flow">
          <Badge>ORCA</Badge>
        </CardHeader>
        {workspacePending && !feed ? <Skeleton variant="table" label="Loading order flow" /> : <FlowTable snapshot={snap} />}
      </Card>
      <Card>
        <CardHeader title="Market snapshot">
          <Badge tone={status === "Current" ? "good" : "warn"}>{status}</Badge>
        </CardHeader>
        {workspacePending && !feed ? <Skeleton label="Loading market snapshot" /> : <dl className="kv">
          <dt>Market</dt>
          <dd>SOL / USDC</dd>
          <dt>Reference price</dt>
          <dd>{snap ? usd.format(Number(snap.priceUsd)) : "—"}</dd>
          <dt>24h volume</dt>
          <dd>
            {snap?.volume24h == null ? "—" : compact.format(snap.volume24h)}
          </dd>
          <dt>Pool liquidity</dt>
          <dd>
            {snap?.liquidityUsd == null
              ? "—"
              : compact.format(snap.liquidityUsd)}
          </dd>
          <dt>24h change</dt>
          <dd>{snap?.change24h == null ? "—" : decimal.format(snap.change24h) + "%"}</dd>
          <dt>Observed at</dt>
          <dd>{time(snap?.observedAt)}</dd>
        </dl>}
        {feed && (
          <Note>
            <a
              href={"https://dexscreener.com/solana/" + feed.pool}
              target="_blank"
              rel="noreferrer"
            >
              View pool ↗
            </a>
          </Note>
        )}
      </Card>
    </div>
  );
  const health = deskPending ? <Card><CardHeader title="Engine health" /><Skeleton label="Loading engine health" /></Card> : (
    <EngineHealth desk={desk} connection={paperDesk.connection} />
  );
  const usage = deskPending ? <Card><CardHeader title="AI usage &amp; cost" /><Skeleton label="Loading AI usage" /></Card> : <AiUsage desk={desk} />;
  const ledger = deskPending ? <Card className="stack"><Skeleton variant="table" label="Loading ledger" /></Card> : <PaperLedger desk={desk} />;
  const feeds = workspacePending ? <Card className="stack"><CardHeader title="Market feeds" /><Skeleton label="Loading market feeds" /></Card> : <Ingestion sources={data?.sources ?? undefined} offline={sourcesOffline} />;

  function screening(stage: Stage, view: "all" | "lifecycle" | "decisions") {
    return (
      <Security
        key={stage}
        view={view}
        stage={stage}
        select={selectStage}
        desk={desk}
        deskPending={deskPending}
        command={paperDesk.command}
      />
    );
  }

  function content() {
    switch (menu) {
      case "auto-trade":
        return (
          <>
            {metrics}
            {engine}
            <Screener pushed={paperDesk.scanner} streaming={paperDesk.connection === "Streaming"} />
            <div className="grid gtrade stack portfolio-panels">
              {chart}
              {controls}
            </div>
            {screening("active", "all")}
            {market}
            <div className="grid gtrade stack">
              {health}
              {usage}
            </div>
            {ledger}
            {feeds}
          </>
        );
      case "overview":
        return (
          <>
            {metrics}
            <div className="stack">{chart}</div>
            {market}
          </>
        );
      case "smart-money":
        return <SmartMoney />;
      case "strategies":
        return (
          <Card className="stack">
            <CardHeader title="Strategy registry">
              <ButtonLink href={menuHref("research-lab", mode)}>Walk-forward results</ButtonLink>
            </CardHeader>
            {deskPending ? <Skeleton variant="table" label="Loading strategy registry" /> : <div className="tablewrap"><table>
              <thead><tr>{["Policy", "Entry decision", "Net TP / SL", "Max hold", "Workspace"].map(title => <th key={title}>{title}</th>)}</tr></thead>
              <tbody>{paperStrategies.map(policy => <tr key={policy}>
                <td>{policy}</td><td>{policy === paperStrategies[0] ? "Baseline score ≥85" : policy === paperStrategies[1] ? "Calibrated model BUY" : "Eligible simulation sample"}</td>
                <td>{policy === paperStrategies[1] ? `${growthExit} / −2%` : "+3% / −2%"}</td>
                <td>{desk?.growth && policy === paperStrategies[1] ? "90 min" : "180 s"}</td>
                <td><Badge tone={desk?.strategy === policy ? "good" : ""}>{!desk ? "Unavailable" : desk.strategy === policy ? "Selected" : "Available"}</Badge></td>
              </tr>)}</tbody>
            </table></div>}
            <Note>AR-Sample collects outcomes with virtual capital. Each fill requires fresh buy and reverse quotes.</Note>
            <ButtonLink href={menuHref("auto-trade", mode)}>Select strategy</ButtonLink>
          </Card>
        );
      case "trading-activity":
        return (
          <div className="trading-activity">
            {screening(activityStage, "lifecycle")}
            {activityStage === "closed" && ledger}
          </div>
        );
      case "risk-center":
        return screening("active", "decisions");
      case "settings":
        return <div className="grid"><OpenAIIntegration />{controls}</div>;
      case "engine-health":
        return (
          <>
            {health}
            {feeds}
          </>
        );
      case "ai-usage":
        return <div className="grid">{usage}<OpenAIIntegration /></div>;
      case "wallet":
        return <Wallet mode={mode} />;
      case "paper-agents":
        return <PaperAgents />;
      case "research-lab":
        return <Research mode={mode} />;
    }
  }

  return (
    <WorkspaceShell
      menu={menu}
      mode={mode}
      label={label}
      select={select}
      online={
        engineOffline
          ? "API disconnected"
          : offline || data?.unavailable?.length
            ? "Market data delayed"
          : session
            ? "Terminal online"
            : "Connecting"
      }
    >
      {menu !== "research-lab" && (
        <PageHeading
          title={label}
          description={
            menu === "auto-trade"
              ? "Deterministic token screening · Solana spot · " +
                (paper ? "paper session" : "live market simulation")
              : undefined
          }
        />
      )}
      {(offline || !!data?.unavailable?.length) && (
        <div className="error" role="alert">
          {engineOffline ? "Workspace connection lost." : "Some market data is temporarily unavailable."}
          <Button onClick={() => setRefresh((n) => n + 1)}>
            Retry connection
          </Button>
        </div>
      )}
      {paperDesk.notice && (
        <p role="status" className="notice">
          {paperDesk.notice}
        </p>
      )}
      {content()}
    </WorkspaceShell>
  );
}
