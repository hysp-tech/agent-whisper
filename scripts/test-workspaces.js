// Run by test-artifacts.swift against the bundled WebKit UI with a local fake bridge.
async function testWorkspaces(check) {
  const items = [{ID:'left',Name:'Notes',Version:1,Harness:'claude',Memory:'Reviewed note',Folder:''},
    {ID:'right',Name:'Design',Version:4,Harness:'cursor',Folder:''}];
  const turns = [{ID:1,Question:'Example',Answer:'```html\n<h1>Demo</h1>\n```',Harness:'claude',State:'completed'}];
  const view = id => ({WorkspaceID:id,Project:items.find(w=>w.ID===id).Name,Workspaces:items.map(w=>w.ID===id?{...w}:{...w,Memory:'',Instructions:''}),
    Inbox:{Filter:'',New:0},Thread:moved?.Destination===id?moved.NewThread:'main',
    Threads:[...(moved?.Destination===id?[{Name:moved.NewThread,Head:0,Seen:0}]:[]),{Name:'main',Description:'',Head:0,Seen:0},{Name:'other',Head:0,Seen:0}],Pending:0,
    Conversation:{Turns:id==='left'?turns:[],Paths:{codex:'codex',claude:'claude',cursor:'cursor-agent'},Models:{},Pin:'',Included:0}});
  let active='left', preview, saved, sent, moved;
  call = async (action,args)=>{
    if (action==='switchWorkspace') {active=args.Destination;return view(active);}
    if (action==='snapshot') return view(active);
    if (action==='chatPanel') return;
    if (action==='chatPreview') {preview=args;return 'Preview';}
    if (action==='chatSend') {sent=args;return;}
    if (action==='searchWorkspace') return {other:true};
    if (action==='createWorkspace') {saved=args;items.push({...args.Workspace,ID:'created',Version:1});return 'created';}
    if (action==='readWorkspace') return {...items.find(w=>w.ID===args.Destination)};
    if (action==='editWorkspace') {
      const w=items.find(w=>w.ID===args.Destination);
      check(w.Version===args.WorkspaceVersion,'workspace edit version');
      Object.assign(w,args.Workspace,{Version:w.Version+1}); return;
    }
    if (action==='transferChat') {moved=args;return;}
    throw Error('Unexpected '+action);
  };
  const row = id => document.querySelector(`[data-space="${id}"] button`);
  state=undefined; thread='main'; page='chat'; await refresh(true);
  check(row('left') && !$('spaceThreads').hidden && !$('addWorkspace').disabled,'active workspace tree');
  row('left').click(); check($('spaceThreads').hidden,'collapse active'); row('left').click();
  $('chatTurns').querySelector('.openArtifact').click();
  check(!$('studio').hidden,'first space has preview');
  $('chatInput').value='Only in Notes'; $('chatInput').oninput();
  $('includeMemory').checked=true;
  await $('chatPreview').onclick(); $('chatClose').click();
  check(preview.WorkspaceVersion===1 && preview.IncludeMemory,'explicit note preview');
  await row('right').onclick();
  check(state.WorkspaceID==='right' && !$('chatInput').value && $('studio').hidden && !$('includeMemory').checked && $('memoryChoice').hidden,'same thread ID isolation');
  check($('chatCursor').getAttribute('aria-pressed')==='true','workspace harness');
  $('spaceSearch').value='unusual';$('spaceSearch').oninput();
  await new Promise(resolve=>setTimeout(resolve,300));
  check(document.querySelector('[data-thread="main"]').hidden && !document.querySelector('[data-thread="other"]').hidden,'local message search');
  await row('left').onclick();
  check($('chatInput').value==='Only in Notes' && !$('includeMemory').checked && !$('spaceSearch').value,'restore draft but not memory consent');
  $('includeMemory').checked=true; await $('chatSend').onclick();
  check(sent.IncludeMemory && !$('includeMemory').checked,'one-reply consent');
  $('addWorkspace').click(); check($('spaceDialog').open && $('saveSpace').disabled,'create workspace');
  $('spaceName').value='New'; $('spaceName').dispatchEvent(new Event('input',{bubbles:true}));
  await $('saveSpace').onclick();
  check(saved.Workspace.Name==='New' && !saved.Token && !saved.Workspace.Memory && active==='created' && state.WorkspaceID==='created','name only creation');
  await document.querySelector('[data-space="left"] .moreSpace').onclick();
  check($('spaceMemory').value==='Reviewed note','load inactive notes before editing');
  $('spaceName').value='Renamed'; await $('saveSpace').onclick();
  check(items[0].Name==='Renamed' && items[0].Memory==='Reviewed note' && active==='created','inactive rename preserves notes');
  await row('left').onclick();
  [...$('chatTurns').querySelectorAll('button')].find(b=>b.textContent.startsWith('Save to memory')).click();
  check($('spaceMemory').value.startsWith('Reviewed note') && $('spaceMemory').value.includes('Demo'),'review memory excerpt');
  $('cancelSpace').click();
  document.querySelector('[data-thread="main"]').dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:80,clientY:100}));
  const actions=[...$('threadMenu').querySelectorAll('button')];
  check(actions.some(b=>b.textContent.startsWith('Duplicate private chat')),'duplicate on thread menu');
  actions.find(b=>b.textContent.startsWith('Move private chat')).click();
  await new Promise(resolve=>setTimeout(resolve,20));
  check($('transferDialog').open && $('transferSpace').value==='right' && ![...$('transferSpace').options].some(o=>o.value==='left'),'move excludes current workspace');
  $('transferName').value='Design copy'; $('transferName').oninput(); await $('saveTransfer').onclick();
  check(moved?.Mode==='move' && moved.Thread==='main' && moved.Base===1 && moved.NewThread==='design-copy','move reviewed private chat');
  check(active==='right' && state.Thread==='design-copy' && thread==='design-copy','open transferred chat');
}
