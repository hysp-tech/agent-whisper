// Loaded by test-artifacts.swift. Keep profile reads/writes in memory.
async function testProfiles(check) {
  const Harnesses = {
    codex:{Examples:['codex-model'],Efforts:['high'],Verbosity:true},
    claude:{Examples:['sonnet'],Efforts:['max'],Budget:true},
    cursor:{Examples:['auto','custom-id'],Efforts:['medium']}
  };
  const Profiles = {}, calls = [];
  const v = {...state,Project:'Example',Thread:'profiles',Threads:[{Name:'profiles',Head:0,Seen:0}],Conversation:{Harnesses,Profiles,
    Paths:{codex:'codex',claude:'claude',cursor:'cursor-agent'},Models:{codex:'legacy'},Pin:'',Included:8,Turns:[]}};
  call = async (action,args) => {
    calls.push({action,...args});
    if (action === 'snapshot') return {...v,Conversation:{...v.Conversation,Profiles:{...Profiles}}};
    if (action === 'saveProfiles') {
      for (const [name,p] of Object.entries(args.Profiles)) Profiles[name] = {...p,Version:p.Version+1};
    } else if (action === 'chatPreview') return 'Preview';
    else if (action !== 'chatSend') throw Error('Unexpected call: '+action);
  };
  const edit = (field,value) => { $(field).value = value; $(field).dispatchEvent(new Event('input')); };
  const tabs = $('profileTabs').children;
  const save = () => $('profileSave').onclick();
  thread = v.Thread;
  await refresh(true);
  check($('chatModel').value==='legacy','restore previous model until configured');
  edit('chatInput','Keep my message');
  edit('chatModel','router:custom');
  check(!$('chatIssue').hidden && $('chatIssue').textContent.includes('custom providers') && !$('chatSend').disabled && $('chatModel').value==='router:custom','warn without rewriting manual IDs');
  edit('chatModel','');
  check($('chatIssue').hidden,'clear provider warning when switching back to default');
  $('chatProfiles').click();
  check($('profileDialog').open && $('profileSave').disabled && !$('verbosityField').hidden && $('budgetField').hidden,'Codex profile');
  $('profileExamples').querySelector('button').click();
  edit('profileEffort','high'); edit('profileVerbosity','low'); edit('profileHistory','2'); edit('profileTimeout','10');
  tabs[1].click();
  check($('verbosityField').hidden && !$('budgetField').hidden && !$('profileEffort').value,'Claude fields');
  edit('profileModel','sonnet'); edit('profileBudget','0');
  tabs[2].click();
  check($('verbosityField').hidden && $('budgetField').hidden,'Cursor fields');
  edit('profileModel','auto'); edit('profileEffort','medium');
  await save();
  check(!$('profileError').hidden && $('profileBudget').value==='0' && !$('budgetField').hidden,'invalid budget retained between tabs');
  edit('profileBudget','3'); await save();
  check(!$('profileError').hidden && $('profileModel').value==='auto' && calls.length===1,'Cursor Auto rejects effort before saving');
  edit('profileModel','custom-id'); await save();
  check(!$('profileDialog').open && calls[1].action==='saveProfiles' && Object.keys(calls[1].Profiles).length===3 &&
    Profiles.codex.Verbosity==='low' && Profiles.claude.Budget===3 && Profiles.cursor.Effort==='medium','one save across tabs');
  check($('chatInput').value==='Keep my message' && $('chatModel').placeholder==='codex-model' && !$('chatModel').value &&
    $('chatPreview').textContent.includes('4 prior messages') && $('chatScope').textContent.includes('10 min'),'profile refresh and route');
  $('chatCursor').click(); edit('chatModel','auto');
  check($('chatSend').disabled && !$('chatIssue').hidden,'explain conflicting model override');
  $('chatCodex').click(); edit('chatModel','once'); $('chatClaude').click();
  check($('chatModel').placeholder==='sonnet' && !$('chatModel').value,'isolated defaults');
  $('chatCodex').click(); await $('chatPreview').onclick();
  check(calls.at(-1).ProfileVersion===1 && calls.at(-1).Model==='once' && $('chatPath').textContent.includes('high effort'),'preview override');
  $('chatClose').click(); await $('chatSend').onclick();
  check(calls.at(-2).action==='chatSend' && calls.at(-2).Model==='once' && !$('chatModel').value && $('chatModel').placeholder==='codex-model','one reply override');
  $('chatProfiles').click(); $('profileReset').click(); $('profileCancel').click(); $('chatProfiles').click();
  check($('profileModel').value==='codex-model' && $('profileSave').disabled,'cancel reset');
  $('profileReset').click(); await save();
  check(Object.keys(calls.at(-2).Profiles).length===1 && Profiles.codex.Version===2 && $('chatModel').placeholder==='CLI default' && !$('chatModel').value,'reset only active tab');

  const catalogCalls = [], rows = $('modelResults').children;
  const waitFor = async (predicate) => {
    for (let n=0; n<60 && !predicate(); n++) await new Promise(resolve => setTimeout(resolve,25));
    check(predicate(),'model lookup timed out');
  };
  let token = 0, resolveLate;
  call = async (action,args) => {
    catalogCalls.push({action,...args});
    if (action === 'startCatalog') return String(++token);
    if (action === 'cancelCatalog') return;
    if (action !== 'readCatalog') throw Error('Unexpected call: '+action);
    switch (args.Token) {
      case '1': return [{ID:'large',Label:'Large',Efforts:['high'],Verbosity:true},
        {ID:'org:small',Label:'Small <em>One</em>',Efforts:[],Verbosity:false}];
      case '2': return new Promise(resolve => { resolveLate = resolve; });
      case '3': return [{ID:'opus[1m]',Label:'Opus',Efforts:['max']}];
      default: throw Error('Lookup failed. Enter a model ID manually.');
    }
  };
  $('chatProfiles').click(); edit('profileEffort','high'); edit('profileVerbosity','low');
  check(!catalogCalls.length && $('profileHint').textContent.includes('bundled'),'explain Codex isolation before explicit lookup');
  $('browseModels').click();
  await waitFor(() => !$('modelRefresh').disabled);
  check(catalogCalls[0].Client==='codex' && catalogCalls[0].Token==='codex' && rows.length===2 &&
    $('modelStatus').textContent.includes('bundled') && !$('modelResults').querySelector('em'),'explicit model lookup and inert labels');
  edit('modelSearch','no results');
  check(!rows.length && $('modelStatus').textContent.includes('No matches'),'empty search');
  edit('modelSearch','ONE org:');
  check(rows.length===1 && rows[0].textContent.includes('org:small'),'filter by name and ID');
  const key = (node,key) => node.dispatchEvent(new KeyboardEvent('keydown',{key,bubbles:true,cancelable:true}));
  key($('modelSearch'),'ArrowDown'); check(document.activeElement===rows[0],'arrow to model');
  key(rows[0],'ArrowUp'); key($('modelSearch'),'Enter');
  check(!$('modelDialog').open && $('profileModel').value==='org:small' && !$('profileEffort').value && $('profileEffort').disabled &&
    !$('profileVerbosity').value && $('profileVerbosity').disabled && !$('modelNotice').hidden && !Profiles.codex.Model,'pick resets incompatible fields without saving');
  $('browseModels').click();
  check(token===1 && rows.length===2 && rows[1].getAttribute('aria-current')==='true','cached choices and selection');
  $('modelRefresh').click(); await waitFor(() => !!resolveLate);
  $('modelCancel').click();
  check(catalogCalls.at(-1).action==='cancelCatalog' && catalogCalls.at(-1).Token==='2','cancel active refresh');
  tabs[1].click(); $('browseModels').click();
  await waitFor(() => !$('modelRefresh').disabled);
  resolveLate([{ID:'stale',Label:'Stale'}]); await new Promise(resolve => setTimeout(resolve,0));
  check(rows.length===1 && rows[0].textContent.includes('opus[1m]') && !$('modelStatus').textContent.includes('bundled'),'ignore canceled lookup on another tab');
  rows[0].click();
  check(!modelIssue('claude',$('profileModel').value,'') && modelIssue('codex',$('profileModel').value,''),'Claude extended context ID');
  $('browseModels').click(); $('modelDefault').click();
  check(!$('profileModel').value && token===3,'use CLI default');
  tabs[2].click(); $('browseModels').click(); await waitFor(() => !$('modelRefresh').disabled);
  check(!rows.length && $('modelStatus').textContent.includes('manually'),'provider failure');
  $('modelCancel').click(); edit('profileModel','custom');
  check(!$('profileSave').disabled && $('profileModel').value==='custom','manual fallback');
  $('browseModels').click(); $('modelDefault').click();
  check(!$('profileModel').value && !$('profileEffort').value && $('profileEffort').disabled,'Cursor default clears explicit effort');
  $('profileCancel').click();
}
