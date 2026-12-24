'use strict';

// A lookup is explicit. Cache only normalized choices, in this window, and
// never let a late response overwrite another picker or a manual edit.
function initCatalog() {
  const dialog = $('modelDialog'), search = $('modelSearch'), results = $('modelResults');
  const status = $('modelStatus'), reload = $('modelRefresh'), cache = new Map();
  let name, path, chosen, select, choices, lookup;
  function cached(client, executable) {
    const item = cache.get(client);
    return item?.path === executable && item?.expires > Date.now() ? item.choices : null;
  }
  function stop() {
    const previous = lookup;
    lookup = null;
    if (previous?.Token) call('cancelCatalog',previous).catch(() => {});
  }
  function pick(m) {
    dialog.close();
    select(m);
  }
  function render() {
    if (!choices) return;
    const words = search.value.trim().toLowerCase().split(/\s+/);
    const matches = choices.filter(m => {
      const key = `${m.ID} ${m.Label}`.toLowerCase();
      return words.every(word => key.includes(word));
    });
    const source = name === 'codex' ? 'bundled models · Access depends on your account' : `models · ${harnessNames[name]}`;
    status.textContent = matches.length ? `${matches.length} of ${choices.length} ${source}` : 'No matches. Try another name or enter a model ID in Profiles.';
    const rows = matches.map(m => {
      const row = button(null,() => pick(m),'row');
      const text = el('span');
      text.append(el('strong','',m.Label),el('small','',m.ID));
      row.append(text);
      if (m.ID === chosen) {
        row.setAttribute('aria-current','true');
        row.append(el('span','badge end','Selected'));
      } else if (m.Efforts?.length) {
        row.append(el('small','end',`${m.Efforts.length} effort levels`));
      }
      return row;
    });
    results.replaceChildren(...rows);
    results.scrollTop = 0;
  }
  search.oninput = render;
  dialog.onkeydown = event => {
    if (event.isComposing) return;
    const target = event.target;
    if (target === search && event.key === 'Enter') {
      event.preventDefault(); results.firstElementChild?.click();
    } else if (target === search && event.key === 'ArrowDown') {
      event.preventDefault(); results.firstElementChild?.focus();
    } else if (target.parentElement === results && ['ArrowDown','ArrowUp'].includes(event.key)) {
      event.preventDefault();
      if (event.key === 'ArrowDown') target.nextElementSibling?.focus();
      else (target.previousElementSibling || search).focus();
    }
  };
  async function load() {
    const run = lookup = {};
    cache.delete(name);
    choices = null;
    results.replaceChildren();
    reload.disabled = true;
    status.textContent = `Looking up models with ${harnessNames[name]}…`;
    try {
      run.Token = await call('startCatalog',{Client:name,Token:path});
      if (lookup !== run) return void call('cancelCatalog',run).catch(() => {});
      while (lookup === run) {
        await new Promise(resolve => setTimeout(resolve,150));
        if (lookup !== run) return;
        const list = await call('readCatalog',run);
        if (lookup !== run) return;
        if (!list) continue;
        choices = list;
        cache.set(name,{choices,path,expires:Date.now()+300000});
        render();
        return;
      }
    } catch(e) {
      if (lookup === run) status.textContent = literal(e.message);
    } finally {
      if (lookup === run) { lookup = null; reload.disabled = false; }
    }
  }
  reload.onclick = load;
  dialog.oncancel = stop;
  $('modelCancel').onclick = () => { stop(); dialog.close(); };
  $('modelDefault').onclick = () => { stop(); pick({ID:''}); };
  return {
    find: (client,executable,id) => cached(client,executable)?.find(m => m.ID === id),
    open(client,executable,current,onPick) {
      name = client; path = executable; chosen = current; select = onPick;
      $('modelTitle').replaceChildren(avatar(name),document.createTextNode(harnessNames[name]+' models'));
      search.value = '';
      reload.disabled = false;
      dialog.showModal();
      search.focus();
      choices = cached(name,path);
      if (choices) render(); else load();
    }
  };
}
