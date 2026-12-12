import type { Token, AgentScan, AgentEvent } from "./use-agent-stream";

export const descriptions: Record<string, string> = {
  "AR-Blitz/2":
    "Requires five-minute momentum above round-trip costs. Volume spikes, a rising trade rate and buyer pressure add points.",
  "AR-Sage/2":
    "Requires an hourly pullback and a five-minute rebound. Buyer pressure, organic buys and recovery above costs add points.",
  "AR-Hype/2":
    "Requires a Jupiter trending observation within five minutes. Buyer pressure, momentum and trade acceleration add points.",
  "AR-Hex/2":
    "Requires a strict on-chain pass with a trace and distributed holders. Net inflow, organic buys and buyer pressure add points.",
  "AR-Ghost/2":
    "Looks for accumulation before a breakout. Requires buyer pressure, a five-minute move from −1% to +2% and either positive net flow or a rising buyer share.",
};
type Decision = Token & {
  screen: string;
  at: string;
  action: string;
  reason: string;
  score: number;
  signalReason: string;
  components: Record<string, number>;
};
type Position = Token & {
  screen: string;
  symbol: string;
  mint: string;
  at: string;
  state: string;
  reason: string;
  net: number | null;
};
export type Book = {
  evaluated: number;
  qualified: number;
  threshold: number;
  checkedAt: string | null;
  policy: string;
  sessionId: string;
  version: string;
  state: string;
  fault: string;
  healthy: boolean;
  cash: number;
  reserve: number;
  feeBalance: number;
  fees: number;
  equity: number | null;
  realized: number;
  closed: number;
  wins: number;
  open: number;
  settledDrawdownPct: number;
  decisions: Decision[];
  positions: Position[];
  hourTrends: { trend: string; closed: number; wins: number; net: number }[];
};
export type Board = {
  blitz24?: import("./blitz24").BlitzRun;
  scans?: AgentScan[];
  events?: AgentEvent[];
  screens15m: number;
  tokens15m: number;
  full15m: number;
  archive: Pick<Book, "policy" | "realized" | "open" | "closed" | "wins" | "evaluated">[];
  latestToken: Token | null;
  startedAt: string;
  checkedAt: string | null;
  latestScreenAt: string | null;
  evaluated: number;
  agents: Book[];
};
export const usd = (v: number | null) =>
  v === null
    ? "Unpriced"
    : (v / 1e6).toLocaleString("en-US", {
        minimumFractionDigits: 2,
        maximumFractionDigits: 6,
      });
export const date = (s: string) =>
  new Date(s).toLocaleString("en-GB", {
    timeZone: "Asia/Jakarta",
    dateStyle: "short",
    timeStyle: "medium",
  }) + " WIB";
export const human = (s: string) =>
  s
    .replace(/([a-z])([A-Z])/g, "$1 $2")
    .replaceAll("_", " ")
    .toLowerCase();
export const name = (p: string) => p.split("/")[0];

export function rationale(d: { reason: string; signalReason?: string }) {
  const signal = d.signalReason;
  return signal && signal !== d.reason
    ? human(signal) + " · Blocked by " + human(d.reason)
    : human(d.reason);
}
