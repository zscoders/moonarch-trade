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

type Candle = {
  time: UTCTimestamp;
  open: number;
  high: number;
  low: number;
  close: number;
};
type Prices = { source: "market" | "quotes"; bars: Candle[] };

const price = (v: number) =>
  Number(v.toPrecision(6)).toLocaleString("en-US", {
    maximumSignificantDigits: 6,
  });
const time = (s: number) =>
  new Date(s * 1000).toLocaleTimeString("en-GB", {
    timeZone: "Asia/Jakarta",
    hour: "2-digit",
    minute: "2-digit",
  });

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
  const [data, setData] = useState<Prices>();
  const [failed, setFailed] = useState(false);
  const hasHistory = useRef(false);
  const source = useRef("");
  const latestFill = fills.find(
    (event) => event.mint === token.mint && event.pool === token.pool,
  );
  useEffect(() => {
    const current = initChart(container.current!);
    view.current = current;
    return () => {
      current.chart.remove();
      view.current = null;
      source.current = "";
    };
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      try {
        const q = new URLSearchParams({ mint: token.mint, pool: token.pool });
        const result = await fetch("/api/paper-agents/candles?" + q, {
          signal: controller.signal,
          cache: "no-store",
        });
        if (!result.ok) throw Error();
        const next: Prices = await result.json();
        if (!controller.signal.aborted) {
          if (!next.bars.length && hasHistory.current) {
            setFailed(true);
          } else {
            setData(next);
            hasHistory.current = next.bars.length > 0;
            setFailed(false);
          }
        }
      } catch {
        if (!controller.signal.aborted) setFailed(true);
      } finally {
        if (!controller.signal.aborted) timer = setTimeout(read, 30000);
      }
    }
    void read();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [token.mint, token.pool, latestFill?.id]);
  useEffect(() => {
    if (!view.current || !data) return;
    view.current.series.setData(data.bars);
    if (data.bars.length && source.current !== data.source) {
      view.current.chart.timeScale().fitContent();
      source.current = data.source;
    }
  }, [data]);
  const markers = useMemo(() => {
    const times = new Set(data?.bars.map((b) => Number(b.time)));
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
  }, [fills, token.mint, token.pool, data]);
  useEffect(() => {
    view.current?.markers.setMarkers(markers);
  }, [markers]);
  const last = data?.bars.at(-1);
  return (
    <>
      <div className="pa-price">
        {last ? price(last.close) : "—"}{" "}
        <small>{data?.source === "quotes" ? "USDC" : "USD"}</small>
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
              : data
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
          {data?.source === "quotes"
            ? "Sampled Jupiter buy quotes · USDC"
            : "GeckoTerminal · USD"}{" "}
          · 1 min
        </span>
        <span>
          {failed
            ? "Update delayed"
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
