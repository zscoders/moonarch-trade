import { backendFetch, base } from "../backend";

export async function GET() {
  try {
    const result = await backendFetch(new URL("/v1/screener", base()), {
      cache: "no-store",
      signal: AbortSignal.timeout(5000),
    });
    return new Response(result.body, {
      status: result.status,
      headers: { "Cache-Control": "no-store", "Content-Type": "application/json" },
    });
  } catch (error) {
    if (error instanceof Response) return error;
    return Response.json({ code: "SCREENER_OFFLINE" }, { status: 503 });
  }
}
