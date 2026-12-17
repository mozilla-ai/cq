# Node Discovery Protocol

## Purpose

A `cq` node serves a frontend (SPA) and a backend (HTTP API). The two pieces can be deployed:

- **Same origin** (single host, single port — the default `./server` Docker image, localhost dev). The reference shape.
- **Split origin** (SPA on a CDN, API on an application load balancer or behind a reverse proxy).

`cq` clients (CLI, Go SDK, Python SDK, MCP server) accept a single `--addr` from the user — typically the human-friendly URL of the node (e.g. `https://example.com`). The discovery protocol lets a node tell those clients where the API actually lives and what protocol version it speaks, without operators having to leak internal hostnames into their UX.

## The Document

A node MAY publish a JSON document at:

```
GET {addr}/.well-known/cq-node.json
```

Content type: `application/json`.

Schema: [`schema/node_discovery.json`](https://github.com/mozilla-ai/cq/tree/docs/v0.4.0/schema/node_discovery.json).

### Example — split origin

Served from `https://example.com/.well-known/cq-node.json`:

```json
{
  "version": 1,
  "api_base_url": "https://api.example.com/api/v1",
  "api_version": "v1",
  "node_name": "example"
}
```

### Example — same origin (default; document not required)

A node serving the API at `{addr}/api/v1` and the SPA at `{addr}/` MAY omit the document entirely. Clients fall back to:

```
api_base_url = {addr}/api/v1
api_version  = v1
```

### Fields

- `version` (required, integer) — discovery schema version. Currently `1`.
- `api_base_url` (required, string URL) — **complete URL** the client uses verbatim. Client appends only resource paths (e.g. `/knowledge`, `/oauth/start`). Any `/api/v1` prefix lives inside this URL.
- `api_version` (required, string) — protocol version spoken at `api_base_url`. Pattern `v\d+`. Used for compatibility checks, not URL construction.
- `node_name` (optional, string) — human-readable node name for display.

## Client Behavior

Clients MUST:

1. Issue `GET {addr}/.well-known/cq-node.json` once per address per cache TTL.
2. On `3xx`: error. Do not follow the redirect. A node serves its discovery document at the address itself, so a followed hop would choose the document in the node's place.
3. On `404`: use defaults silently (operator did not declare).
4. On `200` with valid JSON conforming to the schema: trust and cache.
5. On `200` with `Content-Type: text/html`: error with a message identifying the likely cause (the addr points at a SPA, not a cq node). Do not fall back.
6. On `200` with malformed JSON: error. Do not fall back.
7. On `5xx` / timeout / connection refused: retry with short backoff (2-3 attempts), then error. Do not fall back.
8. On `api_version` mismatch with the client's supported set: error with the version mismatch surfaced clearly.

Clients MAY:

- Cache the response on disk (CLI) or in memory (SDK, MCP server). Recommended TTL: 24 hours.
- Force refresh via a `--refresh` style flag.

### Unencrypted connections

A discovery document names where a client later sends a credential, so the connection rule governs both the address and the published `api_base_url`.

Clients MUST:

1. Refuse plain `http` to a host on the network. `https` is accepted, and so is plain `http` to a loopback host, because that request reaches no network.
2. Judge the address before fetching the document, because the document names where a request is sent.
3. Judge `api_base_url` before caching the document, and again before returning it, so a cached document is judged under the rule in force now rather than the rule in force when it was cached.
4. Send a request to a loopback host direct, bypassing any proxy named in the environment. A configured proxy is on the network, so routing a loopback request through one would put a credential on the wire in clear text and break rule 1.
5. Judge every redirect on a later request to `api_base_url` the same way, so a node cannot redirect one onto an unencrypted connection.
6. Treat a destination they cannot parse as refused.

Clients MAY offer an explicit opt-in that permits plain `http` to a host on the network. A client that does MUST judge the address on every lookup, including one answered from cache, so a document obtained under the opt-in is not reused once the opt-in is removed.

## Operator Recipes

### Reference server (`./server`)

The Docker image at `mozilla-ai/cq-server` is same-origin by construction. No discovery document needed.

### Split-origin behind a CDN or load balancer

Serve a static `cq-node.json` from the SPA origin at the `/.well-known/cq-node.json` path. Set `api_base_url` to the **complete URL clients should call**, including any version prefix the API expects. Whether the API host is internal-only or public is irrelevant — the URL only needs to be reachable from clients.

### Reverse proxy stripping path prefix

If your reverse proxy strips `/api/v1` before reaching the upstream:

```json
{
  "version": 1,
  "api_base_url": "https://api.example.com",
  "api_version": "v1"
}
```

The client calls `https://api.example.com/oauth/start` directly; the proxy is responsible for routing to the right upstream version.

## Protocol Versioning

`version` (the discovery document version) and `api_version` (the cq HTTP API version) evolve independently. A `version: 2` discovery document with breaking changes can still describe a `v1` API and vice versa.
