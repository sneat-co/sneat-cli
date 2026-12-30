# Sneat MCP

Use the Sneat tools and their input schemas exposed in this connection. The installed skill does not connect an account or add tools to the client. If the connection needs authorization or a capability grant, have the user authorize it through their assistant's connection UI. Confirm the intended Space before using the newly granted capability.

Use a trusted Space ID already resolved for the verified account in this connection when the tool accepts it. Call `spaces_list` if exposed and required to discover an ID or available capability for the intended Space. Reuse its results within the same connection and account. Apply `default_space_id` only when the request relies on the default. If `spaces_list` reports `default_space_unavailable` in that case, explain and ask which Space to use. An explicit authorized target or valid conversational choice can still be used. Check the target has the specific access the tool needs. Contacts access, when present, is separate from General access.

Fetch only the requested records or necessary inputs to a change. For example, use the exposed contact search tool for an exact name in the selected Space and show the matching contacts if the user needs to choose. If current tool metadata directs an edit through a card, open it and let the user review and perform the save. A card, preview or prepared change is not a saved record.

If the schema requires an `operation_id` for a new intentional change, use a unique value of the specified format. Preserve it together with the original payload for retries allowed by that tool. Check the operation-specific recovery instructions before repeating a call whose outcome is unknown. Never reuse an earlier operation ID for a different requested change.
