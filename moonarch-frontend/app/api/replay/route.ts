import { backendFetch, base } from "../backend";
export async function GET(request: Request) {
  const target = new URL("/v1/ingestion/replay", base());
  const query = new URL(request.url).searchParams;
  for (const key of ["source", "after", "through", "limit"]) {
    const value = query.get(key);
    if (value !== null) target.searchParams.set(key, value);
  }
  try {
    const res = await backendFetch(target, {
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
  } catch (error) {
    if (error instanceof Response) return error;
    return Response.json({ code: "REPLAY_UNAVAILABLE" }, { status: 503 });
  }
}
