// A photo that exists is served from public/ before this route is asked. For
// any other path, Next.js would render the not-found page, but the middleware
// skips /photos/, so that page would have no nonce (spec 017 R19).
const notFound = () =>
  new Response("Not Found", {
    status: 404,
    headers: { "Content-Type": "text/plain" },
  });

export {
  notFound as DELETE,
  notFound as GET,
  notFound as OPTIONS,
  notFound as PATCH,
  notFound as POST,
  notFound as PUT,
};
