import { once } from "node:events";
import { readFileSync } from "node:fs";
import { connect, type Socket } from "node:net";

import { expect } from "@playwright/test";

import { test } from "./helpers";
import { startWeb } from "./web-server";

const MB = 1_000_000;
const UPLOADS = 40;

test("011 R17: unfinished large uploads don't fill the memory", async () => {
  // eslint-disable-next-line sonarjs/no-skipped-tests -- macOS has no /proc; CI runs it
  test.skip(process.platform !== "linux", "reads the memory from /proc");
  const web = await startWeb();
  const sockets: Socket[] = [];
  const megabytes = () =>
    Number(
      /VmRSS:\s+(\d+) kB/.exec(
        readFileSync(`/proc/${web.process.pid}/status`, "utf8")
      )![1]
    ) / 1000;
  try {
    expect((await fetch(`${web.base}/login`)).status).toBe(200);
    const before = megabytes();
    // Each announces 10 MB, sends 9.5 and then waits, as a stalled browser would.
    await Promise.all(
      Array.from({ length: UPLOADS }, async () => {
        const socket = connect(web.port, "localhost");
        sockets.push(socket);
        await once(socket, "connect");
        socket.resume();
        socket.write(
          `POST /login HTTP/1.1\r\nHost: localhost\r\nContent-Type: text/plain\r\nNext-Action: ${"7f".padEnd(42, "0")}\r\nContent-Length: ${10 * MB}\r\n\r\n`
        );
        const sent = new Promise((done) =>
          socket.write(Buffer.alloc(9.5 * MB), done)
        );
        // A server that refuses early closes the connection instead.
        await Promise.race([sent, once(socket, "close")]);
      })
    );
    // Kept whole, they would take 380 MB; staging's pod may use 384 MiB.
    const grown = megabytes() - before;
    expect(grown).toBeLessThan(150);
    expect((await fetch(`${web.base}/login`)).status).toBe(200);
  } finally {
    sockets.forEach((s) => s.destroy());
    web.stop();
  }
});
