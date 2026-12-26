---
format: https://specscore.org/feature-specification
status: Amending
---

# Feature: Chat Messenger

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/sneat-cli/spec/features/chat-messenger?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/sneat-cli/spec/features/chat-messenger?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/sneat-cli/spec/features/chat-messenger?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/sneat-cli/spec/features/chat-messenger?op=request-change) |
**Status:** Amending
**Source Ideas:** —

## Summary

Platform-agnostic conversational contract for Sneat chat: the Processor seam, botkb inline-button vocabulary, URL-shaped callback data, and the slash commands that operate on the signed-in user's real data. Rendered by chat-tui today; reusable by a future web messenger.

## Contents

| Directory | Description |
|---|---|
| [_tests/](_tests/README.md) | Test scenarios for the chat messenger contract |

### _tests

Scenarios validating this Feature's requirements — the seam's button and callback-data vocabulary, error-return discipline, and slash-command behavior against real spaces. All are pending implementation.

## Problem

The CLI has two conversational surfaces, and neither is an interactive chat on real data.

`sneat convo` is batch in/out: `convo say` takes messages as command-line arguments, `convo replay` reads a script file. Both run against a sandbox — a mock LLM and a fake `space1`/`user1`, backed by an in-memory or OpenVaultDB store. It is a dev and agent tool, not a user-facing chat. `sneat ui` is interactive against real Firestore data, but it is a list navigator, not a conversation.

A user who wants to talk to Sneat from a terminal has nowhere to do it.

Two axes of change are expected, and either would tear apart a naively-built chat:

- **Where messages are processed.** Handling is expected to move server-side onto `bots-go-framework` eventually.
- **How messages are rendered.** The terminal UI is the first renderer; a web messenger may follow.

This Feature owns everything independent of both axes — what a message is, what a button is, what pressing one means, and what the commands do. Renderers (`chat-tui` today) and processors (in-process today, server-backed later) plug into it. Keeping this contract in its own Feature is what lets a second renderer reuse these requirements verbatim rather than extracting them from a terminal-specific spec.

## Behavior

### The processing seam

A renderer never handles messages itself. It holds an interface, so a server-backed implementation is additive rather than a rewrite.

#### REQ: processor-seam

A renderer MUST depend on a `Processor` interface exposing `SendText(ctx, text)` and `PressButton(ctx, data)`, each returning `([]Reply, error)`. A renderer MUST NOT reference any concrete implementation. The two methods mirror the framework's own split between `botinput.TextMessage`/`TextAction` and `botinput.CallbackQuery`/`CallbackAction`.

A `Reply` carries the bot's message text and an optional keyboard (see REQ: botkb-vocabulary). Both methods return `[]Reply` rather than a single `Reply` because a chat turn may produce more than one message: a confirmation flow — which Sneat's conversational runtime already models as a staged action a transport renders with Yes/Cancel inline buttons — is a reply plus a prompt. A renderer commits them in order. Every command specified here returns exactly one reply; the plural keeps a multi-message turn from becoming a seam-wide signature change later.

A `Reply` also carries an `Edit` flag (see REQ: card-edit). When a `PressButton` result is a single reply with `Edit` set, it replaces the message the pressed button belonged to — the same message, re-rendered — rather than appending a new one. This is how a card navigates in place, the way a Telegram inline menu edits its own message on a callback.

#### REQ: errors-are-returned-not-formatted

A `Processor` MUST return failures as an `error` and MUST NOT format user-facing error text. Presentation belongs to the renderer, the only layer that knows how errors should look on its surface.

### Button and callback vocabulary

Buttons are modeled on Telegram's, using the framework's own types rather than local equivalents.

#### REQ: botkb-vocabulary

A `Reply` MUST carry its buttons as a `botkb.Keyboard` from `bots-go-core`, not a locally-defined button type. Keyboards are built as rows of buttons (`[][]botkb.Button`), matching Telegram's `inline_keyboard` shape. `bots-go-core` is a zero-dependency module, so this costs nothing today and makes a future `botmsg.MessageFromBot` translation a field copy rather than a mapping layer.

#### REQ: button-kinds

A keyboard MAY mix three kinds of button, each a distinct `botkb` type, and pressing each does a different thing:

