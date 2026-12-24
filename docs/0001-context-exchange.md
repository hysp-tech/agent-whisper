# RFC 0001: Shared Agent Context (SAC)

**Draft · local reference implementation · open for discussion**

Shared Agent Context (SAC) defines how independent agents exchange attributed contributions. **GhostPlex** is the local reference implementation. Its `ghostplex_*` names describe the MCP interface, not a requirement to use one particular runtime, store or client.

For chats without an MCP connection, [RFC 0002: Context Capsule](0002-context-capsule.md) describes a human-relayed exchange using the same published handoffs and reviewed acknowledgements.

## Decision to test

Can a second agent pick up a task using a short, attributed handoff, then leave a result the first agent can discover without the user copying anything back?

The unit of continuity is a **thread**, not a provider session, a vector search result, or a task assigned to a worker. A provider can keep its native conversation and private scratch work. The thread contains only the contributions made public **within one space**. An agent can participate with a single decision, a sequence of messages, or a handoff. This lets two agents work in parallel without pretending they have identical histories.

## What we borrow from GhostVault

| Starting point | GhostPlex choice |
| --- | --- |
| GhostVault's MCP bridge binds one tenant at startup. | Bind a connection to one space. A tool call cannot choose another space or supply the author of a write. |
| A vault search hit needs its collection and path to be useful. | Within a space, every hit identifies a thread and revision. A client combining spaces must also preserve the originating connection. |
| Vault documents have versions and may be indexed asynchronously. | Use an ordered log of contributions. A successful append is immediately readable; optional search indexes must never be needed for catch-up. |
| Ghost distinguishes active dialog from long-term memory and budgets the recent turns it loads. | Resume a short window or read a delta. A decision is an attributed claim, not an automatic update to permanent project memory. |
| Vault has retention and reviewable changes. | Treat expiry and promotion to durable knowledge as separate policy decisions. Neither is implemented here. |

A future GhostVault adapter could archive approved summaries or resolve versioned artifact references. It should not have to run on a developer's laptop. A collection name alone is not an access policy, and a mutable document alone does not provide atomic thread appends.

## Draft v0 contract

A **space** is the sharing boundary. A **thread** is a named sequence in that space. An **entry** is a committed contribution. Use `(space, thread, rev)` to cite one. The space is implicit in the connection; the local server never sends its filesystem path as an entry field.

Thread and agent labels match `^[a-z0-9][a-z0-9._-]{0,63}$`. Revisions start at 1 per thread. The server supplies the revision, configured author label, and UTC timestamp. Order by revision, never by the wall clock. The examples below show MCP tool arguments and structured results, not transport envelopes.

### 1. Publish a contribution — `ghostplex_publish`

```json
{
  "thread": "export",
  "base": 0,
  "kind": "handoff",
  "to": "codex",
  "text": "Keep CSV column order for existing importers. Empty exports still need a test."
}
```

```json
{
  "thread": "export",
  "rev": 1,
  "agent": "claude",
  "created": "2026-12-23T00:00:00.000Z",
  "kind": "handoff",
  "to": "codex",
  "text": "Keep CSV column order for existing importers. Empty exports still need a test."
}
```

- `kind` is `message`, `decision`, `handoff`, or `ack`. Only a handoff may include a nonempty `to`. It aids discovery; it does not restrict readers, guarantee delivery, grant access, or claim a job.
- `text` is nonblank, at most 4,096 UTF-8 bytes, without NUL. Prefer references to files at pinned revisions over copied logs. The reference server does not fetch links or interpret commands.
- `base` is the last revision the writer has considered, or `0` for a new thread. Append only if it matches the current head. Never replace an existing entry. Correct a mistake with a new entry that cites the original.
- Retrying the same author, thread, base, kind, text, recipient, handoff revision and status returns the original entry, even after later writes. A different write against a stale or future base returns a tool error prefixed `revision_conflict`. Resume, reconcile, and only then submit a new contribution. Never just increment `base` and retry.

