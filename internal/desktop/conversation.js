'use strict';

const harnessNames = {codex:'Codex CLI',claude:'Claude Code',cursor:'Cursor CLI'};

// One composer per thread. Unsent text stays in this window and survives
// navigation and route changes. Only Send invokes a provider.
function initConversation() {
  const names = harnessNames;
  const routes = {codex:$('chatCodex'),claude:$('chatClaude'),cursor:$('chatCursor')};
  const input = $('chatInput'), model = $('chatModel'), scroll = $('chatScroll');
  const dialog = $('chatDialog'), drafts = new Map();
  let current, draft, sending = false, older = [], more = false, loading = false;

  const studio = initWorkspace(targetRevision);
  const profiles = initProfiles();
  $('chatProfiles').onclick = () => profiles(current,draft.client);
  const profile = () => current.Conversation.Profiles?.[draft.client] || {};
  // Only unsent overrides belong to the draft. Unconfigured harnesses retain
  // the legacy last-used model, while a saved profile replaces that default.
  function syncModel() {
    const value = draft.models[draft.client] ?? (profile().Version ? '' : current.Conversation.Models[draft.client] || '');
    if (model.value !== value) model.value = value;
  }
  function profileSummary(p) {
    return [p.Effort && `${p.Effort} effort`,p.Verbosity && `${p.Verbosity} detail`,
      p.Budget && `$${p.Budget} API budget`,p.Timeout && `${p.Timeout} min`].filter(Boolean).join(' · ');
  }
  function targetRevision(a) {
    if (sending) return;
    const {Turn,Block,Language,Source} = a;
    draft.revision = {Turn,Block,Language,Source};
    draft.label = `${a.title} · v${a.version}`;
    controls();
    input.focus();
  }
  $('clearRevision').onclick = () => {
    draft.revision = undefined;
    controls();
    input.focus();
  };

  const debug = $('debugDialog'), report = $('debugReport'), copy = $('debugCopy');
  let debugRequest = 0;
  function closeDebug() {
    debugRequest++;
    if (debug.open) debug.close();
    report.textContent = $('debugFeedback').textContent = '';
  }
  $('debugClose').onclick = closeDebug;
  debug.oncancel = closeDebug;
  window.addEventListener('chat-debug-changed',() => {
    closeDebug();
    if (page === 'chat') refresh();
  });
  copy.onclick = () => {
    if (report.hidden || !report.textContent) return;
    const copied = copyText(debug,report.textContent);
    if (copied) copy.focus();
    else window.getSelection().selectAllChildren(report);
    $('debugFeedback').textContent = copied ? 'Copied to clipboard.' : 'Selected. Press ⌘C to copy.';
  };
  async function showDebug(id,available) {
    const v = current, request = ++debugRequest;
    copy.hidden = report.hidden = !available;
    report.textContent = $('debugFeedback').textContent = '';
    $('debugHelp').textContent = available
      ? 'Review before sharing. This report includes the model ID, settings and GhostPlex stack, not your messages or raw CLI output.'
      : (v.Conversation.DebugTurns ? 'No report was captured or retained for this attempt. Debug is now on.' : 'Turn on GhostPlex → Debug Failed Chats in the Mac menu bar.') +
        ' Choose Edit & retry, then Send. If the request fails again, choose Debug details. Reports stay in memory until you turn debugging off or quit.';
    if (available) {
      try {
        const text = await call('chatDebug',{Thread:v.Thread,ID:id});
        if (request !== debugRequest || current.Thread !== v.Thread || page !== 'chat' || debug.open) return;
        report.textContent = `GhostPlex ${$('appVersion').textContent}\n${text}`;
      } catch(e) { return notify(e.message); }
    }
    debug.showModal();
    debug.querySelector('.scroll').scrollTop = 0;
  }

  function open(name) {
    page = 'chat';
    thread = name;
    target = exchange = 0;
    historyPages = [0];
    handoffPages = [0];
    return refresh(true);
  }
  $('toggleChat').onclick = () => page === 'chat' ? navigate(state.Thread) : open(state.Thread);

  const latest = v => v?.Conversation?.Turns?.at(-1);
  function render(v) {
    const c = v.Conversation, last = latest(v);
    const changed = current?.Thread !== v.Thread || !state?.Conversation;
    $('chatMode').textContent = c.DebugTurns ? 'Private · Debug on' : 'Private chat';
    const debugChanged = JSON.stringify(c.DebugTurns) !== JSON.stringify(current?.Conversation?.DebugTurns);
    const updated = changed || debugChanged || last?.ID !== latest(current)?.ID || last?.State !== latest(current)?.State;
    const previous = current?.Conversation?.Turns || [];
    current = v;
    if (changed) {
      older = [];
      draft = drafts.get(v.Thread);
      if (!draft) {
        draft = {client:last?.Harness || Object.keys(routes).find(name => c.Paths[name]) || 'codex',
          models:{},pin:c.Pin,text:''};
        drafts.set(v.Thread,draft);
      }
      input.value = draft.text;
    }
    syncModel();
    if (!draft.pinEdited) draft.pin = c.Pin;
    if (updated) {
      const bottom = changed || scroll.scrollHeight - scroll.clientHeight - scroll.scrollTop < 75 || last?.State === 'running';
      if (older.length) {
        // Preserve loaded history when the latest page advances. If the pages
        // no longer overlap, reload on demand rather than show a silent gap.
        const overlap = previous.findIndex(t => t.ID === c.Turns?.[0].ID);
        older = overlap < 0 ? [] : older.concat(previous.slice(0,overlap));
      }
      if (!older.length) more = c.More;
      const finished = draft.pending != null && last && last.State !== 'running' && last.ID > draft.pending;
      renderTurns(finished && last.State === 'completed' && last.Revision ? last : null);
      if (finished) delete draft.pending;
      if (bottom) {
        scroll.scrollTop = scroll.scrollHeight;
        // Start long replies at the author, not halfway through an artifact.
        const answer = $('chatTurns').lastElementChild;
        if (last?.State === 'completed' && answer.offsetHeight > scroll.clientHeight) {
          scroll.scrollTop += answer.getBoundingClientRect().top - scroll.getBoundingClientRect().top;
        }
      }
    }
    controls();
  }

  function renderTurns(follow) {
    const cards = [];
    const turns = $('chatTurns');
    previewObserver.disconnect();
    turns.replaceChildren();
    $('olderChat').hidden = !more;
    const history = older.concat(current.Conversation.Turns || []);
    if (!history.length) {
      const intro = el('div','welcome');
      intro.append(el('strong','','What should we work on?'),el('p','','I’m Mira. Choose a CLI below and we can continue here, even if you switch later.'),
        el('small','','This chat starts empty. Shared posts and files aren’t included. Messages are saved locally, not published to other agents.'));
      turns.append(intro);
    }
    let previous;
    for (const t of history) {
      if (previous && t.Harness !== previous) turns.append(el('div','row switch',`${names[previous]} → ${names[t.Harness]}`));
      previous = t.Harness;
      const item = el('article'), body = el('div','content'), title = el('div','row');
      title.append(el('strong','','Mira'),avatar(t.Harness),el('small','',`${names[t.Harness]} · ${t.Model || 'CLI default'}`),el('small','end',stamp(t.Started)));
      body.append(title);
      if (t.State === 'completed') {
        const reply = studio.collect(t,true);
        body.append(reply.reply);
        cards.push(...reply.cards);
        const excerpt = `Mira via ${names[t.Harness]} · private chat #${current.Thread}\n${t.Answer}`;
        body.append(button('Draft shared post…',() => threadDialog('post',current,excerpt),'link'),
          button('Turn into handoff…',() => compose({thread:current.Thread,text:excerpt}),'link'));
      } else if (t.State === 'running') {
        body.append(el('p','empty','Waiting for Mira…'));
      } else {
        const hint = t.State !== 'failed' ? '' : t.Failure ? ` ${t.Failure}` : t.Harness === 'cursor'
          ? ' Cursor CLI returned no usable reply. Retry or switch to another CLI.'
          : ' Check the CLI version, model and sign-in in Terminal.';
        body.append(el('p','empty',`Request ${t.State}.${hint}`),button('Edit & retry',() => {
          if (input.value && input.value !== t.Question) return notify('Clear your current message before restoring this one.');
          const original = t.Revision && studio.lookup(t.Revision);
          if (t.Revision && !original) return notify('Load earlier messages to restore this version first.');
          if (original) targetRevision(original);
          else draft.revision = undefined;
          input.value = draft.text = t.Question;
          controls();
          input.focus();
        },'link'));
        if (t.State === 'failed' || t.State === 'timed out') {
          const available = current.Conversation.DebugTurns?.includes(t.ID);
          body.append(button(available ? 'Debug details…' : 'How to debug…',() => showDebug(t.ID,available),'link'));
        }
      }
      item.append(el('span','avatar mira','M'),body);
      const question = el('div','question',t.Question);
      if (t.Revision) question.prepend(el('small','','Revision · '+t.Revision.Language));
      turns.append(question,item);
    }
    studio.sync(current.Thread,current.Conversation,cards,more && history[0]?.ID,follow);
  }
  $('olderChat').onclick = async () => {
    if (loading) return;
    const v = current;
    loading = true;
    try {
      const Before = (older[0] || v.Conversation.Turns[0]).ID;
      const result = await call('chatHistory',{Thread:v.Thread,Before});
      if (v !== current) return;
      const height = scroll.scrollHeight, top = scroll.scrollTop;
      older = (result.Turns || []).concat(older);
      more = result.More;
      renderTurns();
      scroll.scrollTop = top + scroll.scrollHeight - height;
    } catch(e) { notify(e.message); }
    finally { loading = false; }
  };

  function controls() {
    const c = current.Conversation, last = latest(current), client = draft.client;
    const p = profile(), included = p.History < 0 ? 0 : Math.min(c.Included,p.History || c.Included);
    const overrides = profileSummary(p);
    model.placeholder = p.Model || 'CLI default';
    model.title = p.Version ? `Override for one reply. Blank uses ${model.placeholder}.` : 'Model ID or alias for this thread. Set project defaults in Profiles.';
    model.setAttribute('aria-label',model.title);
    $('chatProfiles').disabled = sending;
    const running = last?.State === 'running';
    const job = current.Runs?.find(r => r.Stage === 'chat' && r.Thread === current.Thread && activeRun(r));
    const occupied = current.Runs?.some(r => r.Agent === client && activeRun(r));
    for (const [name,b] of Object.entries(routes)) {
      b.disabled = sending;
      b.classList.toggle('missing',!c.Paths[name]);
      b.title = c.Paths[name] ? `${names[name]} · ${c.Paths[name]}` : `${names[name]} not found · Select for setup help`;
      b.setAttribute('aria-label',names[name] + (c.Paths[name] ? '' : ' · Not installed'));
      b.setAttribute('aria-pressed',name === client);
    }
    input.disabled = model.disabled = $('editPin').disabled = sending;
    $('editPin').textContent = draft.pin ? 'Pinned · ' + literal(draft.pin) : 'Pin a note';
    $('revise').disabled = $('clearRevision').disabled = sending;
    $('chatRevision').hidden = !draft.revision;
    $('revisionTarget').textContent = draft.revision ? literal(`Revising ${draft.label} · source attached`) : '';
    $('revisionTarget').title = $('revisionTarget').textContent;
    input.placeholder = draft.revision ? 'What should Mira change?' : 'Message Mira…';
    $('chatSwitch').hidden = !last || last.Harness === client;
    $('chatSwitchText').textContent = `Next reply via ${names[client]}. Sending shares Mira’s profile${draft.pin ? ', your pin' : ''} and ${included * 2} prior messages${draft.revision ? ' plus the selected source' : ''} with this provider.`;
    $('chatUndo').hidden = !last || !c.Paths[last.Harness];
    $('chatUndo').onclick = () => routes[last.Harness].click();
    $('chatPreview').disabled = running || sending;
    $('chatPreview').textContent = `View context · ${included * 2} prior messages`;
    const scope = client === 'cursor' ? 'Ask mode · Empty workspace' : 'No tools';
    const context = p.History === -1 ? 'No prior messages' : (c.Omitted || included < c.Included) && !running ? 'Some turns omitted' : '';
    $('chatScope').textContent = [names[client],p.Version && (model.value.trim() ? `${model.value.trim()} (one reply)` : model.placeholder),overrides,context,scope,'Provider charges may apply'].filter(Boolean).join(' · ');
    $('chatSend').hidden = running && !!job;
    $('chatStop').hidden = !running || !job;
    $('chatStop').disabled = job?.State !== 'running';
    $('chatStop').onclick = () => mark('stopRun',{Token:job.ID},'Stop requested.');
    let issue = '';
    if (!c.Paths[client]) issue = client === 'cursor'
      ? 'Cursor CLI not found. The editor alone isn’t enough. Install Cursor CLI, then run ~/.local/bin/cursor-agent login in Terminal.'
      : `${names[client]} not found. Choose an installed CLI or launch GhostPlex from a Terminal where the CLI is on PATH.`;
    else if (running && !job) issue = 'Waiting for a run in another window.';
    else if (!running && occupied) issue = 'This CLI is busy with another run.';
    else if (new TextEncoder().encode(input.value).length > 32768) issue = 'Shorten the message to 32 KiB or less.';
    else issue = modelIssue(client,model.value.trim() || p.Model,p.Effort);
    const providerWarning = client === 'codex' && (model.value.trim() || p.Model || '').includes(':')
      ? 'Codex ignores custom providers in config.toml. If this is a router alias, choose a bundled model in Profiles → Browse models before sending.' : '';
    $('chatIssue').hidden = !issue && !providerWarning;
    $('chatIssue').textContent = issue || providerWarning;
    $('cursorSetup').hidden = client !== 'cursor' || !!c.Paths.cursor;
    $('chatSend').disabled = !!issue || running || sending || !input.value.trim();
  }
  for (const [name,b] of Object.entries(routes)) {
    b.prepend(avatar(name));
    b.onclick = () => {
      draft.client = name;
      syncModel();
      controls();
      input.focus();
    };
  }
  input.oninput = () => { draft.text = input.value; controls(); };
  model.oninput = () => { draft.models[draft.client] = model.value; controls(); };
  function request() {
    return {Thread:current.Thread,Base:latest(current)?.ID || 0,Client:draft.client,ProfileVersion:profile().Version || 0,Model:model.value.trim(),
      Revision:draft.revision,Pin:draft.pin,Text:input.value,Token:current.Conversation.Paths[draft.client]};
  }
  $('chatSend').onclick = async () => {
    if (sending || $('chatSend').disabled || page !== 'chat' || current.Thread !== thread) return;
    const source = draft;
    sending = true;
    controls();
    try {
      const args = request();
      await call('chatSend',args);
      if (source.revision) source.pending = args.Base;
      source.revision = undefined;
      source.text = '';
      delete source.models[args.Client];
      if (source === draft && args.ProfileVersion) model.value = '';
      source.pinEdited = false;
      if (source === draft) input.value = '';
    } catch(e) { notify(e.message); }
    finally {
      await refresh();
      sending = false;
      controls();
      if (page === 'chat' && source === draft) input.focus();
    }
  };
  input.onkeydown = e => {
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); $('chatSend').click(); }
  };
  function details(edit) {
    $('chatHeading').textContent = edit ? 'Pin context for Mira' : 'Context · '+names[draft.client];
    $('chatPinFields').hidden = $('chatApply').hidden = !edit;
    $('chatDetails').hidden = edit;
    $('chatPin').setCustomValidity('');
    $('chatPin').value = draft.pin;
    $('chatClose').textContent = edit ? 'Cancel' : 'Close';
    dialog.showModal();
    dialog.querySelector('.scroll').scrollTop = 0;
  }
  $('editPin').onclick = () => details(true);
  $('chatPreview').onclick = async () => {
    const args = request();
    try {
      const prompt = await call('chatPreview',args);
      if (page !== 'chat' || JSON.stringify(args) !== JSON.stringify(request())) return;
      $('chatPath').textContent = literal([args.Token || 'CLI unavailable',args.Model || profile().Model || 'CLI default',profileSummary(profile())].filter(Boolean).join(' · '));
      $('chatPrompt').textContent = literal(prompt);
      details(false);
    } catch(e) { notify(e.message); }
  };
  $('chatApply').onclick = () => {
    if (new TextEncoder().encode($('chatPin').value).length > 4096) {
      $('chatPin').setCustomValidity('Shorten the pinned note to 4096 bytes or less.');
      $('chatPin').reportValidity();
      return;
    }
    draft.pin = $('chatPin').value.trim();
    draft.pinEdited = true;
    controls();
    dialog.close();
  };
  $('chatPin').oninput = () => $('chatPin').setCustomValidity('');
  $('chatClose').onclick = () => dialog.close();
  dialog.onclose = () => { $('chatPin').value = $('chatPrompt').textContent = ''; };
  return {open,render};
}
