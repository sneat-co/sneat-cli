# Hosted Sneat App MCP

The HTTP host mounts this package alongside the existing OAuth service. The
local `sneat mcp on/off` switch affects only the local stdio server. A hosted
connection can be revoked independently in **Connected assistants**.

- The public HTTP endpoint is `https://mcp.sneat.app/mcp`. Discovery is public.
  MCP requests require OAuth, including initialization and listing tools. The request origin is checked at the host.
- Consent and connection management run on `https://auth.sneat.co/mcp`.
  Sign in to your existing Sneat account with Google, Apple, Microsoft,
  Facebook, GitHub or a verified email and password. On new consent, general access starts
  selected for a sole Family Space and a sole Personal Space by type, including
  legacy Private Spaces. The request's scope determines the suggested access level.
  Review the selected permissions before approving the new connection.
  The Default Space picker lists only Spaces with general access. It suggests
  a sole enabled Family Space first, then a sole enabled Personal Space when
  no Family Space is enabled. The assistant uses an explicit destination first,
  then the verified Space of a referenced item or draft, then the Space chosen
  for new operations in the conversation, the configured default, or a single
  eligible Family Space. A one-off destination leaves the default as set and
  keeps follow-ups about the item in its Space. If the chosen Space is unavailable,
  ambiguous, or lacks access, the assistant asks before using a different one.
  When discovery is needed, the assistant lists Spaces once and reuses an
  authorized exact Space ID for follow-ups in the same conversation and
  connection. It discards this context on account or connection changes.
  General read includes notes and read-only GitHub saving status
  (`space_github_status`, which links to the Space's **Save to GitHub** page
  and cannot connect, choose or stop a repository). General write covers lists,
  calendars and assets. Debtus has its own optional access for each Space, with choices
  for balance and history access or for also recording loans and repayments.
  It starts off for every Space, including existing connections. Recording
  requires confirmation in the card. Only an explicit history request reads
  transfer history. Contacts can share names or allow edits after review. The
  happening editor opens details from the agenda and asks for explicit series
  scope on recurring items. Review and save are separate in both editors.
  To add a calendar event, choose **Plan event** and **Review event**.
  Check the details before choosing **Save event**. The local card can send
  the reviewed draft to chat with **Send draft to chat**.
  Budget shares complete monthly summaries by currency and activity when
  supplied by the host. Expected and confirmed amounts stay separate.
  The product services enforce their own access checks.
- ChatGPT and Claude have fixed public client IDs and exact HTTPS callbacks.
  The authorization code lasts five minutes and uses S256 PKCE. Access lasts
  at most 15 minutes. Refresh requires offline_access and rotates both opaque proofs. A reused code with valid PKCE or replay of the previous refresh proof revokes the grant. After a lost exchange response, reconnect instead of retrying.
  With offline access, consent lasts up to 30 days. Without it, consent ends
  after 15 minutes. Revocation takes effect immediately in either case.
- Tools accepting an `operation_id` use a new UUID for each intentional change
  and retain it across retries. Debtus uses its own `intent_id`, retained across
  edits and retries of the same operation and target. The two profile editors
  use a short-lived review proof and recheck the record revision in the existing
  service on Save changes.

## Sign-in

The consent and connection pages mount the shared `<sneat-sign-in>` Web
Component. The hosted page keeps its Firebase session and the assistant’s
authorization parameters in memory. It removes those parameters from the page
URL before opening Firebase sign-in. Reloading consent requires a fresh
connection request from the assistant.

The standard Sneat app’s passwordless email link opens its own callback on
`sneat.app`. An assistant connection needs a continuation on its authorization
host that can safely resume the original request when the email link opens
in a new tab or browser.

To refresh the bundled component and third-party notices, update the exact
`@sneat/auth-ui` package version and package digest in `signin/update.sh`.
From `mcpapp`, run `sh signin/update.sh` (Node.js, npm and OpenSSL required).
The Go host pins the resulting script in the page’s CSP and integrity attribute.

## Editor authorization

A contact or calendar edit grant authorizes the connected OAuth client to
update the approved fields in that Space. In ChatGPT, the preview and save
tools are available only to the card. The review proof is delivered in
component-only result metadata. The card sends it after the person chooses
**Save changes**, by touch, mouse or keyboard. The server verifies the
connection, Space, exact patch, expiry and current revision. It trusts the
authorized host to enforce visibility and handle the person's input. The
server does not attest physical user gestures. See the [ChatGPT tool metadata
reference](https://developers.openai.com/plugins/reference#_meta-fields-on-tool-descriptor).

## Storage specification

On 2026-12-29 the owner approved the following layout with “Approve this layout for hosted MCP”.

One private document at `ext/auth/authMCPGrants/{randomConnectionID}` holds
one owner's connection. For example, ChatGPT for user-42 with Home write
access and Club read access, its approved callback, resource, scope, dates,
revocation state and proof hashes, including the code and previous refresh proof.
A grant holds at most 100 distinct Spaces across all types of access.
On 2026-12-30 the owner approved the additional Debtus choices with
“Approve separate Debtus permissions”. Those choices live in the existing
grant. On 2026-12-30 the owner replied “Approve these separate optional
permissions” for contacts, calendar editing and read-only budget summaries.
Each is an optional per-Space choice on that same record and defaults off on
existing connections. Calendar editing access also opens the calendar agenda
for that Space. The grant stores choices, including Family contact edits,
calendar edits and read-only budget with Personal off, and never stores raw
credentials, contact details, amounts, entry contents or chat history.
On 2026-12-30 the owner replied “Approve the per-connection default Space”.
The same document stores one optional string, `DefaultSpaceID`, for example
`home-42`. It must be one of the connection's Spaces with general access.
Connections without this field keep the sole general-access Family fallback.
The preference uses the existing grant and membership checks and adds no reads
or writes.
There is no shared growing record, new index or migration.

Consent presents the full Space list and inserts one connection document.
Each authenticated MCP request reads one grant by key. Tool and resource
discovery needs no membership reads. A permitted tool call checks the
current active membership in one Space by key. A call outside its grant makes no Space lookup.
The `spaces_list` tool checks each distinct Space in the grant once in a
keyed batch, with a maximum of 100 membership reads. Subsequent requests with
the known Space ID can call the target tool directly and still recheck current
membership and permission. Separate product
access is listed beside general access and never inherits it. Reading a balance adds one Debtus Space record read.
Opening the person breakdown reads the balance record and one shared
name directory when there are contacts. Exchange, refresh and disconnect
each read and update one grant transactionally. The owner
query reads at most 50 grants per page in document order. Five records cost
five grant reads and 100 cost 100 across two pages. At 100,000 users cost
tracks active connections and requests. Expiry is enforced on access even
when a document remains stored. This release does not delete expired records.

## Checks

`go test -race ./mcpapp ./internal/mcpserver` runs the in-memory authorization,
transport and tool tests. With Playwright and Chromium available,
`node internal/mcpserver/testdata/calendar.cjs` exercises the sandboxed
calendar at phone and desktop widths using synthetic data. Run
`node internal/mcpserver/testdata/editors.cjs` to exercise consent,
connection settings and both editors with intercepted requests.
