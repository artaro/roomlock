# 013: Search caching, learning notes

The contract is [spec 013](../specs/013-search-caching.md). This file explains the ideas behind it.

## Concepts

**Cache-aside.** The app asks the cache first. On a hit it answers from there. On a miss it asks the database, stores the answer in the cache, and returns it. The database stays the only source of truth, and the cache can be emptied at any time without losing anything. It is like React Query in a browser: a `queryKey`, a stored result, and a refetch when the result is no longer good. The difference is that this cache is shared by every visitor, so one wrong entry is wrong for everyone. [Cache-Aside pattern (Microsoft)](https://learn.microsoft.com/en-us/azure/architecture/patterns/cache-aside).

**TTL (time to live).** A number of seconds after which Redis deletes a key by itself. A short TTL is the simplest way to limit how wrong a cache can get: whatever else fails, an entry stored with a 60-second TTL is gone a minute later. On its own it is a poor way to stay correct, because a room sold one second after the entry was stored still shows for 59 seconds. Here it is the safety net under a faster mechanism. [Redis `EXPIRE`](https://redis.io/docs/latest/commands/expire/).

**Invalidation, and the stale-write race.** Invalidation means telling the cache that something changed. The obvious way is to delete the entry after the database commit. It has a hole. A slow search reads "1 room left", then a hold takes the room and deletes the entry, then the slow search stores what it read. The cache now says "1 room left", and nothing will delete it until the TTL. Facebook met the same problem and solved it with leases: the cache gives each reader a token on a miss and refuses a store whose token was cancelled by a delete. [Scaling Memcache at Facebook, section 3.2.1](https://www.usenix.org/conference/nsdi13/scaling-memcache-facebook).

**Versioned entries.** Another way to close the hole. Each city has a version, and each entry remembers the version it was read under. An entry counts only while the two match. A change doesn't look for entries to delete; it gives the city a new version, and every old entry stops counting at once, including one that a slow search stores later. The order matters: a reader takes the version **before** its query, and a writer changes it **after** its commit. A reader that sees the new version then also sees the new data.

**Thundering herd (cache stampede).** When a popular entry disappears, every request for it misses at the same moment and they all run the same query. The cache was protecting the database, and now the database gets the whole crowd at once. Go's `singleflight` fixes this inside one process: the first caller for a key runs the function, and callers that arrive meanwhile wait and share its result. One gap remains: a caller that missed the cache but arrives just after the first one finished would run the query again, so the function reads the cache once more before it queries. [`golang.org/x/sync/singleflight`](https://pkg.go.dev/golang.org/x/sync/singleflight).

**Fail open.** Spec 021's rate limiter fails closed: when unsure, it counts the request. A cache should do the opposite. When Redis is down or slow, search goes to Postgres as if there were no cache. That only works with a short time limit on every Redis call, because a server that accepts a connection and never answers is worse than one that is plainly down.

**Eviction.** A cache has a fixed amount of memory. When it is full, Redis removes keys to make room, and `maxmemory-policy` decides which. `volatile-ttl` removes the keys closest to expiry first, so one-minute pages go before one-hour versions. [Redis key eviction](https://redis.io/docs/latest/develop/reference/eviction/).

## Interview notes

Written when the spec is Done.

## Further reading

- [Scaling Memcache at Facebook (USENIX NSDI 2013)](https://www.usenix.org/conference/nsdi13/scaling-memcache-facebook): leases, stale sets and herds at a very large scale.
- [Redis key eviction](https://redis.io/docs/latest/develop/reference/eviction/)
