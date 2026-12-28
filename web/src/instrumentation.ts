// Next.js runs this once, before the first request (spec 014 section 6.2).
export async function register() {
  if (process.env.NEXT_RUNTIME === "nodejs") {
    const { startTracing } = await import("./lib/tracing");
    startTracing();
  }
}
