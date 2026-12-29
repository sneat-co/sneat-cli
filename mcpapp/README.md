# Hosted Sneat MCP

The HTTP host mounts this package alongside the existing OAuth service. The
local `sneat mcp on/off` switch affects only the local stdio server. A hosted
connection can be revoked independently in **Connected assistants**.

- The public HTTP endpoint is `https://mcp.sneat.app/mcp`. Discovery is public.
  MCP requests require OAuth, including initialization and listing tools. The request origin is checked at the host.
- Consent and connection management run on `https://auth.sneat.co/mcp`.
  Google account selection is explicit. Every Space starts unselected.
  Family and Personal appear first. One connected Family Space is the
  default for chat. Explicit requests take priority. Multiple or missing
  Family Spaces require clarification for an unqualified request.
  Tools still require the selected Space ID and enforce its permissions.
  Read includes notes. Write covers the existing list, calendar and asset tools.
  Each call intersects consent with current active membership. The product
  services enforce their own access checks.
- ChatGPT and Claude have fixed public client IDs and exact HTTPS callbacks.
  The authorization code lasts five minutes and uses S256 PKCE. Access lasts
  at most 15 minutes. Refresh requires offline_access and rotates both opaque proofs. A reused code with valid PKCE or replay of the previous refresh proof revokes the grant. After a lost exchange response, reconnect instead of retrying.
  With offline access, consent lasts up to 30 days. Without it, consent ends
  after 15 minutes. Revocation takes effect immediately in either case.
- The assistant supplies a new UUID for each intentional change. Retries reuse
  that UUID across instances and use the product's existing request receipts.
  Calendar drafts go back to chat for review before any write.

## Storage specification

On 2026-12-29 the owner approved the following layout with “Approve this layout for hosted MCP”.

One private document at `ext/auth/authMCPGrants/{randomConnectionID}` holds
one owner's connection. For example, ChatGPT for user-42 with Home write
access and Club read access, its approved callback, resource, scope, dates,
revocation state and proof hashes, including the code and previous refresh proof. A grant holds at most 100 Spaces. It
never stores raw credentials, event contents or chat history. There is no
shared growing record and no migration of existing data.

Consent inserts one document. An authenticated MCP request reads one grant
in addition to current membership and any product reads. Exchange, refresh
and disconnect each read and update one grant transactionally. The owner
query reads at most 50 grants per page in document order. Five records cost
five grant reads and 100 cost 100 across two pages. At 100,000 users cost
tracks active connections and requests. Expiry is enforced on access even
when a document remains stored. This release does not delete expired records.

## Checks

`go test -race ./mcpapp ./internal/mcpserver` runs the in-memory authorization,
transport and tool tests. With Playwright and Chromium available,
`node internal/mcpserver/testdata/calendar.cjs` exercises the sandboxed
calendar at phone and desktop widths using synthetic data.
