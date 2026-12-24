'use strict';

// One composer per thread. Unsent text stays in this window and survives
// navigation and route changes. Only Send invokes a provider.
function initConversation() {
  const names = {codex:'Codex CLI',claude:'Claude Code'};
  const routes = {codex:$('chatCodex'),claude:$('chatClaude')};
  const input = $('chatInput'), model = $('chatModel'), scroll = $('chatScroll');
  const dialog = $('chatDialog'), drafts = new Map();
  let current, draft, sending = false, older = [], more = false, loading = false;

  const studio = initWorkspace(targetRevision);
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
    const updated = changed || last?.ID !== latest(current)?.ID || last?.State !== latest(current)?.State;
    const previous = current?.Conversation?.Turns || [];
    current = v;
    if (changed) {
      older = [];
      draft = drafts.get(v.Thread);
      if (!draft) {
        draft = {client:last?.Harness || (c.Paths.codex || !c.Paths.claude ? 'codex' : 'claude'),
          models:{...c.Models},pin:c.Pin,text:''};
        drafts.set(v.Thread,draft);
      }
      input.value = draft.text;
      model.value = draft.models[draft.client] || '';
    }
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
        const hint = t.State === 'failed' ? ' Check the CLI version, model and sign-in in Terminal.' : '';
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
    const running = last?.State === 'running';
    const job = current.Runs?.find(r => r.Stage === 'chat' && r.Thread === current.Thread && activeRun(r));
    const occupied = current.Runs?.some(r => r.Agent === client && activeRun(r));
    for (const [name,b] of Object.entries(routes)) {
      b.disabled = sending || !c.Paths[name];
      b.title = c.Paths[name] || `${names[name]} not found outside this project`;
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
    $('chatSwitchText').textContent = `Next reply via ${names[client]}. Sending shares Mira’s profile${draft.pin ? ', your pin' : ''} and ${c.Included * 2} prior messages${draft.revision ? ' plus the selected source' : ''} with this provider.`;
    $('chatUndo').hidden = !last || !c.Paths[last.Harness];
    $('chatUndo').onclick = () => routes[last.Harness].click();
    $('chatPreview').disabled = running || sending;
    $('chatPreview').textContent = `View context · ${c.Included * 2} prior messages`;
    $('chatScope').textContent = (c.Omitted && !running ? 'Some turns omitted. ' : '') + `No tools · ${names[client]} · Provider charges may apply`;
    $('chatSend').hidden = running && !!job;
    $('chatStop').hidden = !running || !job;
    $('chatStop').disabled = job?.State !== 'running';
    $('chatStop').onclick = () => mark('stopRun',{Token:job.ID},'Stop requested.');
    let issue = '';
    if (!c.Paths[client]) issue = `${names[client]} not found. Choose an installed CLI or launch GhostPlex from a Terminal where the CLI is on PATH.`;
    else if (running && !job) issue = 'Waiting for a run in another window.';
    else if (!running && occupied) issue = 'This CLI is busy with another run.';
    else if (new TextEncoder().encode(input.value).length > 32768) issue = 'Shorten the message to 32 KiB or less.';
    $('chatIssue').hidden = !issue;
    $('chatIssue').textContent = issue;
    $('chatSend').disabled = !!issue || running || sending || !input.value.trim();
  }
  for (const [name,b] of Object.entries(routes)) {
    b.prepend(avatar(name));
    b.onclick = () => {
      draft.client = name;
      model.value = draft.models[name] || '';
      controls();
      input.focus();
    };
  }
  input.oninput = () => { draft.text = input.value; controls(); };
  model.oninput = () => { draft.models[draft.client] = model.value; };
  function request() {
    return {Thread:current.Thread,Base:latest(current)?.ID || 0,Client:draft.client,Model:model.value.trim(),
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
      $('chatPath').textContent = literal(`${args.Token || 'CLI unavailable'} · ${args.Model || 'CLI default'}`);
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