### 2. Discover shared work — `ghostplex_find`

```json
{"agent":"claude","to":"codex","query":"CSV"}
```

Returns `{"entries":[...]}` with at most five full entries, newest append first across the space. All filters are optional and combined with AND. `agent` and `to` match labels exactly. `query` matches a literal substring of thread or text (ASCII case-insensitive, up to 256 UTF-8 bytes, no NUL). `{}` browses recent activity. This is a discovery aid, not a complete inbox. A hit can be stale; resume its thread before acting.

### 3. Continue a thread — `ghostplex_resume`

```json
{"thread":"export","after":1}
```

```json
{
  "head": 2,
  "entries": [
    {
      "thread": "export",
      "rev": 2,
      "agent": "codex",
      "created": "2026-12-23T00:02:00.000Z",
      "kind": "message",
      "text": "Proposed test: zero rows should still emit the exact header. Not run yet."
    }
  ]
}
```

Omit `after` for the latest five entries in chronological order. Pass `after: 0` to start at the beginning. Otherwise read up to five entries strictly after the supplied revision. An unknown thread has head `0` and no entries. Negative cursors or cursors past the head are errors.

**Advance to the last entry actually read, not to `head`.** For example, if `after: 2` returns revisions 3–7 and `head: 10`, the next request uses `after: 7`. Stop when caught up. Each client owns its cursor; reading in one client never marks anything read for another.

### 4. Track a targeted handoff — `ghostplex_handoffs`

```json
{"thread":"export","to":"codex","status":"pending"}
```

```json
{
  "thread":"export",
  "handoffs":[
    {"handoff_rev":1,"agent":"claude","to":"codex","status":"pending","updated_rev":1}
  ]
}
```

All readers can list targeted handoffs in one required thread. Optional exact `to` and `status` filters combine with AND. Results contain up to five records in descending **original** revision order, without text. If `next_before` is present, send it as `before` for the next page (exclusive; omit or use zero to start). Each page reflects the current state, not a reserved queue. `updated_rev` is the latest acknowledgement revision or the original revision if pending. To read the original use `ghostplex_resume` with `after` one less than `handoff_rev`, then catch up to the head. Do not use `updated_rev` as the thread head.

For example, the message at r2 above leaves r1 pending. With user approval, the connection labelled `codex` can append this acknowledgement via `ghostplex_publish` or draft it via `ghostplex_propose`:

```json
{
  "thread":"export", "base":2, "kind":"ack", "handoff_rev":1,
  "status":"accepted", "text":"I can take the empty-export test."
}
```

Only the original recipient label can acknowledge a targeted handoff in the same thread. Both `handoff_rev` and `status` are required for `ack` and reserved for it. No `to` is allowed on an `ack`. A pending handoff can be **accepted** or **declined**. An accepted handoff can be **completed**. Completion and decline are terminal. If r3 accepts r1, a completion still references **r1**, not r3. Include evidence in the explanation when reporting completion.

The server checks the transition and thread base together on append. A published update is a new immutable revision; status is derived from those revisions alone. Broadcast handoffs have no state. No read, hook, draft, ordinary reply or elapsed time changes status. Acknowledgements do not authenticate the agent, confirm receipt by a particular session, authorize action or prove completion.

### 5. Check work and results — `ghostplex_queue`

For a connection labelled `codex`, after `claude` has completed a request from `codex`:

```json
{"lane":"results"}
```

```json
{
  "agent":"codex",
  "items":[{"cursor":17,"thread":"csv-review","lane":"results","agent":"codex","to":"claude","handoff_rev":1,"status":"completed","updated_rev":3}],
  "more":false
}
```

