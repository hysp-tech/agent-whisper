'use strict';

function activeWorkspace(v) {
  return v?.Workspaces?.find(w => w.ID === v.WorkspaceID);
}

function initWorkspaces() {
  const tree = $('spaceThreads'), search = $('spaceSearch'), lastThread = new Map();
  const dialog = $('spaceDialog'), transferDialog = $('transferDialog');
  let collapsed = false, hits = new Set(), timer, queryID = 0;

  function filterThreads() {
    const q = search.value.trim().toLowerCase();
    let count = 0, archived = 0;
    for (const row of tree.querySelectorAll('.threadRow')) {
      row.hidden = !!q && !row.firstChild.title.toLowerCase().includes(q) && !hits.has(row.dataset.thread);
      if (row.hidden) continue;
      count++;
      if (row.parentElement === $('archivedThreads')) archived++;
    }
    $('archive').hidden = !archived;
    if (q && archived) $('archive').open = true;
    $('spaceMatches').hidden = !q;
    $('spaceMatches').textContent = count ? `${count} matching thread${count===1?'':'s'}` : 'No matching threads';
  }
  search.oninput = () => {
    clearTimeout(timer);
    const id = ++queryID, q = search.value.trim();
    hits.clear();
    filterThreads();
    if (!q) return;
    $('spaceMatches').textContent = 'Searching…';
    timer = setTimeout(async () => {
      try {
        const names = await call('searchWorkspace',{Text:q});
        if (id !== queryID) return;
        hits = new Set(Object.keys(names));
        filterThreads();
      } catch (e) { if (id===queryID) $('spaceMatches').textContent = e.message; }
    },220);
  };

  async function switchTo(id, name, saved = '') {
    if (busy || chat.sending()) return notify('Finish the current request first.');
    if (id === state.WorkspaceID) return chat.open(name);
    busy = true;
    threadMenu.close(false);
    ++sequence; polling = false;
    const nav = document.querySelector('nav'), main = document.querySelector('main');
    nav.inert = main.inert = true;
    try {
      const v = await call('switchWorkspace',{Destination:id,Thread:name || lastThread.get(id) || ''});
      lastThread.set(state.WorkspaceID,thread);
      state = undefined;
      page = 'chat'; thread = v.Thread; target = exchange = 0;
      filter = 'new'; workflowName = '';
      historyPages = [0]; handoffPages = [0]; inboxPages = [0];
      for (const [key] of lanes) boardPages[key] = [0];
      $('boardThread').value = $('boardAgent').value = '';
      $('includeReviewed').checked = $('archive').open = collapsed = false;
      $('notice').hidden = $('error').hidden = true;
      search.value = ''; search.oninput();
      render(v); state = v;
      $('spaceList').querySelector('.spaceRow.selected')?.scrollIntoView({block:'nearest'});
      $('sync').textContent = 'Live';
      $('sync').className = 'end live';
    } catch(e) {
      notify(saved ? `${saved} Could not open workspace: ${e.message}` : e.message);
      await refresh(true);
    } finally { nav.inert = main.inert = busy = false; }
  }

  function renderList(v) {
    if (!v.Workspaces) return;
    $('addWorkspace').disabled = false;
    if (v.WorkspaceID === state?.WorkspaceID && JSON.stringify(v.Workspaces) === JSON.stringify(state.Workspaces)) return;
    const list = $('spaceList'), old = $('oldSpaceList');
    list.replaceChildren(); old.replaceChildren();
    for (const w of v.Workspaces) {
      const selected = w.ID === v.WorkspaceID;
      const row = el('div',selected ? 'row spaceRow selected' : 'row spaceRow');
      row.dataset.space = w.ID;
      const caret = el('span','caret',selected && !collapsed ? '▾' : '▸');
      function toggle() {
        if (w.Archived && !selected) return edit(w);
        if (!selected) return switchTo(w.ID);
        tree.hidden = collapsed = !collapsed;
        caret.textContent = collapsed ? '▸' : '▾';
        open.setAttribute('aria-expanded',!collapsed);
      }
      const open = button(null,toggle,'row');
      open.append(caret,el('span','spaceIcon '+(w.Color || 'violet'),w.Icon || '◈'),el('strong','',w.Name));
      open.title = literal([w.Name,w.Description,w.Folder || 'No linked folder'].filter(Boolean).join(' · '));
      open.setAttribute('aria-expanded',selected && !collapsed);
      const more = button('•••',()=>edit(w),'moreSpace');
      more.title = (w.Archived ? 'Restore or edit ' : 'Workspace settings · ')+literal(w.Name);
      more.setAttribute('aria-label',more.title);
      row.oncontextmenu = e => { e.preventDefault(); edit(w); };
      row.append(open,more);
      (w.Archived && !selected ? old : list).append(row);
      if (selected) { tree.hidden = collapsed; list.append(tree); }
    }
    $('oldSpaces').hidden = !old.childElementCount;
  }

  async function edit(w, excerpt = '') {
    if (busy || !state) return;
    const create = !w, active = w?.ID === state.WorkspaceID;
    if (!create && !active) {
      busy = true;
      try { w = await call('readWorkspace',{Destination:w.ID}); }
      catch (e) { notify(e.message); return; }
      finally { busy = false; }
    }
    const save = $('saveSpace'), name = $('spaceName');
    let picked, icon = w?.Icon || '◈', color = w?.Color || 'violet';
    $('spaceTitle').textContent = create ? 'New workspace' : 'Workspace settings';
    save.textContent = create ? 'Create workspace' : 'Save changes';
    $('spaceError').textContent = '';
    name.value = w?.Name || '';
    $('spaceDescription').value = w?.Description || '';
    $('spaceHarness').value = w?.Harness || '';
    const recipients = new Set(['codex','claude','cursor','gemini','muse']);
    if (w?.Recipient) recipients.add(w.Recipient);
    if (active) for (const a of state.Agents || []) if (a.CanAssign) recipients.add(a.Name);
    $('spaceRecipient').replaceChildren(new Option('Choose each time',''),...[...recipients].map(a=>new Option(displayName(a),a)));
    $('spaceRecipient').value = w?.Recipient || '';
    $('spaceInstructions').value = w?.Instructions || '';
    $('spaceMemory').value = [w?.Memory,excerpt].filter(Boolean).join('\n\n');
    $('spaceResources').hidden = !active;
    $('spaceResources').onclick = () => chat.repos(state,true);
    $('spaceNotes').open = !!excerpt;
    $('spaceDefaults').open = false;
    $('archiveSpaceRow').hidden = $('archiveSpaceHelp').hidden = create || (active && !w.Archived);
    $('archiveSpace').checked = !!w?.Archived;
    $('folderActions').hidden = !create;
    function update() {
      $('spaceFolder').textContent = picked?.path || w?.Folder || (create ? 'Optional. Link a trusted folder to open its existing threads, or leave blank for a chat-only workspace.' : 'No linked folder');
      $('clearFolder').hidden = !picked;
      const size = text => new TextEncoder().encode(text).length;
      const issue = size($('spaceMemory').value)>8192 ? 'Trim memory to 8 KiB.' : size($('spaceInstructions').value)>4096 ? 'Trim instructions to 4 KiB.' : '';
      $('spaceError').textContent = issue;
      save.disabled = !!issue || !name.value.trim() || busy;
    }
    function appearance() {
      for (const b of $('spaceIcons').children) {
        b.setAttribute('aria-pressed',b.textContent===icon);
        b.className = 'spaceIcon '+color;
      }
      for (const b of $('spaceColors').children) b.setAttribute('aria-pressed',b.title===color);
    }
    $('spaceIcons').replaceChildren(...['◈','✦','⌂','◎','✎','☕','⚑','◇'].map(i=>button(i,()=>{icon=i;appearance();})));
    $('spaceColors').replaceChildren(...['violet','blue','green','rose','amber'].map(c=>{
      const b = button('●',()=>{color=c;appearance();},'spaceIcon '+c);
      b.title = c; b.setAttribute('aria-label',c); return b;
    }));
    appearance();
    $('pickFolder').onclick = async () => {
      try {
        const result = await window.webkit.messageHandlers.chooseFolder.postMessage('');
        if (!result) return;
        picked = result;
        if (!name.value.trim()) name.value = picked.path.split('/').pop().slice(0,80);
        update();
      } catch(e) { $('spaceError').textContent = e.message; }
    };
    $('clearFolder').onclick = () => { picked = null; update(); };
    dialog.oninput = update;
    save.onclick = async () => {
      if (busy || save.disabled) return;
      const settings = {Name:name.value.trim(),Icon:icon,Color:color,Description:$('spaceDescription').value.trim(),
        Harness:$('spaceHarness').value,Recipient:$('spaceRecipient').value,Instructions:$('spaceInstructions').value,
        Memory:$('spaceMemory').value,Archived:$('archiveSpace').checked};
      busy = dialog.inert = true;
      let id;
      try {
        id = await call(create ? 'createWorkspace' : 'editWorkspace',{Workspace:settings,Destination:w?.ID,WorkspaceVersion:w?.Version,Token:picked?.token});
      } catch(e) { $('spaceError').textContent = e.message; return; }
      finally { busy = dialog.inert = false; }
      dialog.close();
      if (create) await switchTo(id, '', 'Workspace created.');
      else await refresh(true);
    };
    update(); dialog.showModal(); dialog.querySelector('.scroll').scrollTop = 0;
    if (excerpt) { $('spaceMemory').focus(); $('spaceMemory').scrollIntoView({block:'center'}); }
    else name.focus();
  }
  $('addWorkspace').onclick = () => edit();
  $('chatNotes').onclick = () => edit(activeWorkspace(state));
  $('cancelSpace').onclick = () => dialog.close();
  $('cancelTransfer').onclick = () => transferDialog.close();
  for (const d of [dialog,transferDialog]) d.oncancel = e => { if (busy) e.preventDefault(); };
  $('spaceName').onkeydown = e => { if (e.key==='Enter' && !e.isComposing && !e.repeat) $('saveSpace').click(); };

  async function transfer(t, mode) {
    const move = mode==='move', destinations = state.Workspaces.filter(w=>!w.Archived && (!move || w.ID!==state.WorkspaceID));
    if (!destinations.length) return notify('Create or restore another workspace first.');
    if (busy || chat.sending()) return;
    if (move && chat.hasDraft(state.WorkspaceID,t.Name)) return notify('Send or clear the unsent message, revision or pin before moving this chat.');
    busy = true;
    let latest;
    try {
      const v = await call('snapshot',{Thread:t.Name,Private:true});
      latest = v.Conversation.Turns?.at(-1);
    } catch(e) { notify(e.message); return; }
    finally { busy = false; }
    if (!latest) return notify('No private messages to transfer. Use Branch from posts for published context.');
    const dest = $('transferSpace'), input = $('transferName'), save = $('saveTransfer');
    $('transferTitle').textContent = `${move?'Move':'Duplicate'} private chat · #${t.Name}`;
    $('transferScope').textContent = move ? 'This removes the saved private chat from the original workspace.' : 'The original conversation stays unchanged.';
    $('transferError').textContent = '';
    dest.replaceChildren(...destinations.map(w=>new Option(`${w.Name}${w.ID===state.WorkspaceID?' (current)':''} · ${w.Folder || w.ID.slice(0,8)}`,w.ID)));
    if (!move) dest.value = state.WorkspaceID;
    input.value = move && t.Name!=='main' ? t.Name : t.Name.slice(0,59)+'-copy';
    save.textContent = move ? 'Move private chat' : 'Duplicate chat';
    let name;
    function update() {
      name = newThreadName(input,$('transferHint'),n=>n==='main' || (dest.value===state.WorkspaceID && state.Threads.some(t=>t.Name===n)));
      save.disabled = !name || !dest.value;
    }
    dest.onchange = input.oninput = update;
    save.onclick = async () => {
      if (busy || save.disabled) return;
      if (move && chat.hasDraft(state.WorkspaceID,t.Name)) { $('transferError').textContent = 'Send or clear your unsent edits before moving.'; return; }
      busy = transferDialog.inert = true;
      try {
        await call('transferChat',{Mode:mode,Thread:t.Name,Destination:dest.value,NewThread:name,Base:latest.ID,
          Settings:{DisplayName:t.DisplayName,Description:t.Description,Version:t.Version}});
      } catch(e) { $('transferError').textContent = e.message; return; }
      finally { busy = transferDialog.inert = false; }
      if (move) {
        chat.forget(state.WorkspaceID,t.Name);
        if (thread===t.Name) thread = 'main';
      }
      transferDialog.close();
      await switchTo(dest.value,name,move ? 'Chat moved.' : 'Chat duplicated.');
    };
    update(); transferDialog.showModal(); input.focus(); input.select();
  }
  return {renderList,filterThreads,transfer,edit};
}
