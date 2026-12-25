'use strict';

// Identity comes from the private turn and the card's position, never from a
// title supplied by Mira. Only explicit revision requests join two versions.
const artifactKey = ref => `${ref.Turn}:${ref.Block}`;
function artifactType(lang,source) {
  if (embeddedImage(source.trim()) && /^(image|png|jpg|jpeg|webp|gif|svg|avif)?$/.test(lang)) return 'image';
  if (lang === 'image') return 'text';
  const alias = new Map([['htm','html'],['md','markdown'],['js','javascript'],['ts','typescript'],['py','python'],['python3','python'],['txt','text']]);
  return /^[a-z0-9_+#.-]{1,40}$/.test(lang) ? alias.get(lang) || lang : 'text';
}

function artifactTitle(a) {
  const title = a.Language === 'html' ? a.Source.match(/<title\b[^>]*>([^<]+)/i)?.[1] :
    a.Language === 'markdown' ? a.Source.match(/^#+\s+(.+)$/m)?.[1] : a.alt;
  return (title || a.turn.Question).trim().replace(/\s+/g,' ').slice(0,70) || 'Untitled';
}

function artifactExport(a) {
  const extensions = new Map(Object.entries({html:'html',markdown:'md',svg:'svg',javascript:'js',typescript:'ts',python:'py',
    'c++':'cpp','c#':'cs',rust:'rs',ruby:'rb',kotlin:'kt',yaml:'yaml',bash:'sh',shell:'sh'}));
  let ext = extensions.get(a.Language) || (/^(go|java|css|json|jsx|tsx|xml|swift|rs|rb|toml|sql|sh|c|cpp|h|php|csv|diff|vue|yml|lua|m|r)$/.test(a.Language) ? a.Language : 'txt');
  let source = a.Source, encoding = 'utf8';
  if (a.Language === 'image') {
    const data = source.trim(), comma = data.indexOf(','), header = data.slice(0,comma).toLowerCase();
    ext = header.split(/[;+]/)[0].slice('data:image/'.length);
    source = data.slice(comma+1);
    if (header.endsWith(';base64')) encoding = 'base64';
    else source = decodeURIComponent(source);
  }
  const title = a.title.toLowerCase().replace(/[^a-z0-9]+/g,'-').slice(0,50).replace(/^-|-$/g,'') || 'artifact';
  return {name:`${title}-v${a.version}.${ext}`,source,encoding};
}

// Line diff. Trim common ends and cap both the LCS matrix and DOM size: a
// generated file can have many thousands of very short lines.
function compareSource(from,to) {
  if (from === to) return el('p','empty','No changes to the source.');
  const a = from.split('\n'), b = to.split('\n');
  let start = 0, end = 0;
  while (start < a.length && a[start] === b[start]) start++;
  while (end < Math.min(a.length,b.length)-start && a[a.length-end-1] === b[b.length-end-1]) end++;
  const n = a.length-start-end, m = b.length-start-end, output = el('pre','sourceDiff');
  const add = (kind,lines) => {
    if (!lines.length) return;
    const sign = kind === 'added' ? '+ ' : kind === 'removed' ? '− ' : '  ';
    output.append(el('span',kind,sign+lines.join('\n'+sign)+'\n'));
  };
  add('',a.slice(Math.max(0,start-3),start));
  if (n*m > 300000 || n+m > 2400) {
    add('removed',a.slice(start,start+n));
    add('added',b.slice(start,start+m));
  } else {
    const lengths = Array.from({length:n+1},()=>new Uint16Array(m+1));
    for (let i=n-1;i>=0;i--) for (let j=m-1;j>=0;j--) {
      lengths[i][j] = a[start+i] === b[start+j] ? 1+lengths[i+1][j+1] : Math.max(lengths[i+1][j],lengths[i][j+1]);
    }
    let i=0, j=0;
    while (i<n || j<m) {
      if (i<n && j<m && a[start+i] === b[start+j]) { add('',[a[start+i++]]); j++; }
      else if (j===m || (i<n && lengths[i+1][j] >= lengths[i][j+1])) add('removed',[a[start+i++]]);
      else add('added',[b[start+j++]]);
    }
  }
  add('',a.slice(a.length-end,a.length-end+3));
  return output;
}

function initWorkspace(revise,reviewPython) {
  const panel = $('studio'), divider = $('studioDivider'), area = $('workspace');
  const file = $('studioFile'), version = $('studioVersion'), base = $('diffBase');
  const view = $('studioView'), diff = $('studioDiff'), toggle = $('openStudio');
  let owner, ownerSpace, settings, before, selected, generation = 0;
  let items = new Map(), groups = [], extras = new Map(), visible = [];
  const pick = key => items.get(key);
  const persist = () => call('chatPanel',{Thread:owner,Panel:settings},ownerSpace).catch(e=>notify(e.message));

  function addRun(card,a) {
    if (!reviewPython || a.Language !== 'python') return;
    const run = button(state?.Conversation?.Tools?.Python ? '▷ Run Python…' : 'Enable Python…',()=>reviewPython(a),'runPython');
    run.title = 'Review this block before running it locally';
    card.querySelector('.artifactBar').append(run);
  }

  function collect(turn,inline) {
    const cards = [];
    const reply = renderReply(turn.Answer,(lang,Source,alt) => {
      const ref = {Turn:turn.ID,Block:cards.length};
      const a = {...ref,turn,lang,alt,Source,Language:artifactType(lang,Source),key:artifactKey(ref)};
      cards.push(a);
      if (!inline) return el('span');
      const card = artifact(lang,Source,alt);
      addRun(card,a);
      const open = button('Workspace ↗',()=>openCard(a),'openArtifact');
      open.title = 'Open in workspace';
      const bar = card.querySelector('.artifactBar');
      a.caption = el('span','artifactCaption');
      bar.append(a.caption,open);
      a.open = open;
      return card;
    });
    return {reply,cards};
  }

  function index() {
    items = new Map();
    groups = [];
    let linked;
    for (const a of [...extras.values(),...visible].sort((a,b)=>a.Turn-b.Turn || a.Block-b.Block)) {
      if (items.has(a.key)) continue;
      const r = a.turn.Revision;
      const parent = r && r.Language === a.Language && linked !== a.Turn && pick(artifactKey(r));
      if (parent) linked = a.Turn;
      const group = parent ? parent.group : [];
      if (!parent) groups.push(group);
      a.group = group;
      a.parent = parent || null;
      a.title = parent ? parent.title : artifactTitle(a);
      a.version = group.push(a);
      items.set(a.key,a);
    }
    toggle.hidden = !groups.length;
    toggle.textContent = `Artifacts · ${groups.length}`;
  }

  function compare(on) {
    $('compare').setAttribute('aria-pressed',on);
    diff.hidden = !on;
    view.hidden = on;
    if (!on) { $('diffLines').replaceChildren(); return; }
    const a = pick(selected);
    base.replaceChildren(...a.group.filter(b=>b!==a).map(b=>new Option(`v${b.version} · ${stamp(b.turn.Started)}`,b.key)));
    base.value = (a.parent || a.group.at(-1)).key;
    $('diffTo').textContent = `→ v${a.version}`;
    base.onchange();
  }
  base.onchange = () => {
    $('diffLines').replaceChildren(compareSource(pick(base.value).Source,pick(selected).Source));
    $('diffLines').scrollTop = 0;
  };
  $('compare').onclick = () => compare(diff.hidden);

  function show(a) {
    const open = !!a;
    panel.hidden = divider.hidden = !open;
    area.classList.toggle('split',open);
    toggle.setAttribute('aria-expanded',open);
    for (const c of visible) {
      c.caption.textContent = literal(c.title);
      c.open.textContent = c.key === a?.key ? `Viewing v${c.version}` : open ? `Open v${c.version} ↗` : 'Workspace ↗';
      c.open.disabled = c.key === a?.key;
      c.open.setAttribute('aria-pressed',c.key === a?.key);
    }
    if (!open) {
      selected = null;
      view.replaceChildren();
      compare(false);
      return;
    }
    size(settings.Width);
    const counts = new Map();
    file.replaceChildren(...groups.map(([first])=>{
      const label = `${first.title} · ${first.Language}`;
      const count = (counts.get(label) || 0)+1;
      counts.set(label,count);
      return new Option(literal(count === 1 ? label : `${label} (${count})`),first.key);
    }));
    file.value = a.group[0].key;
    file.title = literal(a.title);
    version.replaceChildren(...a.group.map(b=>new Option(`v${b.version}`,b.key)));
    version.value = a.key;
    version.disabled = a.group.length === 1;
    $('compare').disabled = version.disabled;
    const provider = harnessNames[a.turn.Harness] || a.turn.Harness;
    const fork = a.parent && a.parent.version !== a.version-1 ? ` · from v${a.parent.version}` : '';
    $('studioOrigin').textContent = `${provider} · ${stamp(a.turn.Started)}${fork}`;
    // Polls, sends and harness switches must leave the live preview alone.
    if (selected !== a.key) {
      selected = a.key;
      compare(false);
      const card = artifact(a.lang,a.Source,a.alt,'workspace');
      addRun(card,a);
      view.replaceChildren(card);
    } else if (!diff.hidden && base.options.length !== a.group.length-1) compare(true);
  }

  // Restore older versions without replaying them to the CLI or loading
  // unrelated history into the timeline. Ignore stale responses after a switch.
  async function restoreFamily(id) {
    const ticket = ++generation;
    if (!before) return;
    let cursor = before;
    try {
      while (cursor > 0) {
        const page = await call('chatFamily',{Thread:owner,ID:id,Before:cursor},ownerSpace);
        if (ticket !== generation || !page?.length) break;
        for (const turn of page) {
          for (const a of collect(turn,false).cards) extras.set(a.key,a);
        }
        cursor = page.at(-1).ID;
      }
      if (ticket !== generation) return;
      index();
      if (settings.Open) show(pick(artifactKey(settings)));
    } catch(e) { if (ticket === generation) notify(e.message); }
  }
  function openCard(a) {
    settings = {Turn:a.Turn,Block:a.Block,Width:settings.Width,Open:true};
    show(a);
    persist();
    restoreFamily(a.Turn);
  }
  function close() {
    generation++;
    settings.Open = false;
    show(null);
    persist();
  }
  $('closeStudio').onclick = close;
  toggle.onclick = () => selected ? close() : openCard(pick(artifactKey(settings)) || visible.at(-1) || groups.at(-1).at(-1));
  file.onchange = () => openCard(pick(file.value).group.at(-1));
  version.onchange = () => openCard(pick(version.value));
  $('revise').onclick = () => revise(pick(selected));
  $('saveArtifact').onclick = async () => {
    try {
      const saved = await window.webkit.messageHandlers.saveArtifact.postMessage(artifactExport(pick(selected)));
      if (saved) notify('Artifact saved.');
    } catch(e) { notify('Could not save artifact: '+e.message); }
  };

  function sync(threadName,conversation,cards,oldest,follow,space) {
    const changed = owner !== threadName || ownerSpace !== space;
    generation++;
    if (changed) {
      owner = threadName;
      ownerSpace = space;
      extras.clear();
      show(null);
      settings = {...(conversation.Panel || {Open:false,Width:52})};
    }
    // Keep the selected family mounted when it rolls off the newest page.
    if (!changed && oldest && selected) {
      for (const a of pick(selected).group) {
        if (a.Turn < oldest && !extras.has(a.key)) {
          const {turn,Source,Language,lang,alt,key,Turn,Block} = a;
          extras.set(key,{turn,Source,Language,lang,alt,key,Turn,Block});
        }
      }
    }
    before = oldest;
    visible = cards;
    for (const a of cards) extras.delete(a.key);
    index();
    if (follow) {
      const result = cards.find(a=>a.Turn === follow.ID && a.Language === follow.Revision.Language);
      if (!result) notify('Mira didn’t return a matching artifact. The original is unchanged.');
      else if (settings.Open && artifactKey(settings) === artifactKey(follow.Revision)) return openCard(result);
    }
    show(settings.Open && pick(artifactKey(settings)));
    if (settings.Turn && before && (settings.Open || !pick(artifactKey(settings)))) restoreFamily(settings.Turn);
  }
  function size(width) {
    const space = area.clientWidth-10;
    const min = Math.max(15,Math.ceil(32200/space)), max = Math.min(85,Math.floor(100-36500/space));
    const value = Math.min(max,Math.max(min,Math.round(width)));
    panel.style.flexBasis = Math.round(value*space/100)+'px';
    divider.setAttribute('aria-valuemin',min);
    divider.setAttribute('aria-valuemax',max);
    divider.setAttribute('aria-valuenow',value);
    return value;
  }
  new ResizeObserver(()=>{ if (selected && area.clientWidth) size(settings.Width); }).observe(area);
  divider.onpointerdown = e => {
    if (e.button !== 0) return;
    divider.setPointerCapture(e.pointerId);
    area.classList.add('dragging');
  };
  divider.onpointermove = e => {
    if (!divider.hasPointerCapture(e.pointerId)) return;
    settings.Width = size(100*(area.getBoundingClientRect().right-e.clientX-5)/(area.clientWidth-10));
  };
  divider.onlostpointercapture = () => { area.classList.remove('dragging'); persist(); };
  divider.onkeydown = e => {
    if (!['ArrowLeft','ArrowRight'].includes(e.key)) return;
    e.preventDefault();
    settings.Width = size(+divider.getAttribute('aria-valuenow')+(e.key==='ArrowLeft' ? 3 : -3));
    persist();
  };
  return {collect,sync,lookup:ref=>pick(artifactKey(ref))};
}