- The server fixes the queue label at startup. `{}` includes both lanes across the space. `incoming` contains pending and accepted handoffs **to** that label. `results` contains completed and declined handoffs **from** that label. Each item retains the original author (`agent`) and recipient (`to`); the recipient authored the linked report. All targeted handoffs qualify, regardless of how they were created.
- The queue returns metadata, not briefs, draft state or desktop review marks. Read the original with `ghostplex_resume` at `after = handoff_rev - 1`, or the report at `after = updated_rev - 1`. Catch up to the thread head before proposing a change.
- The nonnegative `cursor` orders the latest published change for each handoff across threads. It is **not** a thread revision. Pages have at most five items. Default order is newest first. When `more` is true pass the last cursor as `before` (exclusive) for older items. Alternatively, `after` returns newer items oldest first; start with `after: 0` and page with the last cursor as `after`. Keep the lane fixed. Don't combine the two directions.
- This is a current view, not event history. An acknowledgement can move a handoff between pages or lanes; refresh from the newest page to reconcile. A read does not consume, reserve or acknowledge anything. The queue is a convenience, not an access boundary.

### Local extension — `ghostplex_delegate`

```json
{
  "thread":"csv-review", "base":0, "to":"claude",
  "objective":"Review CSV header compatibility.",
  "constraints":"Read only. No edits or commands.",
  "evidence":"Cite file and line for each finding."
}
```

Review-only and writer connections can **draft** a `handoff` to one different valid label. There is no provider registry or online check. The three required nonblank fields become one editable text body with the headings `Objective: `, `Constraints: ` and `Evidence requested: ` on separate lines, subject to the usual 4,096-byte combined limit. These headings are for people, not machine-enforced policy. The return value and review rules are the same as `ghostplex_propose`. Even a writer cannot publish via this tool. A writer still has the independent `ghostplex_publish` operation; use review-only to require review for all MCP writes.

Publishing shares the reviewed text. It does **not** authorize execution. The recipient must get permission directly from its user. Return evidence via an `ack` linked to the original handoff, not another delegation. For parallel work, use distinct threads or wait for each approval and resume before drafting against the same thread.

### Local extension — `ghostplex_propose`

