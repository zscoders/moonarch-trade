"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import {
  CandlestickSeries,
  ColorType,
  createChart,
  createSeriesMarkers,
  type SeriesMarker,
  type Time,
  type UTCTimestamp,
} from "lightweight-charts";
import type { AgentEvent, Token } from "./use-agent-stream";
import { useLiveClock } from "../ui/use-live-clock";

import { SwapCandles, type Candle, type Prices } from "./swap-candles";
import { subscribePool, type SwapState } from "./pool-socket";

const swapLabels: Record<SwapState, string> = {
  connecting: "Connecting swap feed",
  subscribed: "Listening for swaps",
  awaiting_usd: "Waiting for USD reference",
  disconnected: "Swap feed reconnecting",
  unsupported: "Historical prices only",
  rpc_denied: "RPC access denied · historical prices only",
};

const price = new Intl.NumberFormat("en-US", { maximumSignificantDigits: 6 })
  .format;
const minuteFormatter = new Intl.DateTimeFormat("en-GB", {
  timeZone: "Asia/Jakarta",
  hour: "2-digit",
  minute: "2-digit",
});
const clockFormatter = new Intl.DateTimeFormat("en-GB", {
  timeZone: "Asia/Jakarta",
  timeStyle: "medium",
});
const time = (s: number) => minuteFormatter.format(s * 1000);

function initChart(container: HTMLDivElement) {
  const chart = createChart(container, {
    autoSize: true,
    layout: {
      background: { type: ColorType.Solid, color: "#10191d" },
      textColor: "#9aadaa",
      attributionLogo: true,
      fontSize: 11,
    },
    grid: { vertLines: { color: "#1a282e" }, horzLines: { color: "#203036" } },
    rightPriceScale: {
      borderVisible: false,
      scaleMargins: { top: 0.16, bottom: 0.16 },
    },
    timeScale: {
      rightOffset: 4,
      borderVisible: false,
      timeVisible: true,
      secondsVisible: false,
      tickMarkFormatter: (t: Time) => time(Number(t)),
    },
    localization: {
      timeFormatter: (t: Time) => time(Number(t)),
      priceFormatter: price,
    },
    handleScroll: { vertTouchDrag: false },
  });
  const series = chart.addSeries(CandlestickSeries, {
    upColor: "#54d5b1",
    downColor: "#f17e94",
    wickUpColor: "#54d5b1",
    wickDownColor: "#f17e94",
    borderVisible: false,
    priceFormat: { type: "custom", formatter: price, minMove: 1e-12 },
  });
  const markers = createSeriesMarkers(series, []);
  return { chart, series, markers };
}

