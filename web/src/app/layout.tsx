import "@fontsource-variable/inter";
import "@fontsource-variable/manrope";
import "@fontsource-variable/noto-sans-thai";
import "./globals.css";

import type { Metadata } from "next";

export const metadata: Metadata = {
  title: "Roomlock",
  description: "Hotel booking",
};

export default function RootLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="en">
      <body>{children}</body>
    </html>
  );
}
