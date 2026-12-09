# Terminal UI design
## Visual direction
Use the moonarch.trade wordmark with the default dark palette from Hyperliquid Trade. Onest is primary UI font for body, labels, headings and numeric displays with tabular numerals. Use system-ui fallback if unavailable; mono only for addresses/hash where helpful. Production Next.js should load Onest at build via next/font/google or install `@fontsource-variable/onest`; verify actual rendered font. HTML prototype links Google Fonts and falls back offline. Font binaries are not included. The archived screenshots use the system fallback. [Hyperliquid Trade](https://app.hyperliquid.xyz/trade)

| Token | Value | Role |
|---|---|---|
| `background` | `#0D171C` | Page, sidebar and header |
| `surface` | `#131D21` | Cards and panels |
| `raised` | `#192327` | Inputs, menus and tooltips |
| `raised-high` | `#262F33` | Secondary buttons |
| `border` / `line` | `#313B40` / `#232D31` | Control outlines / dividers and chart grid |
| `foreground` | `#F6FEFD` | Headings, amounts and body text |
| `text-secondary` / `muted` | `#D1D9DB` / `#949E9C` | Navigation and metric labels / supporting text |
| `primary` / `primary-hover` | `#50D2C1` / `#6DF1DF` | Primary action, keyboard focus / action hover |
| `on-primary` | `#04060C` | Text on filled primary buttons |
| `tint` / `tint-border` | `#0E3530` / `#17453F` | Selected navigation background / outline |
| `profit` | `#20A97F` | Positive P&L, buys and healthy status |
| `loss` / `loss-tint` | `#ED7088` / `#361C21` | Negative P&L and risk / risk badge background |
| `warning` | `#FFB648` | Warnings and stale data |
| `chart-axis` | `#B2B5BE` | Chart axis labels |

Desktop sidebar 220px, header 56px, compact layout, 10px panel gaps, 12px × 14px desktop panel padding, 7px × 8px table cells, 10px mobile panel padding, 8px panel radius, 5px control radius, responsive navigation and scrollable tables. Use textual status as well as color. Keyboard focus and semantic labels; test WCAG contrast and keyboard navigation before production. The header toggle collapses desktop navigation to a 60px icon rail and remembers the choice across visits. On small screens a 48px icon rail remains available alongside the full navigation drawer.

[Open interactive prototype](../ui/index.html). No wallet or market API calls. Navigation, lifecycle tabs, position inspect, radar filters, simulated pause/resume, mode and local configuration preview. Stop signing/wallet and other external actions are demo-only. All numbers and assets are synthetic. The screenshots below document the previous palette at 1440×1000 and 390×844. The interactive prototype uses the current palette.

| Page | Preview |
|---|---|
| Overview | [PNG](../ui/previews/01-overview.png) |
| Token Radar | [PNG](../ui/previews/02-radar.png) |
| Token Intelligence | [PNG](../ui/previews/03-intel.png) |
| Smart Money | [PNG](../ui/previews/04-smart.png) |
| Auto Trade — Active Trades | [PNG](../ui/previews/05-auto-trade.png) |
| Positions | [PNG](../ui/previews/06-positions.png) |
| Strategies | [PNG](../ui/previews/07-strategies.png) |
| Research Lab | [PNG](../ui/previews/08-lab.png) |
| Wallet | [PNG](../ui/previews/09-wallet.png) |
| Risk Center | [PNG](../ui/previews/10-risk.png) |
| Journal | [PNG](../ui/previews/11-journal.png) |
| Settings | [PNG](../ui/previews/12-settings.png) |
| Mobile Overview | [PNG](../ui/previews/13-mobile-overview.png) |
| Auto Trade — Scanning | [PNG](../ui/previews/14-auto-scanning.png) |
| Auto Trade — Candidates | [PNG](../ui/previews/15-auto-candidates.png) |
| Auto Trade — Closed Trades | [PNG](../ui/previews/16-auto-closed.png) |
| Auto Trade — Rejected | [PNG](../ui/previews/17-auto-rejected.png) |
| Auto Trade — Position detail | [PNG](../ui/previews/18-auto-detail.png) |
| Mobile Auto Trade | [PNG](../ui/previews/19-mobile-auto-trade.png) |
| AI Usage & Cost | [PNG](../ui/previews/20-ai-usage.png) |
| Engine Health & Performance | [PNG](../ui/previews/21-engine-health.png) |
| Mobile AI Usage | [PNG](../ui/previews/22-mobile-ai-usage.png) |
| Mobile Engine Health | [PNG](../ui/previews/23-mobile-engine-health.png) |
| Mobile Research Lab | [PNG](../ui/previews/24-mobile-lab.png) |

Research Lab keeps the workspace selector in the header. Four coverage counts sit above the fold selector and comparison table. Diagnostics and local decisions share one row on wide screens and stack below 900px. The expandable replay manifest contains the run identifier and watermarks. Table cells can scroll horizontally within their panel on small screens. [Interactive Research Lab prototype](../ui/index.html#lab)

Wallet presents Phantom identity and the Shadow watch address in adjacent panels. The unsigned Jupiter preview appears in Live Market. Local receipts label token deltas in raw units and fees in lamports. [Implemented compact Wallet](../ui/previews/phase5-wallet.png)

## Production UX
Mode always visible. Live requires readiness and explicit approval; show effect of pause, exit-only and stop signing. Confirm destructive actions and track pending/unknown/stranded state until reconciliation. Distinguish estimated vs realized values, quote age, timestamp, fees, currency, model and data provenance. Protected reserve never treated as spendable. No secret input in UI. Show loading, empty, stale, denied and error/retry states. Test 1440/1024/390 viewport, keyboard, contrast and accessible tables. See [Auto Trade UX/API](15-auto-trade.md).

Overview and Auto Trade share the [portfolio valuation and streaming contract](16-realtime-portfolio.md). The prototype demonstrates synthetic equity ticks and stale quotes. The [AI budget calculator](17-ai-cost-management.md) uses illustrative rates and the [Engine Health view](18-performance-architecture.md) shows simulated queues, latency and degradation.

## Auto Trade screening activity

The Market scanner leads the Paper and Live Market workspaces with a shared feed of completed Solana screens. Show the last twelve events, including rescreens, with observation time in WIB, snapshot identifier, DEX, verdict and blocker detail. The fifteen-minute counters show both events and distinct pools. The Momentum watch table ranks rising markets with more buys than sells, using fresh five-minute DEX observations from $100,000 to $50 million in market cap. A watched coin can show BLOCK and its archived evidence remains accessible. Update the feed every four seconds and show a stale or disconnected state if observations stop.

Paper and Live Market show the active AR-S2 exit policy, next executable allocation and available slots for their respective simulation accounts. Each portfolio counts reconciled positions reaching 51% net gain under percentage-based exits. Position details show the observed market cap relative to the frozen entry cap when both exist, its observation time, the executable valuation and the position’s own exit terms.

The Auto Trade scanner shows newly discovered pools with the archive timestamp in WIB. Discovery and completed AR-Shield decisions have independent watermarks. Both workspaces subscribe on the existing portfolio stream. A reconnect receives the current snapshot, and the HTTP scanner stays available during an interruption.

The scanner header shows the local discovery total, small-cap and mid-cap counts at discovery, distinct pools screened in the last 15 minutes and pools awaiting their first full screen. The two cap counts exclude missing and out-of-band values. [Band definitions and security gates](04-security-intelligence.md#ar-shield-v5-in-paper-research)
