'use strict';

// The target is always the row that opened the menu, not the foreground chat,
// board filter or handoff. Keep its settings version and seen boundary pinned.
function initThreadMenu() {
  const menu = $('threadMenu');
  let trigger;
  function close(restore = true) {
    if (!trigger) return;
    const previous = trigger;
    trigger = null;
    previous.setAttribute('aria-expanded','false');
    menu.hidden = true;
    menu.replaceChildren();
    if (restore) previous.focus({preventScroll:true});
  }
  function open(more,t,event) {
    const toggle = trigger === more && !event;
    close(false);
    if (toggle || busy) return;
    trigger = more;
    more.setAttribute('aria-expanded','true');
    const name = t.Name, tag = '#'+name;
    const target = {Thread:name,Threads:state.Threads,Agents:state.Agents};
    const settings = ({Pinned,Archived},message) => mark('editThread',{Thread:name,Settings:{
      DisplayName:t.DisplayName,Description:t.Description,Version:t.Version,Pinned,Archived
    }},message);
    menu.setAttribute('aria-label','Actions for '+tag);
    const heading = el('div','row');
    heading.append(el('strong','',tag),el('span','rev end','r'+t.Head));
    menu.append(heading);
    function item(label,path,run) {
      const b = button(label,() => { close(); run(); },'row');
      b.setAttribute('role','menuitem');
      b.tabIndex = -1;
      const icon = document.createElementNS('http://www.w3.org/2000/svg','svg');
      icon.setAttribute('viewBox','0 0 20 20');
      icon.setAttribute('aria-hidden','true');
      const line = document.createElementNS(icon.namespaceURI,'path');
      line.setAttribute('d',path);
      icon.append(line);
      b.prepend(icon);
      menu.append(b);
    }
    item('Open private chat','M3 3h14v11H8l-5 3zM7 8h6',() => chat.open(name));
    item('Open shared context','M7 3 5 17M15 3l-2 14M3 7h14M2 13h14',() => navigate(name));
    menu.append(el('hr'));
    if (!t.Archived) item(t.Pinned ? 'Unpin' : 'Pin to top','m10 2 2 5 5 .5-4 3.5 1 6-4-3-4 3 1-6-4-3.5L8 7Z',
      () => settings({Pinned:!t.Pinned,Archived:false},`${t.Pinned ? 'Unpinned' : 'Pinned'} ${tag}.`));
    if (t.Head > t.Seen) item('Mark seen through r'+t.Head,'m3 10 4 4L17 4',
      () => mark('seen',{Through:{[name]:t.Head}},`Marked ${tag} seen through r${t.Head}.`));
    item('Rename & settings…','M3 13 14 2l4 4L7 17H3zM11 5l4 4',() => threadDialog('editThread',target));
    if (state.WorkspaceID) {
      item('Duplicate private chat…','M7 7h10v10H7zM4 13H2V2h11v2',()=>spaces.transfer(t,'copy'));
      item('Move private chat…','M2 10h15m-6-6 6 6-6 6',()=>spaces.transfer(t,'move'));
    }
    item('Copy thread ID','M7 7h10v10H7zM4 13H2V2h11v2',() => {
      const copied = copyText(document.body,name);
      more.focus({preventScroll:true});
      notify(copied ? `Copied thread ID: ${name}` : `Could not copy. Thread ID: ${name}`);
    });
    menu.append(el('hr'));
    item('Draft a post…','M4 3h12v14H4zM7 7h6M7 10h6M7 13h3',() => threadDialog('post',target));
    item('Assign work…','M2 9 18 2l-7 16-2-7zM9 11l9-9',() => compose({thread:name}));
    if (t.Head) item('Branch from posts…','M5 6v8M5 12q10 0 10-6M3 4a2 2 0 1 0 4 0 2 2 0 1 0-4 0M3 16a2 2 0 1 0 4 0 2 2 0 1 0-4 0M13 4a2 2 0 1 0 4 0 2 2 0 1 0-4 0',
      () => branchFromThread(t));
    item('Manage Follow…','M3 14h14l-2-3V8a5 5 0 0 0-10 0v3zM8 17h4',() => threadDialog('subscriptions',target));
    if (name !== 'main') {
      menu.append(el('hr'));
      if (t.Archived) item('Restore thread','M4 9a6.5 6.5 0 1 1 1 5M4 4v5h5',
        () => settings({Pinned:false,Archived:false},`Restored ${tag}.`));
      else item(t.Pinned ? 'Unpin & archive' : 'Archive thread','M2 3h16v4H2zM4 7v10h12V7M8 11h4',
        () => settings({Pinned:false,Archived:true},`Archived ${tag}. Restore it from Archived. Follow is unchanged.`));
    }
    menu.hidden = false;
    const rect = more.getBoundingClientRect();
    const x = event ? event.clientX : rect.right+5, y = event ? event.clientY : rect.top;
    menu.style.left = Math.max(8,Math.min(x,innerWidth-menu.offsetWidth-8))+'px';
    menu.style.top = Math.max(8,Math.min(y,innerHeight-menu.offsetHeight-8))+'px';
    menu.scrollTop = 0;
    menu.querySelector('button').focus({preventScroll:true});
  }
  menu.onkeydown = e => {
    if (e.key === 'Tab') return close();
    if (e.key === 'Escape') { e.preventDefault(); close(); return; }
    const items = [...menu.querySelectorAll('button')], i = items.indexOf(document.activeElement);
    const next = {ArrowDown:i+1,ArrowUp:i-1,Home:0,End:items.length-1}[e.key];
    if (typeof next !== 'number') return;
    e.preventDefault();
    items[(next+items.length)%items.length].focus();
  };
  menu.oncontextmenu = e => e.preventDefault();
  document.addEventListener('pointerdown',e => {
    if (trigger && !menu.contains(e.target) && !trigger.contains(e.target)) close(false);
  },true);
  document.addEventListener('focusin',e => {
    if (trigger && e.target !== trigger && !menu.contains(e.target)) close(false);
  });
  window.addEventListener('blur',() => close(false));
  window.addEventListener('resize',() => close());
  document.querySelector('nav .scroll').addEventListener('scroll',() => close(false));

  function row(t,b) {
    const container = el('div','threadRow');
    const more = button('•••',() => open(more,t),'threadMore');
    more.title = `Actions for #${t.Name}`;
    more.setAttribute('aria-label',more.title);
    more.setAttribute('aria-haspopup','menu');
    more.setAttribute('aria-controls',menu.id);
    more.setAttribute('aria-expanded','false');
    container.append(b,more);
    container.oncontextmenu = e => {
      e.preventDefault();
      open(more,t,e.clientX || e.clientY ? e : null);
    };
    container.onkeydown = e => {
      if (e.key === 'ContextMenu' || (e.shiftKey && e.key === 'F10')) {
        e.preventDefault();
        open(more,t);
      }
    };
    return container;
  }
  return {row,close};
}

async function branchFromThread(t) {
  if (busy) return;
  busy = true;
  let v;
  try {
    // Fetch only the shared timeline, even when a private chat is on screen.
    v = await call('snapshot',{Thread:t.Name,Before:t.Head+1});
  } catch (e) { notify(e.message); return; }
  finally { busy = false; }
  if (!v.Entries?.length) return notify('No published posts to branch from.');
  threadDialog('branch',v);
}
