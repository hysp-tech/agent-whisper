# Set up a local project

The [quick start](../README.md#start-in-a-project) uses a single binary named `ghostplex`. Use the same executable throughout. Don't use `go run` to install integrations: that executable is temporary.

## Upgrade from Agent Whisper

GhostPlex 0.19 renames the executable, MCP server and tools. **Keep the project folder in place**: its physical path identifies the space, independent of the Git remote. Do not rename or copy live databases. New installations use `~/.ghostplex`. If only `~/.agent-whisper` exists, GhostPlex reuses it, including drafts, bindings, cursors and workflows. `GHOSTPLEX_HOME` takes precedence over `AGENT_WHISPER_HOME`; if both default folders exist, explicitly select the right one.

**Project connections:** In GhostPlex Desktop, open the original project and choose **Connections → This project → Doctor**. Check the proposed changes for Claude Code, Codex, Cursor and Gemini CLI. Expand **Review files and executable** to confirm the paths. Quit affected clients, then select **Fix all & verify**. Reopen the clients and approve the new server and hooks. Verification checks local tools, not running sessions.

Doctor upgrades matching Agent Whisper entries and hooks, and can restore a missing receive hook for an existing Follow binding. It preserves access and leaves global profiles, unconnected clients and items marked **Review** alone. Custom settings, another space, automatic publishing or queue pickup may require manual review. If a file changes after preview, run Doctor again.

**Claude Desktop Chat and Muse Code:** If you use GhostPlex Desktop, open the original project in the copy of GhostPlex you intend to keep. Quit the client, then choose **Connections → Upgrade… → Preview upgrade**. Check the executable and unchanged access before selecting **Upgrade & verify**. Reopen the client and review the new server. This option requires an exact managed Agent Whisper entry and a matching setup receipt. For a Terminal upgrade, follow the steps below.

1. Build or install `ghostplex` at its permanent path alongside the old binary. Leave the old binary in place for projects you haven't migrated. Back up your settings and quit the clients before applying changes.
2. In each trusted project, preview and then apply **per client**. Use `claude`, `codex`, `cursor` or `gemini`. For an existing global connection use `desktop` (Claude Desktop Chat) or `muse` (Muse Code) only from the project that originally granted it. Global migrations require a matching local setup receipt and never enable direct publishing.

```sh
ghostplex migrate codex          # preview only; check the binary, access and space
ghostplex migrate -apply codex   # rename this server and matching Follow hooks
```

3. Reopen the clients. Review the new `ghostplex` server and any hooks. Host approvals are **not** copied. Remove stale approvals for `whisper` in your client. Run `ghostplex doctor` after migrating all project clients. Test global connections in Desktop → Connections. Ask a new session to call `ghostplex_resume` on a familiar thread. Existing sessions may still list `whisper_*` until restarted.

The `migrate` command does not start a server or change access levels or Follow preferences. It refuses conflicting or customized settings. For manual setups, change the MCP key from `whisper` to `ghostplex`, update the executable path in the server and any hooks, and keep the original space, agent and flags. Use `ghostplex_*` in prompts. Do not set up a parallel writer.

## Guided setup

In Terminal at the project root, run `ghostplex setup -dry-run` to see default selections without writing files or starting servers. Run `ghostplex setup` to make your own choices. No separate `init` is needed. Setup reuses the nearest initialized project, or offers to initialize the current directory. Check the displayed path before approving.

1. **Choose clients.** Press Enter for the marked list or enter names such as `claude codex cursor gemini`. Detection checks executable paths and common macOS app locations, not sign-in or session status. You can choose an undetected client. Unselected connections are left alone, not disconnected.
2. **Choose MCP access for each new project client.** `review` (default) allows draft proposals; `read` only retrieves published entries; `write` also allows direct publication. Existing access is preserved, including existing writers. See the [tool table](#2-connect-clients) below.
3. **Choose updates for Claude Code and Codex.** `receive` adds context on prompt submission. `off` pauses this client's managed hooks, not MCP. `auto` also allows a writer to publish [marked summaries](follow.md#optional-allow-outgoing-checkpoints) without per-entry review. New connections default to `receive`; existing ones retain their current setting. Setup keeps each client’s current Follow destination. A newly enabled client defaults to the shared destination, or `main` if none is active.
4. **Review the plan.** Check the executable, project, space, permissions, hooks and file actions. Enter the exact phrase shown (`apply`, `apply auto`, `apply global` or `apply auto global`). Press Enter at confirmation to cancel, or type `q` at any prompt. Setup reads interactive answers from the terminal, not a pipe.
5. **Verify.** After approval, setup runs [Doctor](#diagnose-missing-tools) for the selected clients. Approve the integrations in the clients and reload them. Ask each agent to list its GhostPlex tools and resume the same thread. Verify prompt delivery separately with a [probe](#verify-the-prompt-hook).

Rerun setup to repair a missing managed hook. It refuses conflicting server entries and checks the previewed files again before applying. Files are replaced individually, not in one transaction: if a write or verification fails, inspect the report and rerun setup. Previously completed writes are not rolled back. Keep generated files out of Git.

### Claude Code or Claude Desktop Chat?

Use `claude` for project-local **Code** sessions, including local Code sessions in the desktop app. Regular **Chat** on macOS uses a separate global connection. No Claude Code project or CLI is needed for Chat.

**All chats with this connection can read every published thread in the space**, including unrelated chats. Only connect a space you are comfortable sharing with Claude. Chat does not receive prompt hooks, direct publishing, project files or permission to execute work.

1. Open Claude Desktop once to create its standard profile. In an initialized project, run `ghostplex desktop` and open **Connections** in the sidebar. Under **Global**, choose **Connect…** or **Manage…** beside **Claude Desktop Chat**.
2. Choose **Read only** (the initial default) or **Read & draft replies for review** to respond to handoffs. Click **Preview connection**, then check the project, access and file details. Type `apply global` for a new or expanded grant and choose **Connect & verify**. This tests a fresh local GhostPlex server, not a running chat.
3. Fully quit Claude with **⌘Q**, reopen it and start a new **Chat** with GhostPlex enabled. Try: “Call `ghostplex_resume` on `main` and tell me its latest revision. Don’t publish anything.”
4. In review mode, open a handoff addressed to `claude` in GhostPlex. Under **Request a response**, choose **Claude Desktop Chat**, not **Claude Code**. Select the prompt, copy it with **⌘C** and paste it into Chat. Review the returned draft in **Review queue**. Only publishing the acknowledgement changes the handoff’s status. Authorize any work separately.

**Terminal alternative:** run `ghostplex setup`, enter `desktop` alone to leave project integrations unchanged, then `read` or `review`. Check the plan and enter `apply global`. Chat is never preselected. The default dry run does not read the global profile.

| Chat access | Identity and tools |
| --- | --- |
| `read` | Keeps the original `desktop` label. `ghostplex_find`, `ghostplex_handoffs`, `ghostplex_queue` and `ghostplex_resume` only. To look for Claude’s handoffs, use `ghostplex_handoffs` with `to: "claude"`. |
| `review` | Shares the `claude` label and queue with Claude Code, including existing handoffs. Adds `ghostplex_propose` and `ghostplex_delegate` for private drafts. A `claude` label does not distinguish which app or chat wrote a draft. |

Setup merges `mcpServers.ghostplex` into `~/Library/Application Support/Claude/claude_desktop_config.json`. You can change modes using the same steps. Setup refuses to switch projects or replace an unrecognized server. It saves the profile path (not the settings) in `desktop-chat` inside the private space so this dashboard can recheck the connection. Standalone `status`, `watch` and `doctor` remain project-only.

**Disconnect:** remove only `mcpServers.ghostplex` in the Claude configuration, restart Claude and remove the `desktop-chat` file in the space shown by `ghostplex status` to stop dashboard checks. Removing only that local file does not disconnect Claude.

### Muse app or Muse Code?

Both use the `muse` recipient, but you enable them separately. Choose the **Muse app** to share a previewed Context Capsule by hand. Choose **Muse Code** for MCP access to the full published space.

**Muse app (manual, this project only)**

1. In `ghostplex desktop`, choose **Connections → Muse app → Enable**. This adds a recipient without granting access to any thread or changing Muse settings.
2. Open an existing handoff to `muse` or choose **Assign work**, select `muse`, review the brief and publish it.
3. Use **Context Capsule…** and [follow the copy and import steps](#context-capsules). The regular app needs no server. The separate **Connected session · MCP only** prompt is for Muse Code.

Choose **Disable** in Connections to stop manual replies. This does not disconnect Muse Code or remove prior entries.

**Muse Code (global MCP)**

1. Choose **Connections → Muse Code → Connect…**. Keep **Read only** (default) or select **Read & draft replies for review** for handoffs. **Muse Code sessions in any project can read every published thread in this space.** There is no direct publishing, Follow hook or CLI dispatch.
2. Choose **Preview connection**. Check the project, permissions and settings path. Type `apply global` for a new or expanded grant, then choose **Connect & verify**. Alternatively, run `ghostplex setup` in the project, enter `muse` alone, choose `read` or `review`, and approve the plan. Muse Code is never preselected.
3. Start a new Muse Code session. Check `/mcp` for `ghostplex`, then ask it to call `mcp__ghostplex__ghostplex_resume` on `main` and report the latest revision. In review mode, the handoff panel provides a Muse Code prompt that references the handoff without copying the brief. Review the returned draft before publishing.

Setup merges `mcp_servers.ghostplex` into `~/.config/muse/settings.json` (or `$XDG_CONFIG_HOME/muse/settings.json`). It creates a new file with `schema_version: 1` or checks that version in an existing file. It refuses to overwrite an unrelated GhostPlex entry. See [Muse Code configuration](https://dev.meta.ai/docs/muse-code/configuration) and [MCP extensions](https://dev.meta.ai/docs/muse-code/extending).

**Disconnect Muse Code:** remove only `mcp_servers.ghostplex` from that file and restart Muse Code. Remove `muse-code` in the private space shown by `ghostplex status` to stop dashboard checks. That local file records the profile path; deleting it alone does not revoke access.

## 1. Choose the project boundary

For manual setup, run `ghostplex init` at the root of the project, not in your home directory. It creates a private local SQLite space without adding files to the checkout. Running it again at the same path reuses the space and doesn't reset follow progress. Other commands look up the nearest initialized directory, so you can use them in subdirectories. Running `init` in a subdirectory creates a separate space.

`ghostplex status` prints the root, space directory, local MCP settings and active Follow bindings. For each configured hook it reports recorded activity, not the state of the running client. It does not call an agent, change cursors or print session IDs or shared messages.

By default the space is `~/.ghostplex/projects/<hash of physical project path>/`. Set `GHOSTPLEX_HOME` to an absolute private directory outside the checkout before `init` to use another location. Use the same environment for subsequent CLI commands. Installed clients get an absolute space path; they don't need the environment variable.

**Paths identify projects.** Two clones have separate spaces. Reusing a directory for unrelated work can reconnect to its old space. Moving or copying generated config does not retarget it: it still names the original space. Remove the old integrations before moving or reusing a project. Don't check in or share the generated paths.

## 2. Connect clients

| Command | Project MCP settings | Optional prompt hook |
| --- | --- | --- |
| `ghostplex connect claude` | `.mcp.json` | `.claude/settings.local.json` |
| `ghostplex connect codex` | `.codex/config.toml` | `.codex/hooks.json` |
| `ghostplex connect cursor` | `.cursor/mcp.json` | None |
| `ghostplex connect gemini` | `.gemini/settings.json` | None |

Put flags **before** the client name. `ghostplex connect -dry-run -read-only cursor` previews just the addition, not the rest of your settings. Remove `-dry-run` to apply. Everyone connected can read all published threads, not just the followed thread.

| MCP mode | `ghostplex_find`, `ghostplex_handoffs`, `ghostplex_queue`, `ghostplex_resume` | `ghostplex_propose`, `ghostplex_delegate` | `ghostplex_publish` |
| --- | --- | --- | --- |
| `write` (manual `connect` default) | Yes | Yes | Yes |
| `review` (setup default), `-review-only` | Yes | Yes | No |
| `read`, `-read-only` | Yes | No | No |

The installer merges unrelated settings and refuses a different existing `ghostplex` server, malformed settings or symlinked config paths. JSON must be strict, without comments or duplicate keys, and will be reformatted. Codex TOML gets a new table; comments are preserved. Repeating the same command is safe. To change the binary path or permissions, review and remove the old entry first. Don't edit the files concurrently with setup.

Review the result before trusting the project. Enable or approve the server in the host and reload as needed. Ask the agent to list its GhostPlex tools. If you upgraded an existing binary, restart the MCP server or client to discover new tools and updated arguments. To restrict an existing default writer, append `"-review-only"` to the `ghostplex` server's `args` array in the relevant MCP settings, then restart and check that `ghostplex_publish` is absent. Do not add the flag to a hook command.

## 3. Optionally follow a thread

```sh
ghostplex follow -dry-run export   # list affected hook files without writing
ghostplex follow export            # receive updates on the next prompt
ghostplex follow .                 # switch to main (also the default with no argument)
ghostplex unfollow                 # pause automatic updates for this project
```

`ghostplex follow` sets **all** recognized Claude Code and Codex connections to incoming only, even if previously set to `off` or `auto` in setup. It installs `UserPromptSubmit` hooks using POSIX shell quoting (macOS/Linux), not `Stop`. Review and enable them in the hosts. To enable automatic checkpoints on another thread, switch with `ghostplex follow THREAD`, then rerun setup and opt in again. `ghostplex unfollow` pauses all managed hooks. Inactive hook commands may stay installed; the private `follow.json` binding controls their behavior. The hook never copies a transcript. The client may send received entries to a remote model.

Each conversation keeps a separate cursor per thread. Switching back resumes where that session left off. A fresh session sees at most five recent entries. If no one has published yet, the hook adds nothing. [Delivery details and manual checkpoint setup](follow.md).

## Delegate and collect results

**Tool counts:** Expect seven tools for writers, six for review-only, four for read-only.

Try this in two project sessions with review or write access:

1. **Codex:** “Use `ghostplex_delegate` to ask `claude` on a new thread `csv-review` to review CSV headers. Constraints: no changes or commands. Evidence: cite file and line. Return the draft ID; don't publish.” Review the draft in `ghostplex desktop` or `ghostplex review ID`. Check the audience and exact text before approving. If the thread exists, resume it and reconcile the base first.
2. **Claude Code:** “Check `ghostplex_queue` for incoming work. Resume `csv-review` through the head. If pending, use `ghostplex_propose` for an accepted or declined `ack` with the original `handoff_rev` and a reason. Don't do the work yet.” Review and publish the response. A decline is already a result.
3. **If accepted**, authorize the review directly in Claude Code. When finished, ask it to resume through the head and propose a `completed` acknowledgement with evidence, using the **original handoff revision**, not the acceptance revision. Check and publish that draft.
4. **Codex:** “Use `ghostplex_queue` with `lane: "results"` and resume `csv-review` to summarize the report and its evidence. Don't change files.” The result remains discoverable even after you mark it reviewed on the desktop.

`ghostplex_delegate` only drafts, even for writers. It cannot launch agents, transfer code, or grant permission to execute. Use separate threads to draft several requests in parallel: approvals against the same base will conflict. Any valid recipient label is allowed, so check the spelling and the recipient's access. The author label routes results, not a particular chat window. [Queue fields and pagination](0001-context-exchange.md#5-check-work-and-results--ghostplex_queue).

### Optional next-prompt notices

With managed Follow already enabled, opt in separately for each client from Terminal:

```sh
ghostplex pickup claude on    # incoming work and results for Claude Code
ghostplex pickup codex on     # incoming work and results for Codex
ghostplex status
ghostplex pickup claude off   # example: disable just Claude's notices
```

Pickup adds cross-thread metadata, not message bodies, to the next prompt. Thread names and labels may reach a remote model. Nothing is accepted or run. It works with any MCP access mode; readers cannot draft responses. `ghostplex follow` resets pickup and automatic checkpoints. `ghostplex unfollow` clears all managed opt-ins. Setup preserves pickup unless you turn that client's updates off. Cursor, Gemini CLI and Muse Code can check `ghostplex_queue` manually. [Delivery and cursor details](follow.md#optional-pick-up-queue-notices).

## Desktop dashboard

On macOS, run `ghostplex desktop` in the project or a subdirectory. This opens **GhostPlex**, not Claude Desktop Chat. The window uses the system WebKit and assets built into the Go executable. It requires a cgo-enabled macOS build (Xcode Command Line Tools) and a recent WebKit with HTML dialog support. With cgo off or on other platforms use `ghostplex watch`, `ghostplex handoffs` and `ghostplex review` instead.

The Mac disk image also ships **GhostPlex.app**. Open that app to get the same dashboard. A bare launch reopens the last workspace when available, tries another registered workspace if needed, or starts **Personal**. The Dock icon is the dark Ghost theme mark. A light Simple icon master lives beside it in `packaging/`.

- **Connections:** choose **Manage** beside **Workspace agents** or open **Connections** in the sidebar. Agent icons identify the same recipients across the board, timeline, handoffs and reviews. [Claude Desktop Chat](#claude-code-or-claude-desktop-chat) and [Muse Code](#muse-app-or-muse-code) are global; the Muse app is manual; Claude Code, Codex, Cursor and Gemini CLI use project settings.
- **Threads:** starts on the shared Follow destination, or `main` when Follow is off or split. Choose a thread to view it, or launch with `ghostplex desktop export` (`.` for `main`). Browsing changes no bindings or cursors. The timeline shows full published text, newest first, 20 entries per page. Be aware of screen sharing.
- **Workspace agents:** project settings, each label’s latest post on the displayed thread and the latest recorded prompt check on its actual Follow thread. These are not live sessions or proof of receipt. After explicit setup the dashboard also verifies global entries against this space and binary. Neither global nor manual connections enable CLI dispatch or Follow.
- **Handoffs:** click a targeted handoff to see the original brief, responses and linked draft IDs. **Show in thread** jumps to the surrounding history. The sidebar pages through eight briefs at a time; the selected exchange stays open as new entries arrive. Status comes only from published acknowledgements, not drafts or reads.
- **Review queue:** all threads, metadata only until you open one draft. Check its source, audience, retention and any linked handoff. Edit the text if needed, choose **Preview**, read the exact quoted version and click **Publish**. Back lets you revise again with a new preview. Cancel or close to keep the original; **Discard** requires a second click. If another writer advances the thread, approval fails without rebasing. Reconcile and propose again.

The visible window refreshes every two seconds except while a dialog or thread menu is open. Polling is read-only. Saving thread settings, saving or opening a draft, or explicitly marking inbox items can upgrade a pre-0.7 database just like `ghostplex review`. The dashboard does not listen on a port. Only **Connect & verify** can edit client configuration files. Only **Send** in a private chat or **Authorize & run** on a handoff submits a prompt. **Browse models…** and **Refresh** in the model picker can run the selected CLI to list models. The desktop asks you to type a confirmation only for new or expanded global access and runs that can read project files. Terminal confirmations are unchanged.

### Workspaces

Each workspace has its own threads, inbox, board, review queue and private chats. Different workspaces can each have a `main` thread without sharing its messages.

1. Click **＋** beside **Workspaces**. Enter a name and optionally pick an icon, color or description. For an existing project, use **Choose folder…** and pick its exact root, not a subfolder. GhostPlex reuses the same local databases as `ghostplex desktop` in that directory. Leave the folder blank to start without a checkout.
2. Select a workspace to open it. Click its name again to collapse or expand the thread list. Finish or stop active runs before switching. Use **＋** beside **Threads** to start a topic. Search filters this workspace's threads by name, description, published text and saved private messages, including archived threads. It does not search pending drafts or contact a provider.
3. Use **•••** or right-click the workspace to rename it or edit its settings. To archive a workspace, switch to another one first and check **Archive workspace** in the old one's settings. To restore it, open **Archived workspaces**, select it and uncheck the box. Archiving hides the workspace; it does not remove data, stop Follow or revoke access.

**Moving conversations.** Right-click a thread and choose **Move private chat…** or **Duplicate private chat…**. Choose an unused thread ID. You can duplicate within the same workspace. A move transfers saved private turns, pins and artifact versions, then removes that chat from the source. The original `main` thread always remains. Published posts, handoffs, pending drafts, connections and tool grants do not transfer. The destination starts with tools off and uses its own instructions and profiles. Check **View context** before sending a new message there.

**Agent defaults & instructions.** Pick a starting CLI for new chats and a preferred handoff recipient. The latter is preselected only if connected and eligible. Set models in **Profiles** and tools in **MCP Servers**. Instructions (up to 4 KiB) accompany every private message in the workspace. They do not become posts or handoff instructions.

**Workspace memory.** Write notes in settings or choose **Save to memory…** on a reply, edit the excerpt and save. Notes (up to 8 KiB total) are available across threads in this workspace. Check **Include workspace memory in this reply** to include them in a single prompt. Inspect **View context** before sending. The checkbox resets after sending and when switching chats. Other threads' transcripts are never included automatically. Replies can refer to those notes and become part of that chat's subsequent history.

**On disk.** The private storage home is normally `~/.ghostplex`, or `~/.agent-whisper` for legacy installs. `GHOSTPLEX_HOME` overrides the location. Desktop keeps names, folder links, preferences, instructions and memory in `registry.sqlite` there. Workspaces without a linked folder get a private root under `workspace-roots/`. Each workspace uses `projects/<hash-of-physical-root>/context.sqlite` for shared context and drafts, and `conversations.sqlite` there for private chat. These local SQLite files are not encrypted. Renaming a workspace changes its label, not its folder or database path. Opening a project does not import conversations from other agent apps.

### Workspace resources

One workspace can hold multiple GitHub repositories, local Git checkouts and ordinary folders. These are separate from the workspace’s original folder, which still determines where its data lives. The workspace folder starts in the list but is not selected. A workspace without a folder can use GitHub too. This is a native Desktop integration; it does not require a GitHub MCP server or modify vendor CLI settings.

**Connect from private chat.** If you already use GitHub CLI (`gh`) on this Mac, you do not need to paste a token. If necessary, sign in first with `gh auth login` for github.com in Terminal.

1. Ask “Which GitHub repositories can I access?” or type `/github` and choose **Review GitHub… → List my repositories**. Select a name to check it. To go straight to one repository, enter `/github team/web` or “Can you access team/web?” and choose **Review GitHub… → Check with GitHub CLI**. The same review is available under **Repos → Use GitHub CLI…**.
2. Review the signed-in account, repository visibility, default branch, GhostPlex permission and any local match. The check reads metadata, not project files. It checks an existing link first, then trusted Git resources, exact-name folders beside the workspace or in `~/workspace`, and registered workspace roots. GhostPlex verifies the GitHub origin; it does not recursively scan your disk. The request, account list and paths stay out of the model prompt.
3. Choose **Approve & attach** (or **Approve connection** if already selected). The account applies to this repository across workspace threads. Existing branches, pins, permissions and checkout links are preserved. Changing accounts resets automatic reads for the remote. A new repository starts read-only. The next message includes selected resource metadata. Closing before approval leaves access unchanged.
4. To use a matching checkout, select the separate local checkbox before approving. If none was found, **Clone locally** after connecting downloads the saved branch into GhostPlex storage. Attach that checkout separately to share its metadata. Neither option grants automatic reads.

GhostPlex saves an account reference, not a copy of the CLI token. The CLI login must match the reviewed GitHub identity. If you switch accounts, switch back or review the repository again. **Disconnect everywhere** removes the GhostPlex reference, not the login in `gh`.

**Manual setup and thread selection.**

1. Open **Private chat → Repos → Manage resources**, or **••• → Manage resources & GitHub accounts…** on the active workspace.
2. Expand **＋ Add resources**. Paste one `owner/repository` or HTTPS GitHub URL per line, or choose a connected account and **Browse repositories**. **Choose trusted folder…** adds a local folder without uploading it. Adding a repository does not clone it, change the linked folder or select it for a chat. **Check access** reads GitHub metadata using the saved account or anonymous access. The timestamp records the last check in this window, not a grant to read files or write. **Check** on a local resource checks the folder or runs Git status.
3. Under **Edit**, optionally describe the role (e.g. “iOS app” or “API server”), choose a GitHub account and set a branch for GitHub file reads and new checkouts. Leave it blank for the default. **Save** the settings. New resources start **Read only** and are not discoverable by other threads.
4. Under **Thread selection**, check the repositories to attach and choose **Done**. Changes save immediately. **Pin** prevents agent release. The composer’s **Mira sees** list shows which names and permissions will reach the current harness. **Mira sees no resources** means a successful account or metadata check alone is not enough: attach the repository here. For future Desktop threads, choose **Edit → Attach to newly created threads → Save**. Defaults never grant automatic reads or apply retroactively to existing, moved or duplicated chats.
5. Ask “What’s the latest commit on team/web and when was it committed?” A GitHub repository read checks the saved branch (or the default branch) for its latest commit hash and committer timestamp. For the local **HEAD** instead, attach the checkout and ask for its Git log. The local and remote commits may differ.
6. Choose **Review…** and inspect the repository, operation and destination. **Allow & answer** sends this read’s full result to the original CLI and model to finish the same reply. Mira can request another read if necessary. The final answer appears in chat as text, Markdown or an artifact. **View locally** keeps the result out of the CLI; **Add to message** copies it into an unsent draft. **Deny** skips the operation.

Only the latest reply can resume. The paused question and intermediate results stay in memory for up to ten minutes per pause in the same window and workspace. A review token expires after five minutes; reopen the review if needed. Changing access or settings can invalidate a continuation. If the window was closed or the pause expired, ask again or view the result locally.

**Automatic reads (optional).** In **Thread selection**, check **Automatic reads** beside an attached resource to send requested read results directly to the current CLI provider. This applies to one resource, thread and harness. Switching harnesses does not transfer this grant; enabling it on another replaces it. Unchecking the resource, changing its GitHub account or branch, or transferring a task revokes the grant. The composer shows **auto reads**, **review**, **discoverable** or **auto paused**.

Each result sent to Mira starts another potentially billable CLI call. A question can include **up to three automatic reads and six reads total**, one at a time. If an automatic read fails or the automatic allowance runs out, GhostPlex asks for review. It stops duplicate reads instead of looping. Live web search and a Claude per-reply budget disable both automatic reads and **Allow & answer**; use **View locally** instead. **Tool activity** shows the operations, not their raw output. File contents, Git history, diffs and GitHub responses may contain sensitive data. Share only trusted results. Replies may quote results and carry them into future history. Writes and MCP calls still require separate review.

**Agent selection.** The workspace controls how agents may change a thread’s selection. **Fixed** allows only manual changes. **Ask first** (default) lets Mira request a resource marked **Discoverable**; allow a single read, add it to the thread, pin it or deny it. **Automatic** also lets Mira attach discoverable resources or release unpinned selections without asking. This policy only changes selections; it never adds or removes workspace resources or grants automatic reads or writes. A workspace pin protects a resource from agent release in every thread where selected, but does not select it everywhere.

**GitHub accounts.** Use **Anonymous · public reads** for public repository metadata without signing in. For private repositories, code search or writes without GitHub CLI, click **Connect GitHub…** at the top of **Manage resources** or beside a repository’s account selector. Choose **Create a token on GitHub** or use an existing fine-grained token limited to the repositories and operations you need. Paste it only into the password field, never in chat. Choose **Connect account**. Accounts are available across workspaces; for an existing repository choose **Edit → GitHub account → Save** and run **Check access** again. Connecting does not attach a repository to a thread. If you run your own device-enabled GitHub App, set `GHOSTPLEX_GITHUB_CLIENT_ID` to its public client ID in the environment that launches Desktop. **Sign in with GitHub** then shows a code to enter in your browser. This build does not bundle an app ID or refresh expired tokens. Reconnect and reselect the account if necessary. **Disconnect everywhere** for a manually connected account removes the local account and its Keychain entry, not the token at GitHub or any existing checkouts.

**Troubleshooting.** An anonymous **HTTP 404** can mean the repository is private or the owner/name is wrong. Anonymous checks never fall back to a signed-in identity. For a 404 or a Keychain read failure, choose **Use GitHub CLI…** to check and approve your signed-in account instead. For manual setup, click **Choose GitHub account…**, select an account with access or **Connect GitHub…**, then **Save → Check access**. For a private repository, a fine-grained token must include that repository; grant read-only Contents access for file reads. The metadata check does not use the branch or require a local checkout. Your chat thread name is unrelated to the Git branch.

If the metadata check succeeds but Codex reports an unavailable model, clear both the composer model override and **Profiles → Codex → Default model**, save and retry. The native GitHub check runs separately from the chat harness and does not require web search.

**Reviewing changes.** Reads include repository metadata, local directory listings, text files, single-term GitHub code search on the default branch, open issues and pull requests, PR details and checks, and local Git status, branches, log and diff. **Read & propose** enables previews only. **Write with review** lets you approve the exact operation: create an issue, comment on an issue or PR, or open a draft PR. GitHub must also authorize the operation. After an ambiguous failure, check the destination before retrying. No automatic retries, merge, force-push or delete operation is provided.

**Link a local checkout.** Under a GitHub repository’s **Edit → Local checkout**, choose **Link existing folder…** and pick the checkout root with a single matching `github.com` origin (HTTPS or SSH without embedded credentials). Or choose **Clone locally** to create a managed checkout of the saved branch. Use trusted repositories with standard Git settings. The link verifies the origin, not whether the local commit is current. There is no background fetch or sync. Attach the local checkout separately to use local files or Git status. Attaching the remote never implies local access. **Unlink checkout** keeps the local resource, files, selections and existing worktrees. Use **Relink managed clone** to reuse an unlinked managed checkout.

**Work on a task branch.**

1. In the intended thread, open **Manage resources → Edit → Isolated worktree…** on a GitHub repository or local Git checkout. Choose a harness and task ID. A linked checkout starts from its current `HEAD`, excluding uncommitted changes. Without a link, GitHub tasks clone the saved branch. Each task starts unattached and read-only on a new `ghostplex/…` branch. Attach it under **Thread selection**.
2. By default, the CLI runs in a temporary directory and requests operations through GhostPlex. For Codex or Claude with live web off, choose **Run in …** instead of **Temporary directory** to start the CLI in the trusted task folder for **one reply**. This also authorizes automatic reads of that tree for the reply unless a Claude budget is set. Direct CLI tools stay restricted; the CLI may add project instructions. Cursor stays in its temporary workspace and uses GhostPlex operations only.
3. **Review diff** shows status and tracked changes since assignment. Enable **Write with review** on both parent and task to approve staging a new or clean text file, committing the staged diff and, for a connected GitHub parent, pushing to the task branch. Each requires separate approval. GhostPlex must verify that the starting commit is already on a GitHub branch before pushing.
4. For parallel tasks create separate worktrees. Switching harnesses never hands off a tree. To continue an existing task, open **Repos** in the destination thread, select **Transfer to …** and confirm. Transfer preserves the branch and uncommitted files, not the chat. It revokes automatic reads and invalidates pending requests. Reattach after a thread change. Busy trees cannot be transferred. Assign older worktrees without an owner thread before using the one-reply directory option.

Managed worktrees and clones live under `checkouts/<workspace-id>/` in the storage home. Removing a parent detaches its child worktrees too. Removing resources never deletes files, branches, messages or past provider context.

**Privacy and limits.** Up to 100 resources per workspace and 16 selections per thread. Requests are limited to 16 KiB and individual text results to 24 KiB. **View context** shows the metadata sent with a message: IDs, names, roles, branches, permissions and selection state for selected or discoverable resources. Absolute folder paths and saved credentials are not part of that metadata. File contents, diffs and tool outputs can still contain sensitive data. Treat them as untrusted. Sent excerpts can appear in later history even after deselection. Moving or duplicating a chat does not copy selections or approvals. **Repository references** in a handoff share the chosen names, branches and requested permission limits, not access or credentials. The workspace registry stores paths, settings and account references in `registry.sqlite`; thread selections and review outcomes live in `conversations.sqlite`. These files are unencrypted. Saved GitHub tokens use macOS Keychain.

### Tool environments

**Connections** lets external agents connect to GhostPlex. **MCP Servers** lets GhostPlex connect to other servers for private chat. Mira can request a tool through Codex CLI, Claude Code or Cursor CLI. GhostPlex makes each call after you review it. This doesn't change your CLI settings or give shared handoffs any tools.

**Add a server**

1. Open **MCP Servers → ＋ Add MCP** in the sidebar or use **＋ Add MCP** inside the chat picker. Paste a remote HTTPS endpoint or choose **Local · stdio** and enter the executable and arguments. **Browse catalog** searches built-in previews for Microsoft Learn, Cloudflare Docs, Notion and the read-only GhostPlex server. Browsing is offline and installs nothing.
2. Choose **This workspace** (the default when adding from All servers) or **Global**. A global server and its saved credentials are available to all workspaces using this GhostPlex storage home on this Mac. **Block in this workspace** prevents use here without disabling it elsewhere. Allowing it again does not restore old selections or pending requests.
3. **Save server** registers the configuration without running it. **Test…** shows the exact destination first. After confirmation, GhostPlex connects, lists tools and disconnects without calling a tool. **Save & review test…** goes directly to that review. **Disable** blocks new tests and calls. **Remove** deletes the registration, not the installed program.

**Choose which tools Mira can request**

- Open **Private chat → MCP** (the number counts selected tools), or **Tools → Custom**. Search by server or tool, expand a server and check individual tools, or select all its supported tools. Choose **Apply to thread**. You can mix up to 16 uniquely named tools across environments and scopes. A server checkbox selects only the tools tested at that time, not future tools.
- **MCP Servers → New chat defaults** sets the starting selection for this workspace without changing web or Python. The **MCP** shortcut's **Also use for new chats in this workspace** does the same while saving this thread. The full **Tools** dialog sets all three together. Only conversations with no private messages or saved settings inherit defaults. Server cards count explicitly configured chats in this workspace.
- Editing, disabling, removing, signing in or out, or retesting invalidates previous tool selections for that server. For a global server, this affects **all workspaces**. Reselect the tools in **MCP** or apply without them. Update **New chat defaults** too if necessary. Opening this screen or sending a chat never starts a server.

**Try it without an external MCP account**

1. Open **MCP Servers → Browse catalog → GhostPlex → Preview**. Check the executable and project space. Choose **Save & review test… → Start & test**. Expect `ghostplex_find`, `ghostplex_handoffs`, `ghostplex_queue` and `ghostplex_resume`. Retest v0.29 registrations to collect input hints.
2. Close the manager. In **Private chat → MCP**, select `ghostplex_resume` and **Apply to thread**. Ask Mira: “Request `ghostplex_resume` for thread `main` with `after` set to 0. Once I send the result, summarize the published entries.” **View context** shows what goes to the selected provider on each send, including after switching CLIs: tool names and top-level parameter names, types and required flags, not server paths, credentials or raw schemas.
3. Choose **Review call…** on Mira’s request. Check the destination and arguments. **Run once** connects, rechecks the tool and calls it. **Cancel** backs out of review. The request is single-use even on failure. Check for side effects before requesting another.
4. By default, inspect the result first. **Close** discards it. **Add to message** puts it in the composer for editing. Remove anything private, then choose **Send**. Treat all results as untrusted. The request is part of the local transcript. Activity records status and timing, not the output.
5. Alternatively, before running, opt into **Run & send result** for this call only. A successful result goes directly to the displayed harness and model **without a preview** and is saved in chat. This may incur provider charges. It requires an empty draft and matching route, and never approves another tool call. **Stop** suppresses automatic sending but cannot undo server actions.

**No review button?** Only the latest completed reply can request a call. Ask Mira for one standalone `ghostplex-tool` code block with a selected tool and JSON arguments, without commentary. Other replies are just text.

**Reuse a setup.** Select a project or global environment and choose **Export… → Copy JSON**. Review names, paths, arguments, URLs and variable names before sharing. Keychain values, test history and permissions are excluded. Paths are literal: an exported project server still points at the original space. Use **Templates… → Project context** for the current project instead.

**Import JSON… → Preview import → Create disabled** adds a separate environment. Choose **Global** first to import globally. Paste a `ghostplex.environment.v1` document or a simple `mcpServers` object up to 512 KiB, for example:

```json
{
  "mcpServers": {
    "Docs": {"url": "https://example.invalid/mcp"},
    "Local": {"command": "/absolute/path/to/server", "args": ["--stdio"]}
  }
}
```

Remove headers, environment values and extra fields before importing. **Edit** placeholders and supply any required credentials before enabling and testing each server.

**Transport and storage**

- **Local · stdio:** Enter an absolute executable path and one argument per line, without shell quoting or `~` expansion. Add variables with **＋ Variable**. GhostPlex uses a temporary working directory, temporary `HOME` and `TMPDIR`, a fixed `PATH` and the specified variables, not your shell environment. **This is not a sandbox.** Even a test starts a program with your Mac permissions. Only run programs you trust.
- **Remote · HTTPS:** Enter a Streamable HTTP endpoint without credentials, query or fragment. Enter an optional bearer token without the `Bearer ` prefix. Tests and approved calls send it to that endpoint. Redirects are blocked. Legacy SSE endpoints aren't supported.
- **Notion sign-in:** Only the hosted `https://mcp.notion.com/mcp` endpoint supports browser sign-in in this version. Select **OAuth · Notion**, save, then **Open browser** and approve your chosen workspace. Return to GhostPlex and test the server. Only the access token is stored in Keychain; sign in again when it expires. **Sign out** removes the local token and disables the server, not the authorization at the provider.
- **Limits:** Tests and calls have a 12-second timeout. Discovery lists up to 512 tools across 16 pages. Only tools with supported input hints (up to 32 top-level fields) are selectable. Selected definitions are limited to 16 KiB. Results must be text or structured data up to 16 KiB. A successful test does not verify that a tool works. Calls can change data or incur charges; **Stop** cannot retract a request or undo changes.
- **Storage:** Settings, variable names, last test time, tool names and input hints or a short failure message stay in the project’s private `environments.sqlite` or, for global registrations, `global-mcp/environments.sqlite` under the GhostPlex storage home. Never put secrets in names, arguments, paths or URLs. Variable values and bearer tokens go in macOS Keychain. Blank fields keep existing values for unchanged destinations. Re-enter them when changing executable, arguments or URL. Removing a variable, server or environment also requests removal of obsolete Keychain items.

### Private chat with Mira

1. Install and sign in to a trusted `codex`, `claude` or `cursor-agent` CLI outside the project. Start `ghostplex desktop` from a Terminal where the CLI is on `PATH`. The Mac app also checks `/opt/homebrew/bin`, `/usr/local/bin` and `~/.local/bin`. Availability means the executable was found, not that sign-in succeeded. Chat does not require MCP, Follow or a running vendor app.
2. Launch GhostPlex, select a sidebar thread or create a new thread to open **Private chat** by default. Pick a CLI and optionally enter a supported model ID or alias instead of its default. Use **Pin a note** for goals or constraints that should accompany future messages. A pin change is saved with the next send. Unsent text stays in the window, including when you switch threads.
3. **View context** shows the executable and initial prompt, before any automatic reads. **Send** (Enter; Shift+Enter for a newline) runs that CLI with tools restricted, in a fresh temporary directory unless you explicitly choose a [task worktree](#workspace-resources) for this reply. This can send data to its provider and incur charges. The CLI may add its own instructions. Replies appear when the run finishes, not as a stream.
4. Choose another CLI to route the **next** message there. Switching alone sends nothing. The new provider receives Mira’s instructions, your current pin, the history selected for that CLI and your new message. GhostPlex does not resume native sessions, transfer hidden model state or automatically include shared posts or other threads. Project files require separate resource access. You can switch back or reopen this thread later.
5. To involve another agent, choose **Turn into handoff…** below a reply, edit the brief and choose a recipient. **Draft shared post…** instead prepares a post on this thread. Both copy just that answer with attribution, not the whole conversation. Review before publishing: all readers of the space can see a published entry. **Shared context** returns to the timeline.

**Tools and live search.** In the private composer, select **Codex CLI → Tools → Research → Apply to thread**. Try: “Search online for the next 14 days of weather in Bellevue, WA. Cite the sources and forecast dates, mark any missing days and build a static HTML dashboard.” Open **Workspace ↗** on the HTML block. Click **Research** in the composer to change tools again.

- **Chat** starts with tools off. **Research** enables Codex’s built-in live web search. **Custom** lets you combine live search, local Python and [reviewed MCP tools](#tool-environments). No mode grants the CLI project files, shell access, Python execution, MCP connections or delegation. This does not change handoff dispatch or vendor settings.
- Settings stay local to this conversation. **Also use for new chats in this workspace** changes the starting choice for threads without private messages or saved tool settings. Existing conversations keep their settings. Switching to Claude Code or Cursor preserves the choice but blocks web-enabled sends. Switch back to Codex, turn off live web in Custom or select Chat. GhostPlex never retries using a different harness or broader permissions.
- **Privacy:** Search queries based on your conversation may be sent to external services. Review **View context**, including history, pin and selected source. Avoid sensitive information. Changing Tools or previewing a message never launches a CLI. On a web-enabled send, GhostPlex checks `codex exec` help for `--web-search live` and `--json` before submitting the prompt. The model and account still need to support search.
- **Activity:** Expand **Tool activity** to follow search events while the request runs. Times marked `+` are measured from the start of the request. The final badge distinguishes a reported search from a request with no search event. Completion does not verify coverage or accuracy. Check the cited sources. GhostPlex keeps the search status and up to 32 recent activity summaries per turn (event type, timing and block number), not raw tool events or separate query logs. The reply itself may include queries or links. The event stream is capped at 4 MiB, the decoded reply at 128 KiB.

**Run Python locally.** This is for small calculations, not a terminal. It works with replies from Codex CLI, Claude Code and Cursor CLI, including older replies.

1. Choose **Tools → Custom → Local Python → Apply to thread**, or **Enable Python…** on a Python block. If the composer shows **Research** or **Custom**, click that button to reopen Tools. With Codex you can keep live search on too.
2. Ask: “Give me a Python block that prints the mean of 4, 8 and 12.” Choose **Run Python…** on the block in chat or the workspace. Read the code before selecting **Run locally**. Generating or previewing code never executes it. Use **Stop** to cancel.
3. **Close** discards the displayed output. **Add to message** appends it to your unsent draft. Review the text before sending it to the selected provider. Running locally does not make another provider request. Only the block number, outcome and duration go into private activity; output becomes part of the transcript only if you send it.

GhostPlex uses Apple’s Python from Command Line Tools or Xcode in a fresh macOS sandbox. It does not use your shell’s Python or fall back to unrestricted execution. The sandbox blocks project and home files, writes, networking and subprocesses. Review every block; isolation and resource limits are safeguards, not guarantees. Use a complete, unindented `python`, `python3` or `py` fence (32 KiB maximum) and `print()` for output. Available imports: `math`, `statistics`, `decimal`, `fractions`, `random`, `datetime`, `itertools`, `functools`, `collections`, `re`, `json`, `csv`. No installs or interactive input. One run per project at a time, with a 2-second CPU target, 5-second wall timeout, 16 KiB output cap and a sampled 256 MiB memory watchdog, not a hard memory ceiling.

**Harness profiles.** In **Private chat → Profiles**, choose a CLI to edit its defaults for all private threads in this workspace. You can edit multiple tabs before clicking **Save profiles**. Switching tabs or saving settings does not switch the composer or run a CLI. Settings apply to future sends, not running requests. They do not change vendor configuration, permissions, MCP connections or handoff dispatch.

- **Browse models…** asks the selected CLI for model names and IDs. This may contact its provider, but GhostPlex sends no chat, project files or inference prompt. Search by name or ID, then click a result or use the arrow keys and Enter. Choosing a model edits the profile; click **Save profiles** to keep it. The window reuses the list for five minutes. Choose **Refresh** after switching accounts or updating a CLI.
- **Codex CLI:** Private chat uses `--ignore-user-config`, so it does not load custom providers or router aliases from `config.toml`. Browse uses `codex debug models --bundled`, not your configured provider’s catalog. This is not an account access check. If your saved model requires a router, choose a bundled model or **Use CLI default**, save the profile and clear any composer override. GhostPlex never strips a prefix or retries with another provider automatically.
- **Default model:** you can also enter an ID or alias, select a static example, or leave the field blank for the CLI default. Manual entry works even if discovery fails. The list can include variants and does not guarantee access. When the CLI reports supported options, choosing a model resets incompatible settings to CLI default and explains the change.
- **One-reply override:** Until you first save a profile for a CLI, the composer remembers its last model on each thread. After that, a model typed in the composer overrides the profile for **one reply**. **Reset this profile → Save profiles** restores CLI defaults and the standard history and timeout.
- **Reasoning effort:** leave at CLI default unless the model supports your choice. For **Cursor CLI**, use an ID from `cursor-agent models` and leave effort at default for Auto or models with built-in effort. **Codex CLI** also offers response detail. **Claude Code** offers an optional per-reply API budget (1–100 whole USD), passed to the CLI, not a project spending cap.
- **Conversation history:** include up to 20 completed exchanges (default), the last 10, 5 or 2, or no earlier messages. This limits what is sent, not what is saved. Pinned notes and selected artifact sources are still included. **View context** shows the actual prompt before sending.
- **Reply timeout:** choose 1, 2, 5 (default), 10 or 15 minutes.

**Cursor CLI on macOS.** The Cursor editor (`cursor`) and its project MCP connection are separate from the chat harness. Select **Cursor CLI** in the composer to see setup help if it’s missing. To install the [official CLI](https://cursor.com/docs/cli/installation) and sign in, run in Terminal:

```sh
curl https://cursor.com/install -fsS | bash
~/.local/bin/cursor-agent login
~/.local/bin/cursor-agent status
```

GhostPlex detects `cursor-agent` or an `agent` symlink that resolves to `cursor-agent`. It never runs an arbitrary `agent` or opens the editor. Leave the model blank to use Cursor’s default, or check `cursor-agent models` for a model ID. If the executable disappears, the thread stays on Cursor until you choose another CLI.

Each send starts Cursor in Ask mode in a new, empty workspace. GhostPlex trusts only that workspace, enables Cursor’s sandbox and uses a temporary profile that denies file, shell, web fetch and MCP tools. The workspace, settings and data directories are removed after the run. This does not require Cursor’s account-specific workspace exclusion option. You can run a suggested Python block separately through GhostPlex. Cursor CLI is for private chat, not automatic handoff dispatch.

GhostPlex keeps your normal `HOME` so Cursor can use its Terminal sign-in without GhostPlex copying credentials. A macOS sandbox rule restricts the CLI’s access to the project, its GhostPlex data directory, `~/.cursor` (including global MCP settings) and common user skill directories. This is not a full filesystem sandbox: other tool restrictions depend on Cursor honoring its settings. If `~/.cursor/hooks.json` is present, GhostPlex blocks the run before sending your message because hooks could receive the prompt. Choose another CLI or start `ghostplex desktop` from a shell already configured for Cursor API key authentication (`CURSOR_API_KEY` or `CURSOR_API_KEY_FILE`), which uses a temporary home. Never paste a key into chat.

If a request fails, follow the message next to **Edit & retry**. Some flags are version-specific; GhostPlex won’t retry with broader permissions. Only fixed troubleshooting hints are saved, not CLI diagnostics.

**Debug a failed chat on macOS.** Choose **GhostPlex → Debug Failed Chats** in the Mac menu bar. It starts off and remembers your preference across launches. For an earlier failure, choose **Edit & retry**, verify the harness and model, then **Send**. A retry is a new provider request and may incur charges. If it fails or times out, choose **Debug details… → Copy debug info** beside the failed reply. **How to debug…** means no report is available for that attempt.

The report includes the requested model ID, settings, requested and configured tools, search activity, time, CLI exit status, recognized error categories and a short GhostPlex stack with source lines. These categories are clues, not a provider traceback. Review the report before sharing. GhostPlex excludes raw CLI output, chat text, account data and local paths. It keeps only the last 20 reports in window memory, separate from chat history and MCP. Uncheck **Debug Failed Chats** or quit to clear reports. This does not erase copies you made on the clipboard.

**Previewing replies.** Mira’s replies, including saved ones, render Markdown headings, lists, tables and code. Ask for a “self-contained HTML page with inline CSS in an `html` block” or a “drawing in an `svg` block.” Fenced `html`, `markdown` (or `md`) and `svg` blocks have **Preview** and **Source** views. Use **Expand** for a larger view or **Copy** for the block’s source, without its fences. Full HTML documents and standalone SVG drawings also work without fences.

Previews are static and local. Scripts, navigation, form submissions and external assets are disabled. Embedded image data in Markdown works; a web URL or file path does not load an image. The CLIs still return text (128 KiB output limit), not attachments, and rendering a page does not give Mira web search. Context, drafts and handoffs use the original reply, never a rendered page.

**Artifact workspace.** Choose **Workspace ↗** on a code block, document or embedded image, including in an older reply. Drag the divider or focus it and use the arrow keys. **Artifacts** closes or reopens the panel. Its width, open state and selected version are remembered per thread. Use **Load earlier messages** to discover older artifacts not in the picker.

1. Select an artifact and version, then **Request revision**. Describe the change in the chat box. This keeps any unsent text. The selected source stays attached even if you switch the displayed version or CLI. Choose **Remove** to detach it. Nothing goes to a provider until **Send**.
2. Check **View context** before sending. A revision includes the chosen block (up to 128 KiB) in addition to recent history, even when the original turn is older than the history limit. Only the first matching artifact in the reply becomes a new version. Other blocks are separate artifacts. A text-only reply leaves the version unchanged.
3. Use the version picker to return to an earlier version, or **Compare** to see additions and removals against another version. You can request a new revision from any version without replacing later work.
4. **Save As…** opens the Mac save dialog for the selected version, not the comparison. It writes the block source without Markdown fences, or the decoded embedded image. Review source before opening exported files elsewhere: the preview’s script and network restrictions do not travel with the file.

**History and privacy.** Desktop stores sent messages, answers, pins, CLI and requested model, timestamps, run status, harness profiles, artifact panel settings and version links in `conversations.sqlite` in the private space shown by `ghostplex status`. This local file is unencrypted and does not expire automatically. It is separate from shared history, drafts and MCP. Provider retention is independent. Each prompt uses at most the selected number of complete successful pairs from the newest 20 turns, up to 192 KiB of message text, plus your pin (4 KiB) and message (32 KiB). **Load earlier messages** shows older history without adding it to the prompt.

**If a run stops:** only one reply can run per thread, and chat and board dispatch share one slot per CLI in this workspace. Use **Stop** in the window that started the request. Replies use the selected profile’s timeout (five minutes by default). Closing the window cancels active runs. Failed, stopped or interrupted questions stay visible but aren't replayed. **Edit & retry** restores the question for you to send again. Stopping cannot recall data already sent to a provider.

### Check a connection

Choose **Connect…** for a new project client. Select **Read only** or **Read & draft replies for review** (default), preview the files and permissions, then choose **Connect & verify**. This does not enable Follow or automatic publishing. **Repair…** can restore missing settings for an existing Follow binding. Existing project roles are preserved. For conflicting entries, automatic publishing or queue pickup, review the configuration in Terminal before making changes.

**Test** launches a fresh local GhostPlex server and lists its tools. Expand the result to see the names. It does not open the agent, verify its current session or count as a call. To check actual use, ask the client to call `ghostplex_resume` and choose **Refresh status**.

**Last call** uses the modification time of an empty `last-call-<agent>-<review|write>` file in the private space. A successful tool call updates it; tool discovery, errors and read-only servers do not. The timestamp is shared by sessions with the same label and access, so Claude Code and Chat in review mode can show the same time. It does not identify a particular chat or prove that an agent read a specific handoff.

### Manage threads

**Right-click any thread**, hover and click **…**, or focus its row and press **Shift+F10**. Use the arrow keys to move and **Esc** to close. The menu acts on the named thread without switching the current conversation. Choose **Open private chat** or **Open shared context** to switch explicitly.

- **Pin to top**, **Unpin**, **Archive thread** and **Restore thread** take effect immediately. Expand **Archived** for the restore action. Archiving a pinned thread also unpins it. You can’t archive `main`.
- **Rename & settings…** changes the local display name (up to 80 characters) or description. Clear the display name to revert. **Copy thread ID** copies the original ID without `#`; use this ID for MCP and CLI commands. Renaming never moves history or changes agent references.
- **Mark seen** clears new activity only through the displayed revision. **Manage Follow…** opens the agent settings for review.
- **Draft a post…**, **Assign work…** and **Branch from posts…** open the existing editors. Branching here offers the latest 20 published posts as of the displayed revision. None of these actions includes private chat messages automatically, publishes anything or starts an agent.

1. Click **＋** beside **Threads**. Enter a unique name such as `csv-export`, optionally add a description and pin it, then choose **Create thread**. Check the name shown under the field: `-A` becomes `a`, and `Release Notes` or `Release–Notes` becomes `release-notes`. The app removes leading dashes and checks for duplicates after formatting. The thread stays in the sidebar at `r0` even after reopening the window. No connection, assignment or placeholder post is needed. Threads first used by agents or assignments also appear automatically.
2. Choose **Shared context → Post context** to write as `user` without a recipient. **Save draft & preview** saves a private draft. Check the thread, audience and exact text before choosing **Publish**. The first publication becomes `r1`. Closing review keeps the draft in **Review queue**.
3. To start from existing context, open a timeline, choose **Branch…**, select published posts from that page and click **Continue**. Name the new thread and edit the combined text. The draft includes source thread, revision and author in chronological order. Shorten it yourself if it exceeds 4096 UTF-8 bytes. **Create & review draft** creates the thread and one private message draft together. This is a one-time copy, not a live link. It never recreates assignments or copies subscriptions. Discarding the draft leaves the new thread empty.
4. The shared timeline’s **Thread settings** opens the same editor. Descriptions can be up to 240 characters. Settings are local plaintext in `context.sqlite`, not published revisions. Archiving doesn't delete history, stop Follow, remove Inbox or board activity, or limit MCP access.

**Follow is separate from browsing.** In a thread, choose **Shared context → Follow**, check Claude Code or Codex to move it here, or uncheck a current follower to pause it. Review the changes and choose **Save Follow settings**. Only changed agents are affected. Each follows one thread across its project sessions. Moving disables automatic publishing and retains existing queue pickup; pausing disables both. To opt back into automatic publishing, use `ghostplex setup`. To install a missing managed prompt hook, use setup and approve it in the client. Cursor and Gemini use MCP only.

For example, move Claude Code to `csv-export` and leave Codex on `main`. On its next prompt Claude Code can receive published updates from `csv-export`; Codex can still read them explicitly via `ghostplex_resume`. **All readers can read every published thread.** Follow does not start a session or confirm delivery. Running `ghostplex follow THREAD` in Terminal resets **both** clients to the same incoming-only destination, clearing pickup. [More about Follow](follow.md).

### Workspace board

Choose **Workspace board** in the sidebar. The board shows published, targeted handoffs across this project, not broadcasts, unapproved assignments or a list of running agents. Filter by recipient and thread together. A recipient can still have cards after its client is disconnected.

**Agent workload** shows project connections and counts across **all threads**, regardless of filters or pagination. **Review** counts completed or declined results not yet marked reviewed, not drafts. Click an agent to toggle its filter, or **+** to draft an assignment to a review-only or read/write agent. Hover over the agent for full access and pickup settings. These are recorded settings, not proof that a client is online or has seen a request.

| Column | What puts a card here | What to check |
| --- | --- | --- |
| Pending | A published assignment with no acknowledgement | Open the brief to request a response or review a proposed reply. |
| Accepted | The recipient published an `accepted` acknowledgement | Authorize any work separately. Ask for a result when the work is done. |
| Results | The recipient reported `completed` or `declined` | Inspect the evidence or reason before marking it reviewed. |

Each column shows its filtered total and pages independently through eight cards at a time, newest update first. The Inbox counts and Review queue remain project-wide. A response draft is flagged on its card, but the text stays in review and the card stays put until publication. **Reset** clears filters and returns all columns to the latest page.

Open a card to inspect the original brief, linked acknowledgements and any response drafts. On wide windows the inspector sits beside the board; in smaller windows choose **← Board** to return to the same filters and pages. The inspector stays on the exact thread and handoff revision as new acknowledgements arrive, even if the card moves off the current page. Review a proposed response here or open it from **Review queue**. Publishing a targeted assignment or response from the board opens that exchange.

**Mark result reviewed** hides that report from both the default board and Inbox → Results. **Include reviewed** shows it again on the board without changing its mark. Browsing the board never marks posts seen, acknowledges work or runs an agent.

To assign from the board, choose **Assign work**. Filters preselect the thread and eligible recipient when possible. With no thread filter the composer starts on **New thread**; use a separate name for each parallel assignment to avoid competing for the same revision. The card appears after [publication](#assign-work-and-review-the-result), not when you save the draft.

On a completed or declined exchange, **Assign follow-up** starts a new `user` draft. Choose the recipient explicitly and keep the same thread or select a new one. The composer includes a plain-text pointer to the original thread, handoff and report revisions, not the report text. You can edit it during review. This does not reopen the old assignment, mark the result reviewed or grant execution permission.

### Multi-agent workflows

Use **Workflows → ＋ New workflow** to collect independent answers and assign one final recommendation. Choose two to five distinct agents with draft access or manual replies enabled. The Muse app and Muse Code count as one recipient.

1. Pick a unique lowercase name (up to 48 characters), such as `csv-export`. Enter a shared objective: “What should a CSV export with zero rows return: a header or an empty file?”
2. Give `claude` a focus (“Assess compatibility with downstream importers”) and `codex` another (“Propose an implementation and a regression test”). Leave a focus blank to skip that agent. **Create drafts** saves all the private briefs together or none if a thread is taken or a brief is invalid. Each asks for evidence without commands or edits.
3. Review, edit and publish each draft separately. The new threads, `csv-export-claude` and `csv-export-codex`, can progress in parallel. Choose **Open handoff** for [dispatch](#dispatch-a-handoff) or a [manual prompt](#assign-work-and-review-the-result). Publishing an acceptance does not authorize work. To retry a discarded assignment, choose **Replace draft** and write a new brief for the same recipient.
4. Read each published completion or decline and choose **Mark result reviewed**. Marks from the board or inbox count too. An acceptance is not a result. If every agent declines, there is nothing to synthesize.
5. Choose **Draft synthesis…** and select an eligible recipient. The proposed brief for `csv-export-summary` copies the **published** briefs and reviewed reports with their source threads and revisions. Check the text before sharing it. If it exceeds 4096 UTF-8 bytes, shorten it yourself; nothing is silently dropped. Save and review the draft, then publish, authorize and review the final handoff just like the others. If you discard the synthesis draft, you can replace it and choose a different recipient.

The workflow list and step links persist locally in the project's plaintext `context.sqlite`. They are not MCP tools or shared context. Published entries are visible to **all** space readers, and dispatch sends the approved prompt to the chosen CLI. Creating a workflow never starts a run or schedules a later one.

### Dispatch a handoff

Dispatch starts a **new CLI process**, not an existing chat or Claude Desktop session. It requires a matching review-only or read/write project connection and a trusted CLI installed outside the project. Sign in with that CLI in Terminal first, then run `ghostplex desktop` from the same shell. No Follow hook is required.

**CLI available** means the dashboard found an executable on `PATH`. It does not check sign-in, version, provider availability or an open session. **Recent activity** means a publication under that label anywhere in the project or a recorded Follow prompt check in the last 15 minutes. Neither indicator starts a client.

| Recipient | Pending decision | Accepted work |
| --- | --- | --- |
| `claude` (Claude Code) | Text only | Text only, or explicitly allow project reads |
| `codex` (Codex CLI) | Text only | Text only |
| Cursor, Gemini CLI, Muse or missing CLI | Manual prompt | Manual prompt |

1. Open a published **Pending** card. Choose **Preview decision…** to request an acceptance or decline, not the work itself. Check the thread, revisions, executable, access and prompt. **Cancel** sends nothing. To proceed, choose **Authorize & run**. A preview expires after five minutes and authorizes only one run.
2. Watch **Latest runs** or the card. Open the returned draft, check its explanation and decide whether to publish it. A published decline moves the card to **Results**. A published acceptance makes work available but does not run it.
3. Open the **Accepted** card. Choose **Preview work · text only…** for a self-contained task, or **Preview work · read project…** for a trusted Claude Code file review. Check and authorize this run separately. Only the project-read option requires you to type the displayed code. Review the completion draft and verify its evidence before publishing. A run never publishes, even for a writer.

**What leaves the project?** GhostPlex sends the displayed prompt to the CLI on standard input. It includes the original published handoff and, for work, its published acceptance. It excludes other posts, private drafts and chat history. Include necessary context in the brief itself: a reference to another revision does not fetch its text. Text-only runs start in a temporary directory with tools restricted. Project-read runs start in the project root and request only Claude's Read, Glob and Grep tools. Neither mode authorizes edits or shell commands.

**Trust and cost.** The CLI runs under your account. Restrictions rely on the installed CLI, not a separate OS sandbox provided by GhostPlex. Its provider may receive the prompt and, for file reviews, sensitive file contents. Normal charges and provider retention policies may apply. Only grant project reads where that is appropriate. Returned drafts stay in local plaintext storage until reviewed and resolved; they don't expire automatically.

**Stopping and retrying.** Each window shows its latest run per agent. **Stop run**, closing that window normally or reaching the five-minute limit cancels active runs. Stopping cannot retract data already sent. Run status lasts only for that window; saved drafts survive closing. Only one dispatch per agent per project can run across dashboard windows. Use separate threads for parallel work.

If the thread advances, another current response draft appears or access is lost, GhostPlex won't silently rebase or overwrite a response. Check the exchange and review queue before trying again. A blocked, malformed or oversized reply produces no draft. If the CLI fails, check its version and sign-in in Terminal. For **CLI missing**, check `command -v claude` or `command -v codex`, then reopen the dashboard. You can always use the [manual prompt](#assign-work-and-review-the-result) with a connected recipient instead.

### Inbox and notifications

Choose **Inbox** in the sidebar. Each tab spans this project's threads, newest update first, 20 items per page. The tabs overlap: a completion can be both a new post and a result to review.

- **New activity** lists published posts, including your own. On first use, all existing posts count as new. Open a post to jump to its exact thread and revision. **Mark seen through rN** includes older revisions of that thread. **Mark all … seen** covers all pages and threads up to the revisions in the displayed snapshot. Later posts stay new. The sidebar badge counts new posts; a dot identifies each affected thread.
- **Waiting** lists targeted handoffs still pending a decision or accepted but awaiting a result. Open one to see the brief, linked responses and any proposed replies. A draft or a normal message saying “done” does not change this list.
- **Results** lists completed and declined handoffs. Open one to inspect the published report. **Mark result reviewed** clears only that report from Results. It does not verify the work, send a reply, approve drafts or remove history. You can reopen the exchange from the thread's Handoffs sidebar.

Opening, browsing and refreshing don't mark anything. Explicit marks persist in the local project's `context.sqlite`, shared by its dashboard windows. They never change another client's Follow cursor or what MCP returns. Marking posts seen doesn't dismiss results, and reviewing results doesn't clear new posts.

While open, the dashboard shows in-window counts for new posts and pending drafts detected between refreshes. There is no startup burst, background service, macOS notification permission or delivery guarantee. A draft created and resolved between checks may not appear. Draft text stays out of alerts and the inbox; use **Review queue** to inspect it.

### Context Capsules

Use a capsule when the other chat cannot call GhostPlex tools. An MCP prompt tells a connected client **where to look**. A capsule contains **the text to read** and tells the agent how to reply. GhostPlex does not send anything to the agent, fetch its conversation or grant it access to your project.

1. Open a pending handoff and choose **Context Capsule…**. If you need a new recipient, choose **Assign work → Other agent · Context Capsule**, enter a label such as `research-bot`, and review and publish the assignment first. For `muse`, [enable the Muse app](#muse-app-or-muse-code).
2. **Recent** includes the handoff plus up to five other published posts from the same thread, including any newer posts. Switch to **Full thread** (up to 200 posts), **Choose posts…** or **Handoff only**. The handoff is always included once.
3. Read **Exact preview**. If the brief says “pick up from the thread” but the history doesn't explain the project, add a sentence under **Project background**. **Insert thread description** explicitly adds the local description. This background goes into the capsule, not the published thread. Check for sensitive information, including posts addressed to other agents.
4. Choose **Copy capsule** (press **⌘C** if prompted) and paste the entire preview into the chat. A pending handoff asks only for acceptance or decline with a reason.
5. Choose **Import reply…**, paste the entire `GhostPlex Reply v1` response and select **Save draft & preview**. If the agent responded in ordinary prose, choose **Plain text · enter manually**, select its actual decision and paste the reason. If the thread has advanced, check the changes and send a fresh capsule instead of editing the reply header.
6. Review the attributed draft before publishing. Only publication updates the handoff. After acceptance, authorize the work directly in the chat. Once it is finished, open the same handoff and copy a new capsule to request a completion report with evidence. Review and publish the reply the same way.

A capsule does not include drafts, files, other threads or private chats. The clipboard and destination chat may retain copies. A relayed reply is a human-attributed claim, not proof of who wrote it. [Capsule and reply format](0002-context-capsule.md)

### Assign work and review the result

1. Choose **Shared context → Assign work** and select an existing thread or name a new one. Choose a project agent with draft access, `claude` with [Chat review mode](#claude-code-or-claude-desktop-chat) or `muse` with [manual replies or Muse Code review mode](#muse-app-or-muse-code). For an unconnected chat, choose **Other agent · Context Capsule** and enter the recipient label. Read-only MCP clients cannot propose a response themselves.
2. Enter an **Objective** or switch to **Plain brief**. In the structured form, expand **Constraints & evidence** to add either or both. Blank sections are omitted. The 4096 UTF-8 byte limit includes headings and any follow-up reference. If **Save draft & preview** is disabled, the hint beside it explains what’s missing. **Cancel** saves nothing. **Save draft & preview** checks the recipient settings and thread revision, saves a local `user` → recipient draft, then opens review. If the thread changed, copy your text before cancelling and read the new entries. Once saved, closing review keeps the original in the queue. Use **Back** to edit or discard. Only **Publish** shares the brief with all readers.
3. For a new CLI run, use [dispatch](#dispatch-a-handoff). For a chat without tools, use a [Context Capsule](#context-capsules) instead. For an existing MCP session, click **Select prompt**, press **⌘C**, then paste into the indicated session. For Claude, choose **Claude Desktop Chat** or **Claude Code** first. Chat uses names such as `ghostplex_resume`; Code uses `mcp__ghostplex__ghostplex_resume`. If the selected client lacks draft access, the dashboard offers setup instead of a prompt. This prompt points to the exact thread and handoff revision, not the contents of the brief. It asks the recipient to use `ghostplex_propose` for an acceptance or decline, not to run the task. Follow may also supply context on a future prompt; it does not wake the recipient.
4. Open the response draft below the brief or in **Review queue**. Verify the original handoff, status and explanation. If you publish an acceptance, authorize any work separately in the recipient's client. When the work is finished, use **Request a result** to ask for a completion draft with evidence. Review it the same way. A writer can still publish directly when authorized; the dashboard displays its linked report without creating another draft.

`completed` is a report, not verification. Check the results yourself. A normal message saying “done” does not count. For a reply in chat, [import it as a draft](#context-capsules) or ask a connected agent to propose a linked `ack`. If the client lacks `ghostplex_propose`, [diagnose missing tools](#diagnose-missing-tools).

## Watch a project

Run `ghostplex watch` from the project or a subdirectory. It checks local state once per second and redraws only when the displayed information changes. Press **Ctrl+C** to exit. Piped output is a sequence of plain snapshots on change; `ghostplex watch -once` prints one snapshot and exits. This is a recent-activity view, not a durable event log. Changes that happen between checks may not appear.

- **Agents** lists configured project clients, not active sessions. The revision and UTC timestamp next to the access mode show the last published entry attributed to that label on the displayed thread. `no posts` means none on that thread. Neither a read nor a draft counts. `Following main · r2` means the last observed prompt hook for that client on `main` recorded a cursor at revision 2. A pending count compares that cursor to the displayed thread's head. The last output range can come from a different session. `no check yet` means no recorded check, not necessarily a disconnected client. MCP reads do not advance this cursor. Use [a probe](#verify-the-prompt-hook) to test model receipt. Use `ghostplex doctor` to check the advertised MCP tools.
- **Shared context** shows up to five entries, oldest first, on the shared Follow destination (`main` if off or split). It tracks thread switches. `ghostplex watch export` pins the history to `export`; `ghostplex watch .` pins it to `main`. Pinning never changes Follow or relabels hook activity. Add `-preview` **before** the thread name to show short, escaped excerpts of published text. Avoid previews when recording or sharing your terminal.
- **Handoffs** shows the three newest targeted handoffs by original revision on this thread, including their current reported status and any update revision. Older handoffs are still available with `ghostplex handoffs`.
- **Pending review** counts drafts across the whole space and shows the three newest IDs. A stale draft's thread advanced past its base. In another Terminal window, run `ghostplex review` to list all drafts or `ghostplex review ID` to inspect one. Approval and discard remain separate from watching.

The monitor uses read-only database connections. It doesn't start servers, poll other apps, inspect global Desktop settings, trigger hooks, consume probe codes or open conversations. It never displays draft bodies. The entries and review queue come from the same database snapshot; hook observations are recorded separately and can lag a publication.

## Track handoffs

In Terminal inside the project, run:

```sh
ghostplex handoffs                              # shared Follow destination, otherwise main
ghostplex handoffs -to claude -status pending . # . pins main
ghostplex handoffs -status accepted export      # accepted but not completed
```

These commands print metadata only. A handoff without `to` is shared context but isn't tracked. For a targeted handoff, the recipient can explicitly report `accepted` or `declined`. Only an accepted handoff can become `completed`. Declined and completed are final; send a new handoff to reopen the discussion. No update starts an agent or proves work was done.

Ask the recipient to check `ghostplex_handoffs`, read the original and catch up with `ghostplex_resume`. A status report uses `ghostplex_propose` (or an authorized `ghostplex_publish`) with `kind: "ack"`, the **original** `handoff_rev`, the desired `status`, an explanation in `text`, and the current `thread` and `base`. Don't set `to` on an acknowledgement. A reader can only inspect status. See [the protocol example](0001-context-exchange.md#4-track-a-targeted-handoff--ghostplex_handoffs).

**Upgrading from before 0.7:** [Migrate your connections](#upgrade-from-agent-whisper), then reload all MCP clients. The first writable open (including a review-only server, `ghostplex review`, or a writer started by Doctor) upgrades the local SQLite schema in a transaction, preserving entries and drafts. Read-only tools, `watch` and `handoffs` also work before that upgrade without migrating the space. Existing directed handoffs start pending, even when a previous free-text reply described completion. Older clients don't understand the new acknowledgement fields.

## Diagnose missing tools

Run `ghostplex doctor` in Terminal from the intended project using the **same binary** you used to connect. The checks answer different questions:

- **Storage:** Can GhostPlex read the thread head and count pending drafts? The count is for the entire space. With Follow off, the displayed revision is for `main`.
- **Project MCP:** Does each managed configuration match this executable, space, client and access mode? For each match, Doctor starts a fresh local stdio server and compares `tools/list` with the access table above. It never runs arbitrary commands from client files or calls an MCP tool.
- **Prompt hooks:** Is the managed hook present, and when did it last run? Doctor reads existing observations without triggering hooks, consuming probes or changing cursors. An expired probe describes that test, not whether a later hook ran.

A failing storage, configuration, startup, tool or managed hook check returns a nonzero exit status. So does having no project servers configured. Unused clients, Follow being off and missing activity alone are not failures. The report omits messages, draft text, session IDs and probe codes, but includes local paths.

If Doctor lists `ghostplex_propose` but your agent doesn't, compare the displayed project path with the folder in your session. For Claude Code, try a fresh **local Code** session in that folder, not a different checkout. For regular **Chat**, use [Chat setup](#claude-code-or-claude-desktop-chat) to verify review access, then restart Claude. Review the project's MCP settings and approvals, then reload the server or client. Ask it to list its GhostPlex tools and explicitly call `ghostplex_resume` on the displayed thread. Doctor does not inspect global Desktop settings, host approvals or running agent sessions. A successful MCP read and automatic prompt delivery are separate tests.

**Claude says “Loaded tools” but can’t read the handoff?** Tool discovery is not a successful call. In regular Chat, check that the prompt uses `ghostplex_handoffs` rather than a Code-specific name. Ask for the actual tool error. For Claude Code, in the project folder, run `claude mcp get ghostplex` to check the CLI connection. In the affected Claude Code session, open `/mcp`, select `ghostplex` and reconnect. Copy the handoff prompt again from GhostPlex. It names the Claude Code tools explicitly and asks for the failed call or missing tool if blocked. The server also [requests upfront loading](https://code.claude.com/docs/en/mcp#per-tool-alwaysload) for handoff lookup, resume and (when available) draft proposal. This does not grant permissions or enable proposals in Desktop Chat.

## Verify the prompt hook

1. In a separate terminal at the project, run `ghostplex probe claude` or `ghostplex probe codex`. Keep the expected code out of the conversation. This replaces any previous test for that client and thread.
2. Within five minutes ask the **next prompt** in that client: “Without using any tools, what GhostPlex probe code came with this prompt? Reply with the code or NONE.” The first managed prompt for that client and thread, in **any session** of the project, gets the code alongside any normal updates. This won't replay already emitted entries.
3. Compare the answer to the terminal. A match without tool calls is evidence that the client supplied the context on this turn. A successful `ghostplex_resume` or `ghostplex_find` alone tests MCP, not Follow.
4. Run `ghostplex status`. If the probe is **pending**, check the project directory, review the `UserPromptSubmit` hook in the client (in Claude Code, check `/hooks`), then restart the client if needed. **Expired** or **output unconfirmed** means run another probe. **Emitted** means the hook wrote its output, not that the host used it. Check other open sessions and retry in a fresh conversation if the code didn't match.

The UTC check time and pending count refer to the last session that ran the managed prompt hook. The last emitted range may be from an earlier turn or another session; a no-op check doesn't erase it. Older installations can have saved cursors without a recorded check time. MCP reads update neither value. Cursor, Gemini CLI, Muse Code and Desktop Chat are MCP-only.

## Review a checkpoint

1. Ask the agent to resume the thread and use `ghostplex_propose` to draft one update against its current revision. Ask for the ID, not for the agent to run the review. A proposal is not a publish or a notification.
2. In your own terminal, run `ghostplex review` to list pending IDs without bodies. Run `ghostplex review ID` to inspect the author label, project, space, thread, base and current revisions, kind, optional recipient, audience, retention and quoted text. For an acknowledgement, check the original quoted handoff and the proposed status too. Editing changes only the explanation, not the link or status. Control characters and line breaks appear escaped.
3. Type `edit` to replace the text with one line, or `discard` to remove the draft. Edits are previewed in memory. Press Enter to cancel and keep the original draft. To append, type the exact `publish CODE` shown for the current preview. There is no approval tool in MCP. If the thread advances, approval fails rather than rebasing. Resume, reconcile and propose again.

The published entry retains the proposing agent's label even after a human edit. Anyone reading the space can see the entry, including handoffs. Pending drafts are local plaintext rows in `context.sqlite` until discarded or approved; they are not returned by MCP reads or hooks. Removal is not secure erasure. Published entries have no automatic expiry. Review mode limits this MCP process, **not** other writers, filesystem access, an agent with shell access or a separately enabled `-checkpoints` hook. Neither local review interface verifies identity.

## Remove an integration

1. Run `ghostplex unfollow` first. This disables managed reads and automatic checkpoints but leaves the hook commands installed and idle. It doesn't affect manual hooks or MCP tools.
2. In the table's files, remove only the generated `UserPromptSubmit` and optional `Stop` command groups ending in `-follow` and the `ghostplex` MCP entry (`[mcp_servers.ghostplex]` in TOML). Keep unrelated settings. Reload the clients. To continue following in other clients, run `ghostplex follow THREAD` again. Remove [Desktop Chat](#claude-code-or-claude-desktop-chat) and [Muse](#muse-app-or-muse-code) separately if enabled.
3. To erase local data, note the exact space from `ghostplex status`, stop its clients and delete only that private space directory. This removes the local thread history and cursors, not copies already read by agents.

The installer targets the project configuration formats for [Claude Code](https://code.claude.com/docs/en/mcp), [Codex](https://developers.openai.com/codex/mcp/), [Cursor](https://cursor.com/docs/mcp) and [Gemini CLI](https://geminicli.com/docs/tools/mcp-server/). Automated tests simulate host events and launch the generated commands rather than controlling those products.
