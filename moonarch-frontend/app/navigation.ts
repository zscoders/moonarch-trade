export const menus = [
  [
    "WORKSPACE",
    [
      ["overview", "Overview", "overview"],
      ["engine", "Autonomous Trade", "auto-trade"],
      ["radar", "Trading Activity", "trading-activity"],
      ["target", "Smart Money", "smart-money"],
    ],
  ],
  [
    "TRADING & ENGINE",
    [
      ["layers", "Strategies", "strategies"],
      ["lab", "Paper Agents", "paper-agents"],
      ["lab", "Research Lab", "research-lab"],
    ],
  ],
  [
    "MANAGEMENT",
    [
      ["wallet", "Wallet", "wallet"],
      ["risk", "Risk Center", "risk-center"],
      ["settings", "Settings", "settings"],
      ["cpu", "AI Usage & Cost", "ai-usage"],
      ["engine", "Engine Health", "engine-health"],
    ],
  ],
] as const;

export type Menu = NonNullable<(typeof menus)[number][1][number][2]>;
export type Mode = "PAPER" | "SHADOW";

export const stages = [
  ["scanning", "Scanning"],
  ["candidates", "Candidates"],
  ["active", "Active Trades"],
  ["closed", "Closed Trades"],
  ["rejected", "Rejected"],
] as const;
export type Stage = (typeof stages)[number][0];

export function isStage(value: string | null): value is Stage {
  return stages.some(([id]) => id === value);
}

export function menuHref(menu: Menu, mode: Mode, stage?: Stage) {
  const query = new URLSearchParams();
  if (mode === "SHADOW") query.set("mode", mode);
  if (menu === "trading-activity" && stage && stage !== "scanning") {
    query.set("stage", stage);
  }
  return "/" + menu + (query.size ? "?" + query : "");
}
