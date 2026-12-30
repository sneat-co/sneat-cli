# Sneat CLI

Use current `sneat` command help for available operations and flags. Run `sneat whoami` when the selected account is unverified or in doubt. If sign-in is needed, ask the user to run `sneat auth login` and sign in themselves.

On commands that accept `--space`, omit it to use the configured current Space or the CLI's Family fallback. When the intended Space ID is known, pass `--space <id>` to avoid rediscovery. `family` and `private` can resolve an explicit type, and `sneat space list` can resolve a named Space when its ID is unknown. Use an explicit flag for an override in this chat. `sneat space use <space>` changes the CLI's saved selection and requires an explicit request to change that setting.

## Read narrowly

Use the command for the specific record or question. For example, `sneat contact get --id <contactID>` reads a known contact. `sneat query --json '<query>'` answers what to buy or schedule, with optional contact, list or horizon filters. It reports at most one next occurrence per happening. For a complete date-range agenda, use a calendar operation if the selected interface exposes one or explain the limit. Answer with the relevant results and links. `sneat context` returns a broad Space snapshot. Read it only when the request needs that context, a narrower operation cannot supply it and the user authorized those reads.

## Use the Action Protocol for supported requests

1. For a new shopping, schedule or birthday action, use `sneat action new --utterance '<original text>' --json '<semantic payload>'`. Use `sneat action schema` for details about the action in use. See [semantic examples](examples.md) if you need a payload pattern. Preserve grouping of objects and contacts and send contact mentions as written. Include the user's time or recurrence only if stated. Let the validator resolve dates, contact mentions and defaults. Individual `text` fields can carry their own language in mixed requests.
2. Retain the returned `actionID` and its Space with the verified CLI account. Ask the relevant questions in `validation.questions` and surface warnings. Use `sneat action add <actionID> --json '<patch>'` only to continue the same pending intent or to make an explicit, supported amendment. Include the selected ID for ambiguous matches. After a successful “Add milk”, “Also add eggs” starts a fresh action for eggs alone using the same Space and list. Apply a duplicate override only after the user approves that specific duplicate and only if the validator provides the override.
3. Run `sneat action commit <actionID>` only when `validation.canCommit` is true and all required user approvals are in. An explicit request to empty a whole list can use `clear`. Identify the exact list, disclose how many items will be removed when known, and get confirmation before committing. Removing one item requires an operation for that item. Keep the same action ID if the operation's recovery instructions allow a repeat commit on the original verified CLI account. Use the commit result to report what changed.

Build JSON and pass it as an argument with proper quoting or an argument array. Treat user text as literal data instead of interpolating it into shell code.
