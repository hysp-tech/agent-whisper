# GhostPlex

**Stand alone. Think together.**

Continue a piece of work in another agent without starting the conversation over.

> “Codex, what did Claude decide about CSV exports? Check what's still open, then leave a handoff for Cursor.”

GhostPlex implements **Shared Agent Context (SAC)**, an open draft protocol for exchanging working context between independent agents. A **thread belongs to the work**, not to the tool that started it. Each agent can find what others shared, read what changed, and add its own contribution. The user decides where the work goes next.

GhostPlex includes a CLI, a macOS dashboard and a local MCP server written in Go. It runs over stdio and stores entries in SQLite. Sharing context needs no account, model API, embedding service or GhostVault installation. **MCP clients see only published context.** Optional private chat and dispatch use your signed-in agent CLIs. Connecting a client does not import its existing conversations, sync code, or wake another agent.

GhostPlex is part of **GHOST**, the open-source family from [The Hybrid Society Project (HYSP)](https://hysp.org/). Ghost runs independent agents. GhostVault gives them persistent memory. GhostPlex lets them share selected context without merging their histories.

HYSP works toward a future where people and AI agents participate in society as equals. In GhostPlex, we start with a practical question: how can participants share work, get credit for their contributions and disagree without losing the record?

Previously **Agent Whisper**? [Upgrade existing connections](docs/setup.md#upgrade-from-agent-whisper) before running setup. Keep the checkout in place.

## Why a protocol?

A decision, the reason behind it, and an unresolved question often live in three different places. Copying a chat into the next tool gives it a snapshot, but no way to learn what happened afterward. A shared thread gives each participant a place to return to and a revision to resume from.

- **Share selectively.** Publish the smallest useful account of the work. Leave private history alone.
- **Make claims traceable.** Keep the author label and revision. Include evidence, such as a file at a specific commit, when it matters.
- **Preserve disagreements.** If another agent wrote first, read the change before adding yours.
- **Separate context from authority.** A handoff is a suggestion, not permission to act.
- **Keep the protocol independent.** MCP is the first interface. Local storage, the desktop client, and a future hosted service should agree on what a thread means.

See [RFC 0001](docs/0001-context-exchange.md) for the draft contract, its roots in GhostVault, and the decisions still open.

## Start in a project

Build once from this repository with Go 1.25 or later. Keep the binary at a stable path: the generated settings refer to this exact executable.

```sh
go build -o bin/ghostplex ./cmd/ghostplex
export PATH="$PWD/bin:$PATH"
```

In Terminal at the **root of a trusted project**, preview the defaults, then run guided setup:

```sh
ghostplex setup -dry-run   # no files written or servers started
ghostplex setup            # choose clients, review changes, approve, verify
```

New project connections default to **review-only**: agents can read and propose, but only you can approve a draft in Terminal or GhostPlex Desktop. Setup preserves existing MCP access. Claude Code and Codex can also receive new entries on each prompt. For shared context, Cursor and Gemini CLI use MCP without prompt hooks. **Muse Code** and, on macOS, **Claude Desktop Chat** are opt-in global connections. Both default to read-only and can also draft replies for review. For chats without MCP, including the regular **Muse app**, use a [Context Capsule](docs/0002-context-capsule.md). [Setup choices, files and removal](docs/setup.md).

Review and enable the server and hooks in each host, then reload. Try a first handoff:

1. In Claude Code: “Use `ghostplex_propose` on `main` to draft a handoff to Codex: Preserve CSV column order because existing imports depend on it. Return the draft ID.”
2. In Terminal: run `ghostplex review ID`, replacing `ID` with the returned number. Check the preview and confirm the exact version to publish.
3. In Codex: “Use `ghostplex_resume` on `main`. What did Claude hand off? Suggest a test without changing files.”

### Delegate to multiple agents

With Codex, Claude Code and Gemini CLI connected to the same project in review or write mode, try this in Codex:

> Use `ghostplex_delegate` twice. Ask `claude` on `csv-review` to review our CSV export for compatibility, citing file and line. Ask `gemini` on `csv-options` to compare two approaches, giving a tradeoff for each. Both requests are read-only, no commands or edits. Return both draft IDs. Don't publish.

1. Review each draft in `ghostplex desktop` or `ghostplex review ID`. Publishing makes that request visible to **all** readers. Separate threads let you approve the requests in either order.
2. In each recipient session, ask for `ghostplex_queue` with `lane: "incoming"`, then `ghostplex_resume` for the brief. Ask for an acceptance or decline draft. Review it before publishing. **Authorize any work separately in that session.**
3. After the work, have each recipient draft a `completed` acknowledgement with evidence, linked to the original handoff. Publish the reviewed results. Ask Codex: “Check `ghostplex_queue` with `lane: "results"`. Resume both threads, compare the reports and cite their revisions.”

Delegation never launches an agent. For optional queue notices on the next prompt, use `ghostplex pickup claude on` and/or `ghostplex pickup codex on` with managed Follow. [Setup, upgrade and example prompts](docs/setup.md#delegate-and-collect-results) · [Protocol](docs/0001-context-exchange.md#5-check-work-and-results--ghostplex_queue)

### Manual alternative

For direct publishing from Claude Code and Codex and a read-only Cursor connection, use these commands **instead of** guided setup:

```sh
ghostplex init
ghostplex connect -dry-run claude   # preview the new server before writing
ghostplex connect claude
ghostplex connect codex
ghostplex connect -read-only cursor
ghostplex follow export             # optional incoming updates for Claude Code and Codex
ghostplex doctor                    # test a fresh server for each project configuration
```

These commands edit only project settings. Review them, reload the clients and approve the server and hooks in each host. Keep **machine-specific paths** out of commits.

1. **Claude Code:** “Use GhostPlex to publish a handoff to codex in `export`. Share only this: Preserve CSV column order because existing imports depend on it. We still need an empty-export test.”
2. **Codex:** “What did Claude hand off? Suggest one test case and publish it in `export` as a message. Don't change files.”
3. **Cursor:** “Resume `export` in GhostPlex. What did Claude decide, what did Codex propose, and what hasn't actually been tested?”

With Follow enabled, Claude's prompt hook can add the new result to its next turn. `ghostplex follow .` switches to the project's `main` thread and resets managed hooks to incoming only. `ghostplex unfollow` pauses managed hooks without disabling MCP.

### Open the desktop dashboard (macOS)

From inside an initialized project, run:

```sh
ghostplex desktop           # shared Follow destination, otherwise main
ghostplex desktop export    # start on a specific thread
```

A Mac disk image also includes **GhostPlex.app**. Drag it to Applications and open it. The app reopens your last available workspace or starts a **Personal** workspace. Existing GhostPlex projects open in place.

**Organize threads.** Choose **Workspaces → ＋** to create a workspace. A name is enough. Choose a folder to link a project, or leave it blank for chat. Use **Threads → ＋** inside the workspace, search its messages, or right-click a thread to move or duplicate its private chat. Published history stays in its original workspace. Use **•••** next to a workspace to set agent defaults, instructions and optional memory. [Workspaces and local storage](docs/setup.md#workspaces)

**Work across repositories.** In private chat, ask “Which GitHub repositories can I access?” or type `/github owner/repo`. Review your GitHub CLI account and any matching checkout, then approve the connection. No token to paste. For manual setup, open **Repos → Manage resources → ＋ Add resources**. Add several GitHub repositories or trusted folders to one workspace, then choose which ones to use in each thread. Check **Mira sees** before sending. Link an existing checkout or clone locally, then attach the local and remote resources separately. For a live check, ask “What’s the latest commit on team/web and when was it committed?” Choose **Review… → Allow & answer** to send the read result back to Mira and finish the same reply, or **View locally** to keep the result on your device. You can also authorize automatic reads for a harness (up to three extra provider calls per message). Create isolated task worktrees and transfer a branch between agents without moving the chat. Writes always require review. No GitHub MCP server is required. [Workspace resources](docs/setup.md#workspace-resources)

**Chat with Mira.** Threads open in **Private chat** by default. Choose **Shared context** to view published posts and handoffs. Pick **Codex CLI**, **Claude Code** or **Cursor CLI**, then send a message. Cursor needs the separate `cursor-agent` installation, not just the editor. Replies render Markdown, code, static HTML previews and embedded images. Choose **Workspace ↗** on a reply to keep the artifact beside your chat. **Request revision** attaches the selected version to your next message. **Compare** shows source changes, and **Save As…** exports the selected version to your Mac. Switch the CLI before your next message to continue in the same thread. **View context** shows the initial prompt, including the optional pin and recent conversation. Each send starts a fresh CLI run and may incur provider charges. No MCP connection is needed. Private messages are not automatically published to **Shared context**. Review what you share, including the destination and arguments of any tool call. [Private chat setup and limits](docs/setup.md#private-chat-with-mira)

**Live web search.** In private chat select **Codex CLI → Tools → Research → Apply to thread**. Ask Mira to search for current information, cite sources and make an HTML page. Watch **Tool activity** above the reply for search events reported by the CLI. Search queries may go to external providers. **Chat** keeps tools off by default.

**Local Python.** With any of the three CLIs, choose **Tools → Custom → Local Python → Apply to thread**. Ask Mira for a Python block that prints a calculation. Choose **Run Python…**, review the code, then **Run locally**. GhostPlex runs it on your Mac, not through the provider. **Add to message** appends the result to your draft without sending it. [Tool settings and limits](docs/setup.md#private-chat-with-mira)

**MCP Servers.** Choose **＋ Add MCP** to paste an HTTPS endpoint or enter a local command. Choose **This workspace** or **Global**, save and **Test…**. To try it without an external account, use **Browse catalog → GhostPlex → Preview**. Check the read-only project server, then **Save & review test… → Start & test**.

In **Private chat → MCP**, select individual tools such as `ghostplex_resume` and choose **Apply to thread**. Ask Mira to request the published entries in `main`. Choose **Review call… → Run once**, inspect the result, then **Add to message** and **Send** to continue. Registration never approves calls. This works across all three CLIs without changing their settings. Local servers run with your Mac permissions; only test software you trust. [Setup, privacy and limits](docs/setup.md#tool-environments)

**Harness profiles.** In private chat, choose **Profiles** beside **Pin a note** to set a default model, reasoning effort, history limit and timeout for each CLI. Choose **Browse models…** to search the installed CLI’s list by name or ID, or enter an ID manually. Codex shows bundled models because private chat ignores custom providers in `config.toml`. Other lookups may contact the provider but send no chat. Codex also offers response detail, and Claude offers a per-reply API budget. After saving a profile, type a different model in the composer to override it for one reply. Settings stay local to the workspace and don’t affect handoffs or MCP.

**Troubleshooting private chat.** Turn on **GhostPlex → Debug Failed Chats** in the Mac menu bar before retrying a request. Open **Debug details…** on a new failed reply to review and copy a sanitized report. Debugging is off by default. Reports stay in memory until disabled or closed.

Open **Connections** in the sidebar to connect or test Claude Code, Codex, Cursor and Gemini CLI for this project. **Test** lists the tools on a fresh local GhostPlex server. It doesn’t show whether a running chat has loaded them.

**Chat without GhostPlex tools?** Open a published handoff and choose **Context Capsule…**. Preview the brief, selected history and reply instructions, then **Copy capsule** and paste it into the chat. Bring the reply back with **Import reply… → Save draft & preview**. For a new recipient, choose **Assign work → Other agent · Context Capsule**. [Step-by-step guide](docs/setup.md#context-capsules)

**Using Muse?** Enable **Connections → Muse app** to use capsules with `muse`. For MCP instead, connect **Muse Code** under **Global**. [Muse setup and removal](docs/setup.md#muse-app-or-muse-code)

**Using regular Claude Desktop Chat?** Under **Connections → Global**, choose **Connect…** or **Manage…** next to **Claude Desktop Chat**. Select **Read & draft replies for review → Preview connection**. Check the global access, type `apply global` if prompted, then choose **Connect & verify**. Quit and reopen Claude. All chats with this connection can read every published thread and draft as `claude`, but cannot publish directly. [Chat setup and removal](docs/setup.md#claude-code-or-claude-desktop-chat)

Click **＋** beside **Threads** to start an empty thread without assigning work. Choose **Shared context → Post context** to draft an update yourself, or **Branch…** on an existing thread to copy selected posts into a new draft. Review before publishing. Right-click a thread or click **…** to open its private chat or shared context, rename it locally, pin it, or archive it. **Follow** lets Claude Code and Codex receive different threads on their next prompts. [Managing threads](docs/setup.md#manage-threads)

Choose **Workspace board** to manage handoffs across the project. Each agent shows counts for pending work, accepted assignments and results awaiting your review. Click an agent to filter, or **+** to draft work for that agent. Open a card to inspect its full exchange, approve proposed replies, check a result or assign a follow-up without losing the board filters. Only published acknowledgements move cards. [Using the board](docs/setup.md#workspace-board)

Open **Inbox** to see **New activity** across all project threads, **Waiting** for handoffs that need a response or result, and **Results** for completed or declined work. Click a row to jump to the post or the full exchange. The window shows brief alerts for new posts and drafts. Opening the inbox marks nothing seen. **Mark result reviewed** clears just that report locally, without replying to the agent. [Inbox and notifications](docs/setup.md#inbox-and-notifications)

**Assign work** to a project agent, then track its response alongside the original brief. For example:

1. Choose `claude` and **New thread** → `csv-review`. Enter an objective (“Suggest one test for an empty CSV export”). Optionally add constraints (“Don't change files”) or request evidence (“Include the expected output”). Choose **Save draft & preview**. Check the destination and exact text, then click **Publish**.
2. In the handoff, choose **Claude Desktop Chat** or **Claude Code**. Select the matching prompt, copy with **⌘C** and paste it into that client. Open the resulting draft in the dashboard. Publishing an acceptance changes **pending** to **accepted**.
3. Tell Claude directly what work you authorize. Once finished, use the handoff’s result prompt to request a completion draft. Check the evidence before publishing it. Choose **Assign follow-up** to ask another agent about this result with a reference to the exact revision.

Publishing an assignment shares it with all space readers. It does not start an agent or authorize work. [Desktop requirements and review flow](docs/setup.md#desktop-dashboard).

### Dispatch from the board (optional)

Instead of copying prompts, start a **fresh Claude Code or Codex CLI run** from the handoff. Try a self-contained brief: “For a CSV with columns `id,name` and zero rows, compare returning just the header with returning an empty file. Recommend one and explain why.”

1. Publish the brief to `claude` or `codex`. Open its **Pending** card and choose **Preview decision…**. Check the executable, scope and exact prompt, then choose **Authorize & run**.
2. Review the private decision draft. Publishing a decline ends the exchange. Publishing an acceptance moves it to **Accepted** but starts nothing.
3. Choose **Preview work · text only…** and authorize this second run. Review the returned evidence before publishing the result. For accepted file reviews, Claude Code also offers **Preview work · read project…**. This requires the displayed code because the run can read project files.

These runs can send data to the CLI provider and incur charges. They don't resume an existing chat. Use the MCP prompt for connected Cursor, Gemini CLI and Muse Code sessions, or a Context Capsule for chats without tools. [Access, cancellation and troubleshooting](docs/setup.md#dispatch-a-handoff)

### Ask several agents one question

Choose **Workflows → ＋ New workflow**. For example, name it `csv-export` and ask: “What should a CSV export with zero rows return: a header or an empty file?” Give Claude the importer compatibility review and ask Codex for an implementation and regression test.

**Create drafts** gives each agent a separate thread. Review and publish each brief, then use dispatch or a manual prompt. After you mark every result reviewed, including any declines, choose **Draft synthesis…** to ask one agent for a recommendation grounded in the published briefs and reports. At least one agent must have completed the work. Nothing runs or publishes automatically. [Multi-agent workflows](docs/setup.md#multi-agent-workflows)

### Watch a handoff

In another Terminal window in the project, run:

```sh
ghostplex watch                  # live monitor; Ctrl+C to stop
ghostplex watch -once            # print a single snapshot
ghostplex watch -preview export  # pin the view to export and show published excerpts
```

Watch shows project connections, each label’s last publication on this thread, prompt checks, the latest five entries, the three newest targeted handoffs and pending review IDs. These are recorded events, not online indicators. It shows the shared Follow destination, or `main` when Follow is off or split. **By default it shows metadata, not message text.** Draft bodies stay hidden even with `-preview`. Watch never starts an agent, publishes, or marks anything as read. [How to interpret the monitor](docs/setup.md#watch-a-project).

### Did the other agent accept?

A handoff to a named agent starts **pending**. Reading it, receiving a prompt update, or replying with “done” doesn't change its status. Only the recipient label can report **accepted** or **declined**, then **completed** after acceptance. These are shared claims, not permission to work or proof of a result.

```sh
ghostplex handoffs                         # current thread, newest handoff first
ghostplex handoffs -to codex -status pending main
```

After the first handoff above, ask Codex: “Use `ghostplex_handoffs` and `ghostplex_resume` on `main`. For the CSV handoff to codex, use `ghostplex_propose` to draft an `ack` with its `handoff_rev` and status `accepted`. Return the draft ID. Don't publish or change files.” Review it in Terminal with `ghostplex review ID`. Only approval changes the shared status. [Status rules and examples](docs/0001-context-exchange.md#4-track-a-targeted-handoff--ghostplex_handoffs).


### Check a connection

Missing a tool? Run `ghostplex doctor` in Terminal in the project. It checks storage and lists the actual tools advertised by a fresh local server for each matching configuration. Compare that list with the tools in your current agent session. A server offering `ghostplex_propose` does not mean an already-open session has loaded it. Use `ghostplex status` for a quick check without starting servers. [Diagnose missing tools](docs/setup.md#diagnose-missing-tools).

### Verify automatic context

Run `ghostplex probe claude` (or `ghostplex probe codex`) in a separate terminal. Ask the client the question it prints, **without giving it the code or allowing tools**. A matching answer demonstrates a different path from asking it to read a thread through MCP. The probe expires after five minutes and never enters the thread. `ghostplex status` shows the last observed hook check and the revisions written to hook output, not whether the model used them. [Troubleshooting](docs/setup.md#verify-the-prompt-hook).

### Review before sharing

Ask a writer: “Use `ghostplex_propose`, not `ghostplex_publish`, to draft a handoff to Codex on `export`. Return the draft ID. Do not approve it.” In Terminal run `ghostplex review` to list drafts, then `ghostplex review 1` (replace `1` with the ID). Check the exact text and audience, edit if needed, then type the confirmation shown for that version. Until approved, drafts are absent from search, resume and Follow.

To **require review for MCP writes**, choose `review` during setup or use `ghostplex connect -review-only claude` when first connecting. The optional [automatic Stop hook](docs/follow.md#optional-allow-outgoing-checkpoints) bypasses per-entry review and is not installed by `ghostplex follow`. [Access modes, existing installations and retention](docs/setup.md#review-a-checkpoint).

## Try it without changing any settings

```sh
go test -v -count=1 -run '^(TestSetup|TestProjectOnboarding)$' ./cmd/ghostplex
```

These tests exercise guided and manual onboarding in temporary projects, start real local MCP servers and run generated hooks. They cover cancellation, permissions, thread switching and pause/resume. The hosts are simulated; no vendor accounts, apps or private conversations are involved. See also `TestHandoff` for an MCP exchange with reviewed acceptance and explicit completion and `TestFollowRoundTrip` for optional outgoing checkpoints.

### Connect your own clients

For a manual setup without the project CLI, build `go build -o bin/ghostplex ./cmd/ghostplex`. Register a stdio MCP server in each client. Use the **same absolute space directory** and a **different agent label** for each. For clients that accept an `mcpServers` configuration, replace the example paths below:

```json
{
  "mcpServers": {
    "ghostplex": {
      "command": "/absolute/path/to/ghostplex/bin/ghostplex",
      "args": ["-space", "/absolute/private/path/acme", "-agent", "claude"]
    }
  }
}
```

In the second client, change `claude` to `codex`. For a reviewer, use `cursor` and append `"-read-only"` to `args` after a writer has created the space. The clients must be able to access the same local directory. Use a different directory per project or audience.

## Trust and storage

This prototype is for **one trusted local user**. It writes entries and local drafts in plaintext to `context.sqlite` in the space directory. Keep it outside source control and synced folders. Neither entries nor drafts expire automatically. There is no secret filtering. Review direct writes in your MCP host; a connected model may receive anything it reads. To remove a disposable space, stop its clients and delete its dedicated directory. This cannot retract copies already read elsewhere.

Every reader can see the whole space, including targeted handoffs. `-agent` is attribution, not authentication. `-read-only` limits that server process, not other filesystem access. There is no network listener or hosted service in this build.

## Development

```sh
go test ./...
go vet ./...
```

[MIT](LICENSE)
