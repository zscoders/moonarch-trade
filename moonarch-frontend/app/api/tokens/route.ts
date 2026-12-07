export async function GET(request: Request) {
  const query = new URL(request.url).searchParams;
  const mint = query.get("mint");
  if (mint !== null && !/^[1-9A-HJ-NP-Za-km-z]{32,44}$/.test(mint))
    return Response.json({ code: "INVALID_MINT" }, { status: 400 });
  const base = process.env.MOONARCH_API_URL || "http://127.0.0.1:8180";
  const target = new URL(mint ? "/v1/tokens/" + mint : "/v1/tokens", base);
  for (const key of mint
    ? ["snapshot"]
    : ["limit", "after", "through", "discoveryThrough", "verdict"]) {
    const value = query.get(key);
    if (value !== null) target.searchParams.set(key, value);
  }
  try {
    const res = await fetch(target, {
      cache: "no-store",
      signal: AbortSignal.timeout(4500),
    });
    return new Response(res.body, {
      status: res.status,
      headers: {
        "Cache-Control": "no-store",
        "Content-Type": "application/json",
      },
    });
  } catch {
    return Response.json({ code: "SCREEN_UNAVAILABLE" }, { status: 503 });
  }
}
