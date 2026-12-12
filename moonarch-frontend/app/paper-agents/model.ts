import type { Token, AgentScan, AgentEvent } from "./use-agent-stream";

export const descriptions: Record<string, string> = {
  "AR-Blitz/1":
    "Buys short-term momentum when trading accelerates and buyers outnumber sellers.",
  "AR-Sage/1":
    "Looks for a five-minute rebound with buying pressure during a one-hour decline.",
  "AR-Hype/1":
    "Tracks fresh Jupiter trending listings confirmed by buying pressure and price momentum. Trending is a proxy for attention.",
  "AR-Hex/1":
    "Requires a strict on-chain screen, broad holder coverage, limited concentration and organic net buying.",
  "AR-Ghost/1":
    "Waits for price momentum, accelerating activity, organic buying and holder distribution to agree.",
};
type Decision = Token & {
  screen: string;
  at: string;
  action: string;
  reason: string;
  components: Record<string, number>;
};
type Position = {
  screen: string;
  symbol: string;
  mint: string;
  at: string;
  state: string;
  reason: string;
  net: number | null;
};
export type Book = {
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
  scans?: AgentScan[];
  events?: AgentEvent[];
  screens15m: number;
  tokens15m: number;
  eligible15m: number;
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
