import path from "node:path";
import type { NextConfig } from "next";

// web/ is the workspace root. Without this, Next picks the folder of any
// lockfile it finds higher up (such as ~/yarn.lock) and warns on every start.
const root = path.join(__dirname);

const nextConfig: NextConfig = {
  output: "standalone",
  outputFileTracingRoot: root,
  turbopack: { root },
};

export default nextConfig;
