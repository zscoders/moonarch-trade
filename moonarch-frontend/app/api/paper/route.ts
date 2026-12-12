import { backendFetch, base, capability, selected } from "../backend";
const unavailable = () =>
  Response.json({ code: "PAPER_UNAVAILABLE" }, { status: 503 });
export async function GET(req: Request) {
  const p = new URL(req.url).searchParams;
  try {
    if (!(await selected(p.get("mode"), p.get("sessionId"))))
      return Response.json({ code: "SESSION_MISMATCH" }, { status: 403 });
    const target = new URL(
      p.has("stage") ? "/v1/auto-trade/lifecycle" : "/v1/portfolio/summary",
      base(),
    );
    for (const k of ["sessionId", "through", "after", "stage"])
      if (p.has(k)) target.searchParams.set(k, p.get(k)!);
    const r = await backendFetch(target, {
      cache: "no-store",
      signal: AbortSignal.timeout(4000),
    });
    return new Response(r.body, {
      status: r.status,
      headers: {
        "Content-Type": "application/json",
        "Cache-Control": "no-store",
      },
    });
  } catch {
    return unavailable();
  }
}
export async function POST(req: Request) {
  const origin = req.headers.get("origin") ?? "";
  const url = URL.parse(origin);
  const local = url && ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname)
    && (url.protocol === "http:" || url.protocol === "https:");
  const production = url?.protocol === "https:" && origin === process.env.MOONARCH_PUBLIC_ORIGIN;
  if (
    !url || url.origin !== origin || url.host !== req.headers.get("host") ||
    !(local || production) ||
    req.headers.get("content-type")?.split(";")[0].trim().toLowerCase() !== "application/json"
  )
    return Response.json({ code: "INVALID_PAPER_ORIGIN" }, { status: 403 });
  try {
    const b = await req.json();
    const agentCommand = b.mode === "PAPER_AGENTS" && ["pause", "resume"].includes(b.action) && !b.strategy && !b.position;
    let allowed = false;
    if (agentCommand) {
      const board = await backendFetch(new URL("/v1/paper-agents", base()), { cache: "no-store", signal: AbortSignal.timeout(5000) });
      if (board.ok) {
        const data = await board.json();
        allowed = typeof b.sessionId === "string" && (data.blitz24?.sessionId === b.sessionId ||
          data.agents.some((agent: {sessionId: string}) => agent.sessionId === b.sessionId));
      }
    } else {
      allowed = await selected(b.mode, b.sessionId);
    }
    if (!allowed)
      return Response.json({ code: "READ_ONLY" }, { status: 403 });
    const key = await capability();
    if (!key) return unavailable();
    const r = await backendFetch(new URL("/v1/auto-trade/command", base()), {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Moonarch-Control": key,
      },
      body: JSON.stringify(b),
      signal: AbortSignal.timeout(4500),
    });
    return new Response(r.body, {
      status: r.status,
      headers: {
        "Content-Type": "application/json",
        "Cache-Control": "no-store",
      },
    });
  } catch (error) {
    if (error instanceof Response) return error;
    return unavailable();
  }
}
