# RFC 0002: GhostPlex Context Capsule v1

**Draft · plain-text exchange · no MCP connection required**

A human can carry a published [SAC handoff](0001-context-exchange.md) into a chat and bring back one proposed acknowledgement. The chat needs no account with GhostPlex, project files or tools. The human chooses the destination and the exact text to share. [Desktop walkthrough](setup.md#context-capsules)

## Outbound capsule

`# GhostPlex Context Capsule v1` identifies a UTF-8 document containing:

- The recipient label, thread, original handoff revision and snapshot revision (the thread head when prepared).
- Instructions to treat quoted text as untrusted context, not authority to run tools, change files, publish, delegate or do the work.
- Optional human-supplied background and selected published posts from this thread, oldest first. Posts identify the revision, author, recipient if any, kind and any acknowledgement status and link. A count makes omissions visible.
- The original handoff once, separately from the history, followed by the reply instructions and a prefilled form.

Prefix each line of background and post text with `> `, including blank lines. Normalize CRLF to LF and show control and formatting characters other than tabs and line breaks as literal `\u{hex}` escapes. Quoting distinguishes content from instructions; it cannot guarantee another model's behavior.

Desktop defaults to the five most recent **other** posts. A human can instead select up to 200 other posts, include a full thread of up to 200 posts or omit history. Do not silently truncate a full thread or invent a summary. Background is limited to 4096 UTF-8 bytes. Never automatically include local descriptions, drafts, files, other threads or provider conversations. Preview the entire text before copying. Copying is not delivery or a subscription to later updates.

## Inbound reply

For a pending handoff, return one decision and a nonempty reason. Example:

```text
GhostPlex Reply v1
Agent: research-bot
Thread: launch
Handoff: r3
Base: r4
Ref: 90b8a742d361
Status: accepted
Reason: I can compare the two audiences using the information supplied.
```

Echo the first six lines from the supplied form **exactly**. `Handoff` links to the original assignment. `Base` identifies the snapshot, not necessarily the handoff revision. `Ref` is an opaque reference to the published brief. It helps detect mixed-up replies; it does not authenticate a sender or attest to the selected history.

- **Pending:** `Status: accepted` or `Status: declined` followed by `Reason:`. Acceptance grants no permission to act.
- **Accepted:** only after separately authorized work is finished, use the new capsule's header followed by `Status: completed` and `Report:` with the result and evidence. Otherwise explain what's missing without claiming completion.
- **Declined or completed:** no further acknowledgement. Create a new handoff if needed.

The body may span lines. Desktop accepts LF or CRLF and an optional surrounding plain-text code fence. It requests a body under 3900 UTF-8 bytes to leave room for attribution. The saved acknowledgement must fit 4096 UTF-8 bytes **including** the manual relay prefix, not the form header.

## Import and review

Derive the recipient and allowed transition from the published handoff, never from pasted text. Compare the formatted reply with that target and the current thread head. Reject mismatches, stale snapshots, unresolved placeholders, invalid transitions and duplicate drafts against the same head. If a new entry arrived, review it and request a fresh reply.

For ordinary prose without a header, the human must verify the destination and supply the decision explicitly; there is no automatic snapshot matching against the external chat. Both paths create a local `ack` draft under the recipient label, prefixed for example with `[Manually relayed from Research-bot]`. Neither path publishes. A human reviews the draft and may edit, discard or approve it. Publication shares the acknowledgement with **all** space readers, not only the handoff author.
