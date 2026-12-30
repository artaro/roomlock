import { type ChildProcess, spawn } from "node:child_process";
import { once } from "node:events";
import { type AddressInfo, createServer } from "node:net";

import { expect } from "@playwright/test";

import { MOCK_API } from "./helpers";

// A web server of a test's own, for tests that would disturb the others'.

/** A port on this machine; the server accepts connections and never answers. */
export async function silentServer() {
  const server = createServer(() => {});
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  return { server, port: (server.address() as AddressInfo).port };
}
export async function closedPort() {
  const { server, port } = await silentServer();
  server.close();
  return port;
}

export type Web = {
  process: ChildProcess;
  base: string;
  port: number;
  output: () => string;
  stop: () => void;
};

/** `next start` on the production build, with the fake API. */
export async function startWeb(env: Record<string, string> = {}): Promise<Web> {
  const port = await closedPort();
  const web = spawn(
    process.execPath,
    ["node_modules/next/dist/bin/next", "start", "-p", String(port)],
    {
      env: { ...process.env, API_URL: MOCK_API, ...env },
      detached: true, // a process group, so the end stops its children too
    }
  );
  let output = "";
  web.stdout.on("data", (d) => (output += d));
  web.stderr.on("data", (d) => (output += d));
  const stop = () => {
    if (web.pid) process.kill(-web.pid, "SIGKILL");
  };
  try {
    await expect.poll(() => output, { timeout: 30_000 }).toContain("Ready in");
  } catch (e) {
    stop();
    throw e;
  }
  return {
    process: web,
    base: `http://localhost:${port}`,
    port,
    output: () => output,
    stop,
  };
}
