import { backendFetch, base } from "../backend";
export async function GET(request: Request) {
  const mode = new URL(request.url).searchParams.get("mode") ?? "PAPER";
  if (mode !== "PAPER" && mode !== "SHADOW") {
    return Response.json(
      { code: mode === "LIVE" ? "LIVE_DISABLED" : "UNSUPPORTED_MODE" },
      { status: mode === "LIVE" ? 403 : 400 },
    );
  }
  const options = {
    cache: "no-store" as const,
    signal: AbortSignal.timeout(4500),
  };
  try {
    const results = await Promise.allSettled([
      backendFetch(new URL("/v1/auto-trade/session?mode=" + mode, base()), options),
      backendFetch(new URL("/v1/market/sol-usdc", base()), options),
      backendFetch(new URL("/v1/ingestion/sources", base()), options),
    ].map(async pending => {
      const response = await pending;
      if (!response.ok) throw new Error("Workspace data unavailable");
      return response.json();
    }));
    // Authentication failures still invalidate the whole response.
    for (const result of results)
      if (result.status === "rejected" && result.reason instanceof Response) throw result.reason;
    const [session, feed, sources] = results;
    if (session.status === "rejected") throw session.reason;
    return Response.json(
      {
        session: session.value,
        feed: feed.status === "fulfilled" ? feed.value : null,
        sources: sources.status === "fulfilled" ? sources.value : null,
        unavailable: [
          ...(feed.status === "rejected" ? ["feed"] : []),
          ...(sources.status === "rejected" ? ["sources"] : []),
        ],
      },
      { headers: { "Cache-Control": "no-store" } },
    );
  } catch (error) {
    if (error instanceof Response) return error;
    return Response.json(
      { code: "WORKSPACE_UNAVAILABLE" },
      { status: 503, headers: { "Cache-Control": "no-store" } },
    );
  }
}
