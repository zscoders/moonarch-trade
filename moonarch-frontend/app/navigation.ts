export const menus = [
  [
    "WORKSPACE",
    [
      ["overview", "Overview", "overview"],
      ["engine", "Autonomous Trade", "auto-trade"],
      ["radar", "Token Radar", "token-radar"],
      ["shield", "Token Intelligence", "token-intelligence"],
      ["target", "Smart Money", "smart-money"],
    ],
  ],
  [
    "TRADING & ENGINE",
    [
      ["positions", "Positions", "positions"],
      ["layers", "Strategies", "strategies"],
      ["lab", "Research Lab", "research-lab"],
    ],
  ],
  [
    "MANAGEMENT",
    [
      ["wallet", "Wallet", "wallet"],
      ["risk", "Risk Center", "risk-center"],
      ["journal", "Trade Journal", "trade-journal"],
      ["settings", "Settings", "settings"],
      ["cpu", "AI Usage & Cost", "ai-usage"],
      ["engine", "Engine Health", "engine-health"],
    ],
  ],
] as const;

export type Menu = NonNullable<(typeof menus)[number][1][number][2]>;
export type Mode = "PAPER" | "SHADOW";

export const stageMenus = {
  scanning: "token-radar",
  candidates: "token-intelligence",
  active: "positions",
  closed: "trade-journal",
  rejected: "token-intelligence",
} as const satisfies Record<string, Menu>;
export type Stage = keyof typeof stageMenus;

export function menuHref(menu: Menu, mode: Mode, stage?: Stage) {
  const query = new URLSearchParams();
  if (mode === "SHADOW") query.set("mode", mode);
  if (menu === "token-intelligence" && stage === "candidates") {
    query.set("stage", stage);
  }
  return "/" + menu + (query.size ? "?" + query : "");
}
