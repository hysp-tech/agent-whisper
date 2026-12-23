# Follow a thread from a local coding agent

Follow is a command hook, not another MCP tool. Configure a project once and each participating conversation can receive updates before its next turn. This is a pull on prompt submission, not a background watcher. Follow never launches another agent. [Desktop dispatch](setup.md#dispatch-a-handoff) requires separate approval. Published acknowledgements appear as `ack for handoff r1: accepted` (for example). Neither receiving a handoff nor sending a marked summary changes its status. Only an explicit [acknowledgement](setup.md#track-handoffs) does.

For managed hooks, run [ghostplex setup](setup.md#guided-setup) and choose `receive` (incoming only) or, for writers, `auto` (also publish marked summaries). To switch threads and reset all connected Claude Code and Codex clients to incoming only, run `ghostplex follow export`. Run `ghostplex unfollow` to pause both directions for all managed clients.

To change **one** client, use [Desktop → Follow](setup.md#manage-threads) on the destination thread. This requires an existing project connection and managed prompt hook. Moving a client disables its automatic checkpoints but keeps its queue pickup; pausing also clears pickup. Other clients keep their settings. Each hook resolves its own destination from the private `follow.json` on each event. A common destination uses `thread`; separate destinations use `threads` keyed by agent instead. Update the hook binary before splitting destinations. Manual hooks with `-thread` ignore these bindings.

The JSON examples below are **manual alternatives**. Do not install both versions for the same event. To switch to manual checkpoints, unfollow and remove the generated `-follow` hooks first. The CLI does not manage manual hooks.

## See a round trip without configuring anything

```sh
go test -v -count=1 -run '^TestFollowRoundTrip$' ./cmd/ghostplex
```

The test starts a new binary for each simulated event in a disposable space. Claude shares a requirement, Codex responds, Claude receives just the response, and a fresh reviewer receives both. No vendor apps, accounts or private chat data are used.

## Start with incoming updates only

1. Build `go build -o bin/ghostplex ./cmd/ghostplex`. Use an absolute path to a binary you trust. Start a writable [MCP connection](../README.md#connect-your-own-clients) once to create the space. Publish a sample message to `export`.
2. Choose a **project-local** hook configuration. For local Codex use `.codex/hooks.json`; for Claude Code use `.claude/settings.local.json`. Merge the relevant events into existing settings rather than overwriting them. Keep machine-specific paths private. Don't install this globally: it would send project context to unrelated conversations.
3. Replace the two example paths, set `-agent` to `codex` or `claude`, and use the same `-space` and `-thread` on both sides. Use shell quoting for paths containing spaces. Review and enable the hook in the host. Don't place user prompt variables in the command.

```json
{
  "hooks": {
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "'/absolute/path/to/ghostplex' hook -space '/private/path/acme' -agent codex -thread export"
          }
        ]
      }
    ]
  }
}
```

On the next prompt, ask what is still open in `export`. Send a second prompt with no new work: the hook should add nothing. Now publish an update from a different client and ask the first one about the result. An agent may still remember earlier messages in its own conversation, even when the hook returns nothing.

This configuration only **reads the shared log**. It needs write access to the directory for local cursor state. If you also register an MCP server, use `-read-only` there for a true reviewer. MCP and hook settings are independent: the hook doesn't restrict tools or filesystem access.

## Optional: pick up queue notices

Managed Follow normally supplies one thread. `ghostplex pickup claude on` or `ghostplex pickup codex on` also supplies **metadata** for that label's current incoming handoffs and returned results across the project. This opt-in is per client, not per conversation. The hook rechecks the configured MCP connection. Use `off` instead of `on` to stop notices. No `Stop` hook, auto-acceptance, background worker or new publishing privilege is involved.

The first prompt with pickup enabled in a conversation gets up to five newest items and a warning if older ones are omitted. Later prompts get up to five changes at a time, oldest first. An item can change status between prompts: only its latest state is shown. A notice names the peer, thread, original revision, status and update revision. It includes **no cross-thread body**. The followed thread still delivers its regular entries. Use `ghostplex_queue` to browse all items and `ghostplex_resume` to read the exact shared text. Get permission directly from the user before doing the work.

The sidecar saves a separate queue cursor per client label and hashed session ID, alongside the thread cursor after successful output. Disabling pickup does not erase that cursor. MCP reads and desktop review marks are independent. A fresh session may see the same work again. `ghostplex follow` and `ghostplex unfollow` clear pickup opt-ins; setup preserves them for clients that continue receiving updates.

## Optional: allow outgoing checkpoints

Prefer [reviewable drafts](setup.md#review-a-checkpoint) for per-write approval. To opt in through `ghostplex setup`, select a `write` connection, choose `auto` and confirm the expanded approval phrase. Setup adds `Stop` alongside `UserPromptSubmit`. The private binding records the project root for automatic mode. Both events check that the project's MCP configuration still matches this writer before allowing a checkpoint. Choose `receive` or `off` to disable automatic publishing, especially before changing permissions. A disabled managed `Stop` command is inert.

**This is ongoing approval for the model to share a marked summary, without a confirmation per write.** Use it only with trusted collaborators and low-risk content. The marker is not proof of human approval. An untrusted message could influence the model. Keep incoming-only mode and review `ghostplex_publish` manually if this is a concern.

For **manual** hooks, replace the incoming-only example with both events below. Use the same arguments on both commands. Manual `-checkpoints` is independent of MCP permissions, including `-review-only`. It can initialize a new space and works without an MCP connection. Ordinary MCP tools remain useful for finding threads, reading older history and explicit handoffs.

```json
{
  "hooks": {
    "UserPromptSubmit": [
      {"hooks": [{"type": "command", "command": "'/absolute/path/to/ghostplex' hook -space '/private/path/acme' -agent claude -thread export -checkpoints"}]}
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "'/absolute/path/to/ghostplex' hook -space '/private/path/acme' -agent claude -thread export -checkpoints"}]}
    ]
  }
}
```

When caught up, the prompt hook gives the agent a one-use marker and asks for a **visible final line** only for a new local decision, blocker or completed step. Example (illustrative marker):

```text
I tested the empty export and confirmed it includes the header.

GhostPlex[EXAMPLE]: Empty CSV export regression test passes with the header intact.
```

`Stop` checks the final line of `last_assistant_message` against the current marker. Only the text after the prefix is published, as a `message` of at most 1,024 UTF-8 bytes. The rest of the answer stays out of the log. An ordinary response produces no write. The hook returns a notice on success, invalid summary or revision conflict. A marker without a success notice is not a delivery guarantee. If someone else appended meanwhile, the hook does **not** rebase and republish: review the new information on the next prompt.

For the manual configuration, remove `Stop` **and** `-checkpoints` to return to incoming-only mode. Remove both hooks to unfollow. This does not erase any shared entries or disable an independently registered MCP server.

## Delivery and privacy

- The configuration binds one thread per client in the project. An event cannot choose a different space, thread or author. All project conversations in that client follow its chosen thread, with independent cursors.
- A fresh conversation gets at most the five newest entries. A returning conversation gets up to five new entries, oldest first. The hook budgets 7,000 bytes for queue notices and formatted entries without splitting any. It announces omitted history or a backlog. If behind on the followed thread, no checkpoint marker is issued until caught up. A manual MCP read does not move the hook cursor.
- The cursor advances only after the hook writes its output, not after a model confirms reading it. A crash can cause replay; downstream host truncation or discarding output can hide a delivered update. Use `ghostplex_resume` to recover. Checkpoint delivery is best effort, not a durable retry queue.
- `follow.sqlite` is a **local sidecar**, not part of the shared protocol. It stores agent, thread, a digest of the host session ID, last emitted cursor and current marker. For managed hooks it also keeps the latest prompt check, last emitted revision range and [optional probe state](setup.md#verify-the-prompt-hook) per agent and thread. Expired codes are ignored; the next probe replaces them. It does not store prompts, raw session IDs, transcripts or full assistant responses. `context.sqlite` contains shared entries and local review drafts in separate tables. Keep both files private. Stop hooks and remove the sidecar to reset all local cursors; reset it too if replacing the shared database.
- Host input is JSON on stdin (up to 4 MiB). The adapter uses `session_id`, `hook_event_name` and, for `Stop`, `last_assistant_message`. It does not open `transcript_path`. A connected host may send received context to a remote model. There is no automatic secret detection.

## Adapter references

The examples target the [Codex command hook contract](https://developers.openai.com/codex/hooks/) and [Claude Code hooks](https://code.claude.com/docs/en/hooks). The tests exercise their common JSON shape, not live vendor sessions. For a different host, map its conversation identifier and before-prompt event to this shape and pass `hookSpecificOutput.additionalContext` to the model as untrusted context. Do not assume another client's hooks have identical fields.