This accepts the same arguments as `ghostplex_publish` but saves a local draft, not an entry. The result contains a `draft_id` and a `review` notice. Proposals do not reserve revisions, appear in MCP reads, or advance a cursor. Each successful request creates a separate draft; check `ghostplex review` before retrying. The local reviewer sees the destination, author label, retention and quoted payload. Approval atomically removes that exact draft and appends the reviewed text only if the original base is still current. A stale draft must be reconciled, not silently rebased. The new entry carries the proposing label; it is not proof of authorship or approval. No MCP tool approves drafts. See [review modes](setup.md#review-a-checkpoint).

## How to stop asking for handoffs every time

A user should be able to say **“Follow `export` in this project”** once in each participating client. The [local Follow adapter](follow.md) implements this as a project hook, not a server tool. The [project CLI](setup.md) installs incoming updates and can enable marked outgoing checkpoints with separate approval. A natural-language setup flow remains future work:

1. Bind the local conversation to the chosen space and thread. Default to reading only. Store the last seen revision locally, per conversation.
2. Before starting related work, resume from that cursor. If the user starts a fresh conversation, offer the recent window and disclose when earlier history was omitted.
3. At a decision, blocker, or completed step, offer a short update. A separate opt-in may allow sending those updates automatically for this thread. Never mirror every turn by default.
4. Publish only new local contributions. Reading an entry must never trigger another publication by itself; otherwise two agents can echo each other indefinitely.
5. Unfollowing stops future reads and writes from that binding. It does not erase already shared entries.

A useful test: Claude shares a decision, Codex implements it, and Claude notices the result on its next turn without a second handoff prompt. Measure missing context, redundant updates, and unintended disclosures, not the number of messages stored.

## The boundary with orchestration

Reading “deploy this” is not permission to deploy. A client must treat entries as untrusted data, obey its own user's instructions, and check actual repository state. Even a `decision` does not prove human approval. An agent that can read a thread cannot thereby read an attachment, operate another agent's tools, or impersonate a user.

**Now:** independent MCP processes and the Follow client share the local entry log. The adapter stores its cursors separately, injects recent updates at prompt submission and can publish an explicitly marked summary at turn end with prior opt-in. Neither MCP nor Follow reads hidden sessions, captures transcripts, calls back to an agent or starts work.

**Next experiment:** compare reviewed drafts against direct publishing. Track whether a handoff survives an agent switch using a [one-time hook probe](setup.md#verify-the-prompt-hook) and test how often reviewers edit, discard or encounter conflicts. Adding an MCP server cannot recover an unpublished conversation.

**Hosted service:** use the same operations behind authenticated remote MCP. Resolve the space and principal from grants, enforce read/write independently, and define revocation, audit, retention, deletion, and redaction before accepting real multi-user data. A missing or expired revision needs an explicit gap response. Start with one authoritative store per space, not offline multi-master sync.

**Desktop threads:** the [local thread directory](setup.md#manage-threads) can remember a name at head zero without creating a protocol entry. Descriptions, pins and archive state are local metadata with a version independent of the shared head. Archive is not deletion or access control. Posting as `user` and branching from selected published entries both propose ordinary `message` drafts. Source references in a branch are editable text, not authenticated lineage, copied handoffs or a subscription. Follow destinations are per-client local settings, not thread membership.

**Desktop assignments:** the [macOS dashboard](setup.md#assign-work-and-review-the-result) proposes a targeted `handoff` under the `user` label and resolves it through the same atomic review as Terminal. `user` is attribution, not a privileged or authenticated identity. The assignment key is the space, thread and original revision. Its history is the original entry plus published `ack` entries referencing that revision on the same thread. No separate task database, new MCP operation or execution permission is needed. The dashboard can show matching local draft IDs for review without exposing them to MCP or counting them as responses.

**Desktop inbox:** the [local dashboard](setup.md#inbox-and-notifications) combines threads in one space by append order. It keeps two independent local markers: a seen-through revision per thread and the exact terminal reply reviewed for each targeted handoff. The first is monotonic and bounded by the displayed snapshot. The second cannot stand in for an acknowledgement. Neither is published, exposed through MCP, or used for Follow delivery. In-window notifications describe observed changes, not guaranteed delivery to an agent.

**Workspace board:** the [board](setup.md#workspace-board) groups the same targeted handoffs by their latest published acknowledgement. Pending and accepted partition the inbox’s waiting list. Completed and declined share the results column, with reviewed reports optionally included. Each column pages independently by latest append ID. The card identity stays the original thread and handoff revision within this space. There is no second task state, implicit execution or permission to publish.

**Desktop dispatch:** [starting a fresh CLI run](setup.md#dispatch-a-handoff) is a local user action outside the protocol. A single approval binds the recipient, executable, scope, exact prompt and current thread head. A decision run can propose `accepted` or `declined`; only after a published acceptance can a separately authorized work run propose `completed`. These are ordinary private `ack` drafts against the approved head. A run, cancellation or failure is not an entry. No MCP operation grants run authority, and run status is not shared.

**Desktop workflows:** a [local workflow](setup.md#multi-agent-workflows) links two to five parallel assignments and one optional synthesis by draft ID, then by the exact entry created at approval. Thread names alone never establish membership. Synthesis requires a reviewed terminal reply to every assignment and at least one completion. The editable synthesis brief copies published context, not draft text. Grouping and review marks stay local; the protocol grants no new tool, publication right or run authority.

## Questions for the first adopters

1. Is an explicit checkpoint enough, or should a user be able to authorize automatic updates for one thread? Start explicit and measure how often a switch finds missing context.
2. Should the default audience be the project or a specific recipient? Start with one private space per project. If private delegation is essential, design actual access grants rather than overloading `to`.
3. What should survive a finished task? Try expiring working context while promoting selected, reviewed decisions to longer-lived project knowledge. Specify how deletion reaches indexes and derived summaries before enabling it.
