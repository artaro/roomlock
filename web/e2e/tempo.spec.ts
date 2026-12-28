import { type ChildProcess, spawn } from "node:child_process";
import { once } from "node:events";
import { type AddressInfo, createServer, type Server } from "node:net";

import { expect, test } from "@playwright/test";

import { MOCK_API, searchUrl } from "./helpers";

// Spec 014 R13: each case has its own web server, whose Tempo is broken in one
// way. It needs the production build, as the other tests here do.

/** A port on this machine; the server accepts connections and never answers. */
async function silentServer() {
  const server = createServer(() => {});
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  return { server, port: (server.address() as AddressInfo).port };
}
async function closedPort() {
  const { server, port } = await silentServer();
  server.close();
  return port;
}

for (const tempo of ["closed", "hanging"]) {
  test(`014 R13: pages and actions work without Tempo (${tempo})`, async ({
    page,
  }) => {
    let web: ChildProcess | undefined;
    let hanging: Server | undefined;
    let tries = 0;
    try {
      let tempoPort = await closedPort();
      if (tempo === "hanging") {
        const silent = await silentServer();
        hanging = silent.server.on("connection", () => tries++);
        tempoPort = silent.port;
      }
      const port = await closedPort();
      const base = `http://localhost:${port}`;
      let output = "";
      web = spawn(
        process.execPath,
        ["node_modules/next/dist/bin/next", "start", "-p", String(port)],
        {
          env: {
            ...process.env,
            API_URL: MOCK_API,
            OTEL_EXPORTER_OTLP_ENDPOINT: `http://127.0.0.1:${tempoPort}`,
          },
          detached: true, // a process group, so the end stops its children too
        }
      );
      web.stdout!.on("data", (d) => (output += d));
      web.stderr!.on("data", (d) => (output += d));
      await expect
        .poll(() => output, { timeout: 30_000 })
        .toContain("Ready in");

      // The exporter gives up on one try after 10 seconds; nobody waits for it.
      const quick = { timeout: 5000 };
      // Spans are sent after a second, so these pages, and the sign-in after
      // them, meet a failed or a stuck export.
      for (const end = Date.now() + 2500; Date.now() < end;) {
        await page.goto(base + searchUrl("Bangkok"), quick);
        await expect(page.getByRole("heading", { level: 1 })).toHaveText(
          / hotels? in Bangkok$/,
          quick
        );
      }
      if (hanging) expect(tries).toBeGreaterThan(0);
      await page.goto(`${base}/login`, quick);
      const email = `user-${Math.random().toString(36).slice(2, 10)}@example.com`;
      await page.getByLabel("Email").fill(email);
      await page.getByLabel("Password").fill("correct horse battery");
      await page.getByRole("button", { name: "Sign in" }).click();
      await expect(page.getByRole("link", { name: "My trips" })).toBeVisible(
        quick
      );
      expect(web.exitCode).toBeNull();
      expect(output).not.toMatch(/error|unhandled/i);
    } finally {
      if (web?.pid) process.kill(-web.pid, "SIGKILL");
      hanging?.close();
    }
  });
}
