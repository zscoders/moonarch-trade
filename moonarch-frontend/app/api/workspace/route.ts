export async function GET(request: Request) {
  const mode = new URL(request.url).searchParams.get("mode") ?? "PAPER";
  if (mode !== "PAPER" && mode !== "SHADOW") {
    return Response.json(
      { code: mode === "LIVE" ? "LIVE_DISABLED" : "UNSUPPORTED_MODE" },
      { status: mode === "LIVE" ? 403 : 400 },
    );
  }
  const base = process.env.MOONARCH_API_URL || "http://127.0.0.1:8180";
  const options = {
    cache: "no-store" as const,
    signal: AbortSignal.timeout(4500),
  };
  try {
    const [session, feed, sources] = await Promise.all([
      fetch(new URL("/v1/auto-trade/session?mode=" + mode, base), options),
      fetch(new URL("/v1/market/sol-usdc", base), options),
      fetch(new URL("/v1/ingestion/sources", base), options),
    ]);
    if (!session.ok || !feed.ok || !sources.ok)
      throw new Error("Workspace unavailable");
    return Response.json(
      {
        session: await session.json(),
        feed: await feed.json(),
        sources: await sources.json(),
      },
      { headers: { "Cache-Control": "no-store" } },
    );
  } catch {
    return Response.json(
      { code: "WORKSPACE_UNAVAILABLE" },
      { status: 503, headers: { "Cache-Control": "no-store" } },
    );
  }
}
