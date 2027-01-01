import "@fontsource-variable/inter";
import "@fontsource-variable/manrope";
import "@fontsource-variable/noto-sans-thai";
import "./globals.css";

import type { Metadata } from "next";
import Link from "next/link";
import { connection } from "next/server";

export const metadata: Metadata = {
  title: "Roomlock",
  description: "Hotel booking",
};

export default async function RootLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  // Renders every page per request: one built in advance has no nonce, so its
  // scripts wouldn't run (spec 017 R19).
  await connection();
  return (
    <html lang="en">
      <body>
        {children}
        {/* On every page (spec 017 R5). */}
        <footer className="text-muted-foreground mx-auto max-w-6xl px-4 py-8 text-center text-sm">
          Roomlock is a portfolio demo. The hotels are invented, and no real
          money moves.{" "}
          <Link
            href="/privacy"
            prefetch={false}
            className="text-primary focus-visible:ring-ring inline-flex min-h-6 items-center rounded-sm underline underline-offset-4 outline-none focus-visible:ring-[3px]"
          >
            Privacy
          </Link>
        </footer>
      </body>
    </html>
  );
}
