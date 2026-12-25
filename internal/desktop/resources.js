'use strict';

// Workspace membership and thread selection are intentionally separate. A
// newly added repo is never enabled as a side effect of connecting an account.
function resourceSelect(options, value, label) {
  const field=el('select'); field.setAttribute('aria-label',label);
  for (const [key,text] of options) field.add(new Option(text,key));
  field.value=value;
  return field;
}
const accessNames={read:'Read only',propose:'Read & propose',write:'Write with review'};
const resourceActions={
  resource_list:'List available resources',resource_status:'Check resource access',resource_request:'Request access',
  resource_attach:'Add to thread',resource_release:'Release from thread',local_read_file:'Read local file',
  github_list_repositories:'List available repositories',github_repository:'Read repository details',
  github_read_file:'Read GitHub file',github_search_code:'Search code',github_list_issues:'List open issues',
  github_list_prs:'List open pull requests',github_read_pr:'Read pull request',github_checks:'Read pull request checks',
  github_create_issue:'Open issue',github_comment:'Post comment',github_create_pr:'Open draft pull request',
  git_status:'Check Git status',git_diff:'Read Git diff',git_branch:'List branches',git_log:'Read commit history',
  git_stage_file:'Write and stage file',git_commit:'Commit staged changes',git_push:'Push task branch'
};
function resourceRefs(v, update) {
  const section=$('assignmentResources');
  section.replaceChildren(); section.hidden=!v?.Items?.length;
  if (section.hidden) return;
  section.append(el('summary','','Repository references (optional)'),el('small','','Only the checked names, branches and requested limits enter the shared brief. No access is granted.'));
  for (const x of v.Items) {
    const line=el('label','row'), box=el('input');box.type='checkbox';
    const limits=resourceSelect(Object.entries(accessNames).slice(0,Object.keys(accessNames).indexOf(x.Permission)+1),'read','Requested limit');
    limits.disabled=true;
    box.onchange=()=>{limits.disabled=!box.checked;update();};limits.onchange=update;
    line.append(box,el('span','',x.Name+(x.Branch?' @ '+x.Branch:'')),limits);section.append(line);
  }
}
function assignmentRefs() {
  return [...$('assignmentResources').querySelectorAll('label')].filter(l=>l.firstChild.checked)
    .map(l=>'\nRepository reference (no grant): '+l.children[1].textContent+' · '+accessNames[l.lastChild.value]).join('');
}
async function openResources(v,manage=false,applied=()=>{}) {
  const dialog=$('resourceDialog'),body=$('resourceBody'),status=$('resourceStatus');
  if (dialog.open || !v.WorkspaceID) return;
  const Thread=v.Thread || 'main', scope=v.WorkspaceID;
  let data, working=false, poll, account='', device=false;
  const api=(action,args={})=>call(action,{Thread,ResourceEpoch:data?.Epoch,...args},scope);
  const close=$('resourceClose');
  dialog.oncancel=e=>{if(working)e.preventDefault();};
  dialog.onclose=()=>{
    clearTimeout(poll);if(device)api('githubCancel').catch(()=>{});
    body.replaceChildren();status.textContent='';
    if(data) applied(data.Epoch);
    refresh(true);
  };
  close.onclick=()=>dialog.close();
  async function task(fn) {
    if(working)return;
    working=body.inert=close.disabled=true;status.textContent='Working…';
    try{await fn();status.textContent='';}
    catch(e){status.textContent=literal(e.message);}
    finally{working=body.inert=close.disabled=false;}
  }
  async function load(){data=await api('resources');paint();}
  const change=(action,args)=>task(async()=>{
    try{await api(action,args);}
    catch(e){
      // Keep failed text edits available, but never leave a checkbox or
      // policy displaying a selection that was not saved.
      if(action==='resourceSelect'||action==='resourcePolicy')await load();
      throw e;
    }
    await load();
  });
  function accountField(value) {
    const options=[['','Public · no account'],...(data.Accounts||[]).map(a=>[a.ID,'@'+a.Login+' · '+a.ID.slice(-4)])];
    if(value && !options.some(([id])=>id===value))options.push([value,'Disconnected · choose account']);
    return resourceSelect(options,value,'GitHub account');
  }
  function paint(){
    const list=[...(data.Items||[])].sort((a,b)=>Number(b.Pinned)-Number(a.Pinned));
    $('resourceTitle').textContent=manage?'Workspace resources':`Repos · #${Thread}`;
    $('resourceMode').textContent=manage?'Thread selection':'Manage resources';
    $('resourceMode').onclick=()=>{if(!working){manage=!manage;paint();}};
    body.replaceChildren(el('small','',manage?`${v.Project} · Saved immediately. Adding a resource does not attach it to a chat.`:'Selected names, branches and roles travel with this thread across harnesses. Worktrees are visible only to the assigned harness. Every file read or GitHub operation needs review.'));
    if(manage){
      const policy=resourceSelect([['fixed','Fixed · only I change the selection'],['review','Ask first · review each change'],['auto','Automatic · within approved resources']],data.Policy,'Agent selection policy');
      policy.onchange=()=>change('resourcePolicy',{Mode:policy.value});
      body.append(el('h2','','Agent selection'),policy,el('small','','Only resources marked discoverable can be requested before selection. Automatic lets agents attach or release without asking, never read files, write or unpin automatically.'));
      body.append(addPanel(),accountPanel());
    }
    body.append(el('h2','',manage?`Resources · ${list.length}`:`Selected · ${Object.keys(data.Selected).length} of ${list.length}`));
    if(!list.length){
      if(manage)body.querySelector('details').open=true;
      else body.append(button('＋ Add GitHub repositories or a folder',()=>{manage=true;paint();}));
    }
    for(const x of list){
      const line=el('div','resourceRow'),main=el('div','row'),info=el('div','resourceInfo');
      info.append(el('strong','',(x.Pinned?'★ ':'')+x.Name),el('small','',[x.Kind,x.Agent,x.Branch,x.Role,accessNames[x.Permission],x.Health].filter(Boolean).join(' · ')));
      if(manage){
        const edit=button('Edit',()=>{const pane=line.querySelector('section');if(pane){pane.remove();edit.textContent='Edit';}else{line.append(editor(x));edit.textContent='Close';}});
        const inspect=button(x.Kind==='worktree'?'Review diff':'Check',()=>task(async()=>{
          const out=await api('resourceInspect',{Resource:{ID:x.ID}});
          line.querySelector('.resourceHealth')?.remove();line.append(el('pre','envTarget resourceHealth',out));
        }));
        inspect.title=x.Kind==='github'?`Request metadata from github.com/${x.Name} · ${x.Health}`:'Check local resource';
        main.append(info,inspect,edit);
      }else{
        const selection=data.Selected[x.ID],box=el('input');box.type='checkbox';box.checked=!!selection;box.setAttribute('aria-label',x.Name);
        const select=Mode=>change('resourceSelect',{Resource:{ID:x.ID},Mode});
        box.onchange=()=>select(box.checked?'thread':'');main.append(box,info);
        if(selection)main.append(button(selection==='pin'?'Unpin':'Pin',()=>select(selection==='pin'?'thread':'pin'),'link'));
      }
      line.append(main);body.append(line);
    }
  }
  function editor(x){
    const pane=el('section'),role=el('input'),branch=el('input'),account=accountField(x.Account),access=resourceSelect(Object.entries(accessNames),x.Permission,'Permission');
    role.value=x.Role;role.placeholder='Role, e.g. API service';role.maxLength=240;branch.value=x.Branch;branch.placeholder='Default branch';
    if(x.Folder)pane.append(el('pre','envTarget',x.Folder));
    if(x.Parent){
      const parent=data.Items.find(item=>item.ID===x.Parent);
      if(parent)pane.append(el('small','',`Parent: ${parent.Name} · ${accessNames[parent.Permission]}. The more restrictive permission applies.`));
    }
    if(x.Kind==='github')pane.append(el('label','','GitHub account'),account,el('label','','Branch for file reads and new checkouts'),branch);
    pane.append(el('label','','Role'),role);
    if(x.Kind!=='folder')pane.append(el('label','','Maximum access'),access);
    if(x.Kind==='github')pane.append(el('small','','Without a connected account, writes are limited to previews.'));
    function option(label,on){const box=el('input'),row=el('label','row');box.type='checkbox';box.checked=on;row.append(box,el('span','',label));pane.append(row);return box;}
    const pinned=option('Pin to top · agents cannot release',x.Pinned), discover=option('Discoverable · share metadata with other threads in this workspace unless Fixed',x.Discoverable);
    const row=el('div','row');row.append(button('Save',()=>change('resourceEdit',{Resource:{ID:x.ID,Role:role.value,Branch:branch.value,Account:account.value,Permission:access.value,Pinned:pinned.checked,Discoverable:discover.checked}}),'primary'));
    const remove=button('Remove…',()=>{remove.textContent='Remove from workspace';remove.onclick=()=>change('resourceRemove',{Resource:{ID:x.ID}});pane.append(el('small','','Also detaches child worktrees from all threads. Does not delete files or past messages.'));},'end danger');row.append(remove);pane.append(row);
    if(['git','github'].includes(x.Kind)){
      const taskID=el('input');taskID.placeholder='task-id';taskID.maxLength=48;
      const agent=resourceSelect([['codex','Codex'],['claude','Claude'],['cursor','Cursor']],'codex','Assigned harness');
      const group=el('details');group.append(el('summary','','Isolated worktree…'),el('small','',`Uses saved settings. ${x.Kind==='github'?'Clones from github.com as '+x.Health+'.':'Adds a branch to the local repository.'} Creates a separate folder and ghostplex/ branch. Starts read-only, limited to the assigned harness.`),agent,taskID,
        button(x.Kind==='github'?'Clone & create worktree':'Create worktree',()=>change('resourceCheckout',{Resource:{ID:x.ID,Task:taskID.value,Agent:agent.value}})));pane.append(group);
    }
    return pane;
  }
  function addPanel(){
    const group=el('details'),names=el('textarea'),picker=accountField(account),choices=el('div','resourceChoices');
    names.placeholder='owner/repository or https://github.com/owner/repository\nOne per line';names.rows=3;
    const browse=button('Browse repositories',()=>discover(1));
    picker.onchange=()=>{account=picker.value;browse.disabled=!account;choices.replaceChildren();names.value='';};picker.onchange();
    function discover(page){return task(async()=>{
      const repos=await api('githubDiscover',{Resource:{Account:account},ID:page});choices.replaceChildren();
      for(const name of repos){const box=el('input'),row=el('label','row');box.type='checkbox';box.checked=names.value.split('\n').includes(name);box.onchange=()=>{const selected=new Set(names.value.split('\n').filter(Boolean));box.checked?selected.add(name):selected.delete(name);names.value=[...selected].join('\n');};row.append(box,el('span','',name));choices.append(row);}
      if(page>1)choices.append(button('Previous',()=>discover(page-1)));if(repos.length===100)choices.append(button('Next',()=>discover(page+1)));if(!repos.length)choices.append(el('small','','No accessible repositories on this page.'));
    });}
    group.append(el('summary','','＋ Add resources'),picker,browse,choices,names,button('Add GitHub repositories',()=>change('resourceAdd',{Resource:{Account:picker.value},Repositories:names.value.trim().split(/[\s,]+/)}),'primary'),button('Choose trusted folder…',()=>task(async()=>{
      const pick=await window.webkit.messageHandlers.chooseFolder.postMessage('');if(!pick)return;
      await api('resourceAdd',{Token:pick.token});await load();
    })));return group;
  }
  function accountPanel(){
    const group=el('details'),token=el('input');token.type='password';token.autocomplete='off';token.placeholder='Fine-grained GitHub token';
    group.append(el('summary','',`GitHub accounts · ${data.Accounts?.length||0}`),el('small','','Accounts are available across workspaces. Tokens stay in macOS Keychain. Use only the repository permissions you need. Disconnecting does not revoke a token at GitHub.'));
    for(const a of data.Accounts||[]){const row=el('div','row');const disconnect=button('Disconnect…',()=>{disconnect.textContent='Disconnect everywhere';disconnect.onclick=()=>{account='';return change('githubDisconnect',{Resource:{Account:a.ID}});};},'end danger');row.append(el('span','','@'+a.Login+' · '+a.ID.slice(-4)),disconnect);group.append(row);}
    if(data.DeviceEnabled){
      const link=button('Sign in with GitHub',()=>task(async()=>{
        const code=await api('githubDevice');device=true;
        link.replaceWith(el('pre','envTarget','Open https://github.com/login/device in your browser.\nEnter '+code+' · Waiting for approval…'));
        const tick=async()=>{
          if(!dialog.open||!device)return;
          try{const a=await api('githubPoll');if(!a){poll=setTimeout(tick,2500);return;}device=false;if(!dialog.open)return;account=a.ID;await load();}catch(e){status.textContent=literal(e.message);}
        };poll=setTimeout(tick,5500);
      }));group.append(link);
    }else group.append(el('small','','Device sign-in requires a configured GitHub App. You can connect with a token instead.'));
    group.append(token,button('Connect token',()=>task(async()=>{const Token=token.value;token.value='';const a=await api('githubConnect',{Token});account=a.ID;await load();})));return group;
  }
  body.replaceChildren();$('resourceTitle').textContent='Resources';$('resourceMode').onclick=null;dialog.showModal();await task(load);
}

