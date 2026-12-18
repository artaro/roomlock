import "server-only";

import { cache } from "react";

import { makeApi } from "./client";

// Accounts for the pages and actions of spec 011 (R2 to R7).
export const api = makeApi();

/**
 * The signed-in user for this request, or how asking failed. Cached per
 * render, so the header and the page share one GET /auth/me.
 */
export const getMe = cache((session: string) => api.getMe({ session }));
