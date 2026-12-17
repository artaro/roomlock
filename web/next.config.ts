import type { NextConfig } from "next";

import { COMMIT_HEADER, commitSha } from "./src/lib/build-info";

const commit = commitSha();

const nextConfig: NextConfig = {
  output: "standalone",
  // Spec 011 R17: a Server Action is a public endpoint; its forms are tiny.
  experimental: { serverActions: { bodySizeLimit: "16kb" } },
  // Spec 007 R6: which commit served this response.
  async headers() {
    return [
      { source: "/:path*", headers: [{ key: COMMIT_HEADER, value: commit }] },
    ];
  },
};

export default nextConfig;