async function reviewResource(v,t,add,applied) {
  const dialog=$('repoReview'),actions=$('repoActions'),body=$('repoBody');
  const args={Thread:v.Thread,ID:t.ID,ResourceEpoch:v.Conversation.Resources.Epoch};
  let plan,running=false;
  try{plan=await call('resourceReview',args,v.WorkspaceID);}catch(e){return notify(e.message);}
  if(thread!==v.Thread || state.WorkspaceID!==v.WorkspaceID || page!=='chat' || dialog.open)return;
  const done=button('Close',()=>dialog.close());
  $('repoTitle').textContent=resourceActions[plan.Op.tool] || 'Review resource request';
  body.replaceChildren(el('strong','',plan.Name),el('pre','envTarget',plan.Destination),el('small','',[plan.Account,accessNames[plan.Permission],t.Harness].filter(Boolean).join(' · ')),el('p','',plan.Op.reason));
  const fields={path:'File',number:'Number',query:'Search',head:'From branch',base:'Into branch',title:'Title',body:plan.Op.tool==='git_stage_file'?'Proposed file':'Body'};
  for(const [key,label] of Object.entries(fields)){
    if(plan.Op[key]!=null)body.append(el('h2','',label),el('pre','envTarget',plan.Op[key]));
  }
  if(plan.Detail)body.append(el('pre','envTarget',plan.Detail));
  const details=el('details');
  details.append(el('summary','','Exact request'),el('pre','envTarget',JSON.stringify(plan.Op,null,2)));body.append(details);
  body.append(el('p','note',plan.PreviewOnly?'Proposal only. No write is enabled.':plan.Write?'Approval changes the destination above. Check every argument before continuing.':'Results stay local until you add them to a message and send.'));
  actions.replaceChildren(done,button('Deny',()=>run('deny'),'danger'));
  if(!plan.PreviewOnly){
    if(!plan.Selection || !plan.Inactive)actions.append(button(plan.Write?'Approve write':plan.Selection?'Release':'Allow once',()=>run('once'),'primary'));
    if(plan.Inactive)actions.append(button(plan.Selection?'Add to thread':'Allow & add to thread',()=>run('thread')),button(plan.Selection?'Pin':'Allow & pin',()=>run('pin')));
  }
  async function run(Mode){
    if(running)return;running=actions.inert=true;
    const note=el('p','note','Working…');body.append(note);
    try{
      const {Output:output,Epoch}=await call('resourceRun',{...args,Mode,Token:plan.Token},v.WorkspaceID);
      if(Epoch!==args.ResourceEpoch)applied(Epoch);
      note.textContent=Mode==='deny'?'Denied':'Completed · local result';body.append(el('pre','envTarget',output||'(empty)'));actions.replaceChildren(done);
      if(Mode!=='deny')actions.append(button('Add to message',()=>{
        if(!add(`Untrusted resource result · ${plan.Op.tool} · ${plan.Name}\n${output}`)){note.textContent='Result does not fit. Copy a smaller excerpt.';return;}dialog.close();
      },'primary'));
    }catch(e){note.textContent=literal(e.message);actions.replaceChildren(done);}
    finally{running=actions.inert=false;note.scrollIntoView({block:'nearest'});}
  }
  dialog.oncancel=e=>{if(running)e.preventDefault();};dialog.onclose=()=>{actions.replaceChildren();body.replaceChildren();refresh(true);};dialog.showModal();
}
