"use client";

import { useEffect, useState } from "react";

export type Token = { mint: string; pool: string; symbol: string };
export type AgentScan = Token & {
  id: string;
  at: string;
  dex: string;
  full: boolean;
  reason: string;
  trades5m: number;
};
export type AgentEvent = Token & {
  id: string;
  policy: string;
  score?: number;
  screen?: string;
  signalReason?: string;
  kind: "decision" | "fill" | "scan";
  action: string;
  reason: string;
  at: string;
  net: number | null;
};

export function mergeEvents<T extends { id: string; at: string }>(
  previous: T[],
  incoming: T[],
  limit: number,
) {
  const events = new Map(previous.map((event) => [event.id, event]));
  for (const event of incoming) events.set(event.id, event);
  return [...events.values()]
    .sort(
      (a, b) => Date.parse(b.at) - Date.parse(a.at) || b.id.localeCompare(a.id),
    )
    .slice(0, limit);
}

export function useAgentStream() {
  const [events, setEvents] = useState<AgentEvent[]>([]);
  const [fills, setFills] = useState<AgentEvent[]>([]);
  const [scans, setScans] = useState<AgentScan[]>([]);
  const [receivedAt, setReceivedAt] = useState(0);
  const [status, setStatus] = useState<"Connecting" | "Live" | "Reconnecting">(
    "Connecting",
  );
  useEffect(() => {
    let disposed = false;
    let cursor = "";
    let retry = 500;
    let reconnectTimer: ReturnType<typeof setTimeout>;
    let watchdog: ReturnType<typeof setTimeout>;
    let socket: WebSocket;
    function connect() {
      const url = new URL("/api/paper-agents/socket", window.location.href);
      url.protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
      if (cursor) url.searchParams.set("after", cursor);
      socket = new WebSocket(url);
      const armTimeout = () => {
        clearTimeout(watchdog);
        watchdog = setTimeout(() => socket.close(), 25000);
      };
      armTimeout();
      socket.onmessage = (message) => {
        if (disposed) return;
        try {
          const data = JSON.parse(message.data);
          if (
            data.type !== "paper.agents" ||
            !Array.isArray(data.events) ||
            typeof data.cursor !== "string"
          )
            throw Error();
          const incoming: AgentEvent[] = data.events;
          if (Array.isArray(data.scans) && data.scans.length)
            setScans((previous) =>
              mergeEvents(previous, data.scans as AgentScan[], 120),
            );
          setReceivedAt(Date.now());
          if (incoming.length) {
            setEvents((previous) => mergeEvents(previous, incoming, 160));
            const receipts = incoming.filter((event) => event.kind === "fill");
            if (receipts.length)
              setFills((previous) => mergeEvents(previous, receipts, 400));
          }
          cursor = data.cursor;
          retry = 500;
          setStatus("Live");
          armTimeout();
        } catch {
          socket.close();
        }
      };
      socket.onclose = () => {
        clearTimeout(watchdog);
        if (disposed) return;
        setStatus("Reconnecting");
        reconnectTimer = setTimeout(connect, retry);
        retry = Math.min(retry * 2, 15000);
      };
    }
    connect();
    return () => {
      disposed = true;
      clearTimeout(reconnectTimer);
      clearTimeout(watchdog);
      socket.onclose = null;
      socket.close();
    };
  }, []);
  return { events, fills, scans, status, receivedAt };
}
