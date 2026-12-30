import "@fontsource-variable/inter";
import "@fontsource-variable/manrope";
import "@fontsource-variable/noto-sans-thai";
import "./globals.css";

import type { Metadata } from "next";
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
      <body>{children}</body>
    </html>
  );
}