export function TokenChart({
  token,
  fills,
}: {
  token: Token;
  fills: AgentEvent[];
}) {
  const container = useRef<HTMLDivElement>(null);
  const view = useRef<ReturnType<typeof initChart> | null>(null);
  const [last, setLast] = useState<Candle>();
  const [times, setTimes] = useState<Set<number>>(() => new Set());
  const [source, setSource] = useState<Prices["source"]>("market");
  const [marketHistory, setMarketHistory] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [failed, setFailed] = useState(false);
  const [streamState, setStreamState] = useState<SwapState>("connecting");
  const [swapTime, setSwapTime] = useState(0);
  const idleSeconds = useLiveClock(
    (now) => Math.max(0, Math.floor(now / 1000) - swapTime),
    streamState === "subscribed" && !!swapTime,
  );
  const refresh = useRef<() => void>(() => {});
  const latestFill = fills.find(
    (event) => event.mint === token.mint && event.pool === token.pool,
  );
  const { mint, pool } = token;
  useEffect(() => {
    const current = initChart(container.current!);
    view.current = current;
    const model = new SwapCandles();
    let lastBar: Candle | undefined;
    let axis: Prices["source"] | undefined;
    let fittedHistory = false;
    function drawHistory() {
      const bars = model.bars();
      current.series.setData(bars);
      if (
        bars.length &&
        (axis !== model.source || (model.hasMarketHistory && !fittedHistory))
      )
        current.chart.timeScale().fitContent();
      fittedHistory = model.hasMarketHistory;
      axis = bars.length ? model.source : undefined;
      lastBar = bars.at(-1);
      setLast(lastBar);
      setSource(model.source);
      setMarketHistory(model.hasMarketHistory);
      setTimes(new Set(bars.map((b) => b.time)));
    }
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    let reading = false;
    async function read() {
      if (reading || controller.signal.aborted) return;
      clearTimeout(timer);
      reading = true;
      try {
        const q = new URLSearchParams({ mint, pool });
        const result = await fetch("/api/paper-agents/candles?" + q, {
          signal: AbortSignal.any([
            controller.signal,
            AbortSignal.timeout(14000),
          ]),
          cache: "no-store",
        });
        if (!result.ok) throw Error();
        const next: Prices = await result.json();
        if (!controller.signal.aborted) {
          setFailed(
            (!next.bars.length && !!lastBar) ||
              (next.source === "quotes" && model.hasMarketHistory),
          );
          model.replaceHistory(next);
          drawHistory();
          setLoaded(true);
        }
      } catch {
        if (!controller.signal.aborted) setFailed(true);
      } finally {
        reading = false;
        if (!controller.signal.aborted) timer = setTimeout(read, 30000);
      }
    }
    refresh.current = read;
    void read();
    const unsubscribe = subscribePool(
      { mint, pool },
      (swap) => {
        const bar = model.add(swap);
        if (!bar) return;
        setSwapTime((t) => Math.max(t, swap.at));
        if (!lastBar || axis !== model.source || bar.time < lastBar.time) {
          drawHistory();
        } else {
          current.series.update(bar);
          if (bar.time !== lastBar.time)
            setTimes(new Set(model.bars().map((b) => b.time)));
          lastBar = bar;
          setLast(bar);
        }
      },
      setStreamState,
      read,
    );
    return () => {
      controller.abort();
      clearTimeout(timer);
      unsubscribe();
      refresh.current = () => {};
      current.chart.remove();
      view.current = null;
    };
  }, [mint, pool]);
  useEffect(() => {
    if (latestFill?.id) refresh.current();
  }, [latestFill?.id]);
  const markers = useMemo(() => {
    const groups = new Map<
      string,
      { minute: UTCTimestamp; action: string; agents: Set<string> }
    >();
    for (const event of fills) {
      if (event.pool !== token.pool || event.mint !== token.mint) continue;
      const minute = (Math.floor(Date.parse(event.at) / 60000) *
        60) as UTCTimestamp;
      if (!times.has(minute)) continue;
      const key = minute + event.action;
      const group = groups.get(key) ?? {
        minute,
        action: event.action,
        agents: new Set<string>(),
      };
      group.agents.add(event.policy.split("/")[0].replace("AR-", ""));
      groups.set(key, group);
    }
    return [...groups.values()]
      .sort((a, b) => a.minute - b.minute)
      .map(({ minute, action, agents }): SeriesMarker<UTCTimestamp> => ({
        time: minute,
        position: action === "BUY" ? "belowBar" : "aboveBar",
        shape: action === "BUY" ? "arrowUp" : "arrowDown",
        color: action === "BUY" ? "#54d5b1" : "#f17e94",
        text: [...agents].join(" + ") + " " + action,
      }));
  }, [fills, token.mint, token.pool, times]);
  useEffect(() => {
    view.current?.markers.setMarkers(markers);
  }, [markers]);
  return (
    <>
      <div className="pa-price">
        {last ? price(last.close) : "—"}{" "}
        <small>{source === "quotes" ? "USDC" : "USD"}</small>
        {last && (
          <span>
            O {price(last.open)} &nbsp; H {price(last.high)} &nbsp; L{" "}
            {price(last.low)} &nbsp; C {price(last.close)}
          </span>
        )}
      </div>
      <div className="pa-plot">
        <div ref={container} className="pa-canvas" />
        {!last && (
          <div className="pa-empty">
            {failed
              ? "Price feed unavailable"
              : loaded
                ? "No observed prices for this pool"
                : "Loading token prices…"}
          </div>
        )}
      </div>
      {latestFill && (
        <div className="pa-fill-caption" key={latestFill.id}>
          <b>
            {latestFill.policy.split("/")[0]} · PAPER {latestFill.action}
          </b>
          <span>
            {new Date(latestFill.at).toLocaleTimeString("en-GB", {
              timeZone: "Asia/Jakarta",
            })}{" "}
            WIB
          </span>
        </div>
      )}
      <div className="pa-chart-foot">
        <span>
          {source === "quotes"
            ? "Sampled Jupiter buy quotes · USDC"
            : marketHistory
              ? "GeckoTerminal · USD"
              : "Solana swaps · USD"}{" "}
          · 1 min
        </span>
        <span>
          {streamState === "subscribed" && swapTime
            ? idleSeconds >= 30
              ? "No new swap for " +
                (idleSeconds < 60
                  ? idleSeconds + "s"
                  : Math.floor(idleSeconds / 60) + "m")
              : "Last swap " + clockFormatter.format(swapTime * 1000) + " WIB"
            : swapLabels[streamState]}
        </span>
        <span>
          {failed
            ? "History delayed"
            : last
              ? "Last bar " + time(last.time) + " WIB"
              : "—"}
        </span>
      </div>
      <a
        className="pa-credit"
        href="https://www.tradingview.com/"
        target="_blank"
        rel="noreferrer"
      >
        Lightweight Charts™ © TradingView, Inc.
      </a>
    </>
  );
}
