import type { NextConfig } from "next";

import { COMMIT_HEADER, commitSha } from "./src/lib/build-info";
import { NoZeroModuleId } from "./src/lib/no-zero-module-id";
import { FILE_POLICY } from "./src/lib/page-policy";

const commit = commitSha();

const nextConfig: NextConfig = {
  output: "standalone",
  // A client component whose module gets id 0 is left out of the client
  // manifest by Next 15.5 (see the plugin's file).
  webpack(config, { isServer }) {
    if (!isServer) config.plugins.push(new NoZeroModuleId());
    return config;
  },
  // Spec 011 R17: a Server Action is a public endpoint; its forms are tiny.
  experimental: { serverActions: { bodySizeLimit: "16kb" } },
  async headers() {
    return [
      // Spec 007 R6: which commit served this response.
      { source: "/:path*", headers: [{ key: COMMIT_HEADER, value: commit }] },
      // Spec 017 R19: what src/middleware.ts skips.
      ...["/_next/static/:path*", "/photos/:path*", "/favicon.ico"].map(
        (source) => ({
          source,
          headers: [{ key: "Content-Security-Policy", value: FILE_POLICY }],
        })
      ),
    ];
  },
};

export default nextConfig;