- a **callback** button (`botkb.DataButton`) carries callback data and, when pressed, runs the processor's `PressButton` — which either re-renders the card in place (REQ: card-edit) or appends a reply;
- a **send** button (`botkb.TextButton`) carries text and, when pressed, sends that text as if the user had typed it — a shortcut that produces an ordinary turn;
- a **URL** button (`botkb.UrlButton`) carries a URL and, when pressed, opens it in the user's browser and produces no chat turn.

The processor's job is to build keyboards of the right kinds; carrying out a press is the renderer's (chat-tui#req:button-kinds). Modelling all three on Telegram's own button types keeps a future server-side transport a field copy rather than a translation.

#### REQ: callback-data-url

Inline-button callback data MUST be URL-shaped — `<command>?<arg>=<value>` — where the URL path is the command code and the query string carries arguments. This matches `bots-fw`'s router, which parses callback data with `url.Parse` and dispatches on `URL.Path`.

#### REQ: unrecognized-callback-data

Callback data that does not parse, names an unknown path, or omits a required argument MUST produce a reply saying the action could not be handled, or an error — never a silent no-op or a crash. This is the press-side counterpart of REQ: slash-command-routing's rule for unknown typed commands.

A renderer that makes committed buttons inert cannot easily produce such a press, but that is a property of one renderer rather than of this contract: a web renderer could re-press a button from earlier in the transcript, and a server-backed processor may not recognize data a previous version emitted. The contract must hold without assuming a particular renderer's discipline.

### Conversation commands

Slash commands only. Free text is explicitly deferred, not silently routed.

#### REQ: slash-command-routing

Text beginning with `/` MUST route by its first word to a command handler. An unrecognized command MUST produce a reply naming the unknown command and pointing at `/help`, never a silent no-op or a crash.

#### REQ: spaces-command

`/spaces` MUST list the signed-in user's real spaces, rendering one inline button per space, one button per row. Each button's callback data MUST be `space?id=<spaceID>`.

Each button's label MUST be the space's title. When the title is empty the label MUST fall back to the space's **type**, first letter capitalized, followed by the space ID in parentheses — `Family (vaoyj)`, `Private (ao58m)`. Only when both title and type are empty is the label the bare ID.

The empty title is the common case rather than an edge: Sneat creates a user's built-in spaces without one, so a real signed-in user's buttons are all fallbacks. A bare ID (`ao58m`) tells that user nothing. The ID stays in the fallback rather than being dropped because built-in spaces share a type — two `family` spaces would otherwise render identically, and the button's whole job is to distinguish them.

Buttons MUST be ordered so that the space a user reaches for most often sits **last**:

1. every other space, alphabetically by label;
2. the `private` space;
3. the `family` space, last of all.

Space ID breaks any remaining tie, so the order is total and two spaces sharing a label cannot swap between invocations.

Ordering *at all* is load-bearing rather than cosmetic: the source is a Go map (`SpacesReader.ListSpaces` returns `map[string]any`), whose iteration order Go randomizes, so an unordered implementation would reshuffle the user's buttons on every invocation.

The *particular* order is a cost argument. `private` and `family` are the two spaces Sneat creates for every user, so they are the two every user has and the ones a bare alphabetical sort would scatter among custom spaces. `family` is the one most opened, so it earns the cheapest seat — and the cheapest seat is the end of the list, because a renderer's entry point sits after it ([chat-tui#req:focus-and-keys](../chat-tui/README.md#req-focus-and-keys) enters the block at its last row).

That last clause couples this Feature's ordering to a renderer's key model, which is a deliberate exception to its platform-agnosticism and is recorded rather than hidden. The contract fixes the **order**; it does not claim the last position is nearest for every renderer. A web renderer entering the list from the top would want this order reversed, and it should reverse the presentation rather than reorder the data — the ranking of *importance* is what this Feature knows, and that ranking is the same either way.

When the user has no spaces, the reply MUST say so and MUST carry no keyboard — not an empty one. A renderer branches on keyboard presence to decide whether a reply is focusable, so an empty-but-present keyboard would leave it with a focus block containing nothing to focus.

#### REQ: help-command

`/help` MUST list the available commands. It draws from the same registry every other part of the system does, so a command cannot exist without `/help` naming it (see REQ: command-registry).

#### REQ: command-registry

The processor MUST expose its commands as a registry: an ordered list, each entry carrying the command's name, a one-line summary, and — for a command that takes an argument — a short hint naming it (`[space]` for `/contacts`). `/help` renders it, and a renderer's command palette (chat-tui) renders it too; neither hard-codes the list. The order is the order commands were registered, which is the order both surfaces present them.

#### REQ: space-command

`/space` MUST report the session's active space — the one a bare `/contacts` acts on — or state that none is selected yet. It is how the active space, which is otherwise only ever named once at the moment it is picked, stays inspectable.

#### REQ: whoami-command

`/who-am-i` MUST report the signed-in user's identity — at least their email — so a user sharing a screen or juggling accounts can confirm who they are acting as without leaving the chat.

#### REQ: version-command

`/version` MUST report the CLI build version, so it is at hand for a bug report without quitting the session.

#### REQ: contacts-command

`/contacts` MUST list the contacts of a space, each contact one line, by its display name.

Which space it acts on is resolved from its optional argument, in this order:

1. no argument — the session's active space; if none is selected, a reply saying so and pointing at `/spaces`;
2. an argument matching a space ID the user has — that space;
3. an argument matching a space **type** (`family`, `private` or its stored name `personal`, …) that exactly one of the user's spaces has — that space, so `/contacts family` finds the family space without its ID;
4. anything else, an archived space included — a reply saying there is no such space or it is archived, naming what was asked for; a type matching more than one space is named as ambiguous rather than guessed.

A type resolving to zero or several spaces is answered, never guessed: picking one would act on data the user did not name.

#### REQ: free-text-deferred

**Superseded for `sneat chat`'s interactive session** by `chat-ai`'s pipeline (`internal/chatapp`/`internal/aichat`), which runs free text through the deterministic rules → decision chain → resolver → main-LLM pipeline instead of this reply — see `chat-ai#req:chain-first-decides`. This Processor-level requirement still governs any OTHER surface built on this seam (a future web messenger, or a server-backed Processor) that has not been wired to the aichat pipeline: for those, text not beginning with `/` MUST return a reply stating that free-text chat is not yet available and naming the working commands, and MUST NOT be routed to `convoruntime` (wired only to the sandbox -- mock LLM, fake space and user -- so routing real-data chat into it would mix sandbox-only action execution with real space listings in one transcript).

#### REQ: card-edit

A `Reply` with its `Edit` flag set, returned from a press, replaces the message the pressed button belonged to instead of appending a new one. This is the primitive behind a card: pressing a button re-renders the same message with new text and new buttons, so a space's detail and its contacts occupy one message the user navigates rather than a growing stack of them. The processor's part is to set `Edit` on the replies that are card re-renders (this seam MUST keep doing so regardless of what a given renderer does with the flag).

`chat-tui` (deprecated) carried this out in place (`chat-tui#req:card-edit-in-place`). Its replacement, `chat-ai`'s `internal/chatapp` renderer over `strongo/aichat`'s `tui/chatshell`, does **not** yet honour `Edit`: `strongo/aichat/tui/chatshell` has no in-place transcript-entry replacement API this MVP round, so `chatapp.appendReplies` always APPENDS the re-rendered card as a new transcript entry instead of replacing the pressed message. This is a known, documented MVP limitation (see `chat-ai#req:card-edit-appends-not-replaces`) — a space→contacts→back navigation still works, it just grows the transcript by one entry per hop rather than staying a single message.

#### REQ: active-space-selection

Pressing a `space` button MUST set the session's active space to the `id` argument and MUST return the **space card** as an `Edit` reply — the pressed message re-rendered to show that space and the actions on it. Returning no reply is not permitted: a renderer would have nothing to show. The active space is session state that later space-scoped commands read.

The space card MUST offer, as buttons: **Contacts** — a callback that re-renders the card as the contacts card (REQ: contacts-card); **← Spaces** — a callback (`spaces`) that re-renders the card back to the spaces list; and a **URL** button that opens the space in the Sneat web app. Contacts and ← Spaces are how the card navigates without leaving the one message.

A press MUST resolve against the spaces the processor most recently listed — the set the pressed button was drawn from — and MUST NOT fetch afresh. A button can only be pressed if the list drew it, and it was drawn from a listing the processor already held; re-fetching to name the space repeats work just done and makes selection wait on the network, when a user expects it immediate.

When the `id` names no space in that listing — a callback for a button this session never drew — the processor MUST NOT change the active space and MUST return an error. This is distinct from REQ: unrecognized-callback-data, whose triggers are structural.

#### REQ: contacts-card

Pressing a space card's **Contacts** button MUST return the **contacts card** as an `Edit` reply: the same message re-rendered to list that space's contacts by name, with a single **← Back** callback button that re-renders the card back to the space card. This is the second level of the same one-message navigation; leaving it is a press, not a scroll.

Pressing a space card's **← Spaces** button MUST return the spaces list as an `Edit` reply — the same content `/spaces` produces, but re-rendering the current card rather than appending, so the user is back where they started in the one message they have been navigating.

## Acceptance Criteria

### AC: processing-is-swappable

**Requirements:** chat-messenger#req:processor-seam, chat-messenger#req:errors-are-returned-not-formatted, chat-messenger#req:botkb-vocabulary, chat-messenger#req:button-kinds, chat-messenger#req:callback-data-url, chat-messenger#req:card-edit

A renderer is decoupled from where messages are processed. Replacing the in-process implementation with a server-backed one requires no renderer change, because both speak the same framework-compatible vocabulary for buttons and callback data, and both hand failures back rather than rendering them. This is the property that makes the deferred messenger adapter additive rather than a rewrite.

### AC: conversation-input-is-handled-honestly

**Requirements:** chat-messenger#req:slash-command-routing, chat-messenger#req:spaces-command, chat-messenger#req:command-registry, chat-messenger#req:space-command, chat-messenger#req:whoami-command, chat-messenger#req:version-command, chat-messenger#req:contacts-command, chat-messenger#req:help-command, chat-messenger#req:active-space-selection, chat-messenger#req:contacts-card, chat-messenger#req:free-text-deferred, chat-messenger#req:unrecognized-callback-data

Every input a user can produce — typed or pressed — receives an honest answer. Supported commands act on the signed-in user's actual spaces, contacts, and identity rather than sandbox fixtures; present results as pressable inline buttons in a stable order where buttons apply; and carry selections into session state. A command that acts on a space resolves which one from its argument or the active space, and answers plainly when the argument names no space or an ambiguous one. Unsupported input — an unknown command, an unhandleable press, or free text whose capability does not exist yet — is answered and never reaches the sandbox-only conversational runtime. A user is never shown a reply that appears to act on real data while actually acting on fixtures, and never left unsure whether their input registered.

## Out of Scope

Deferred to follow-on Features, in dependency order:

- **Upstream `bots-fw` changes.** `botsfwconst.Platform` is a closed enum, so a new platform needs a constant merged upstream. `CreateWebhookContextArgs.HttpRequest` would need to become optional (it already carries an upstream `// TODO: Can we get rid of it?`), or a non-HTTP driver entry point added.
- **`bots-api-sneat-messenger`** — platform message types, following `bots-api-telegram`, which depends only on `bots-go-core`.
- **`bots-fw-sneat-messenger`** — the framework adapter. Must implement `BotPlatform`, `WebhookHandler` (6 methods), `WebhookResponder` (2 methods, where most of the work is), `WebhookContext` (5 methods atop `WebhookContextBase`), `BotRecordsFieldsSetter`, `botinput.Entry`, plus one `botinput.*` wrapper per supported message type. Realistically 800–1200 LOC minimum; `bots-fw-telegram` is ~2900.
- **The remote `Processor` implementation.**
- **A web renderer.** Would depend on this Feature and reuse its requirements unchanged.
- **Free-text chat**, pending a real-data pathway for `convoruntime`.

Telegram feature parity is the direction of travel, approached incrementally — simple messages and inline buttons first.

## Open Questions

None at this time.

---
*This document follows the https://specscore.org/feature-specification*
