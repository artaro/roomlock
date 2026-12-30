import { type Server } from "node:net";

import { expect } from "@playwright/test";

import { searchUrl, test } from "./helpers";
import { closedPort, silentServer, startWeb, type Web } from "./web-server";

// Spec 014 R13: each case has its own web server, whose Tempo is broken in one
// way. It needs the production build, as the other tests here do.

for (const tempo of ["closed", "hanging"]) {
  test(`014 R13: pages and actions work without Tempo (${tempo})`, async ({
    page,
  }) => {
    let web: Web | undefined;
    let hanging: Server | undefined;
    let tries = 0;
    try {
      let tempoPort = await closedPort();
      if (tempo === "hanging") {
        const silent = await silentServer();
        hanging = silent.server.on("connection", () => tries++);
        tempoPort = silent.port;
      }
      web = await startWeb({
        OTEL_EXPORTER_OTLP_ENDPOINT: `http://127.0.0.1:${tempoPort}`,
      });
      const { base } = web;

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
      expect(web.process.exitCode).toBeNull();
      expect(web.output()).not.toMatch(/error|unhandled/i);
    } finally {
      web?.stop();
      hanging?.close();
    }
  });
}
