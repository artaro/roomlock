// Fails unless the API answers searches through Redis (spec 013 R12), so a CI
// job can't pass with the cache off by accident. It searches first, because
// pages live only 60 seconds. Node alone, as the job's image has no redis-cli.
//
// Usage: node scripts/check_search_cache.mjs <api url> <redis host:port>
import net from "node:net";

const [api, redis] = process.argv.slice(2);
const day = (n) => new Date(Date.now() + n * 86_400_000).toISOString().slice(0, 10);
const res = await fetch(`${api}/hotels?city=Bangkok&checkIn=${day(7)}&checkOut=${day(10)}&guests=2`);
if (!res.ok) throw new Error(`search: ${res.status} ${await res.text()}`);

const [host, port] = redis.split(":");
const reply = await new Promise((resolve, reject) => {
  const socket = net.connect(Number(port), host, () => socket.write("KEYS search:page:v1:*\r\nQUIT\r\n"));
  let data = "";
  socket.setTimeout(5000, () => socket.destroy(new Error("Redis didn't answer in 5 s")));
  socket.on("data", (chunk) => (data += chunk));
  socket.on("end", () => resolve(data));
  socket.on("error", reject);
});
const pages = Number(/^\*(\d+)/.exec(reply)?.[1] ?? 0);
if (pages === 0) throw new Error(`Redis holds no search page; it answered ${JSON.stringify(reply)}`);
console.log(`Redis holds ${pages} search page(s)`);
