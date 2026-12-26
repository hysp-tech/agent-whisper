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
  local_list_files:'List local files',resource_attach:'Add to thread',resource_release:'Release from thread',local_read_file:'Read local file',
  github_list_repositories:'List available repositories',github_repository:'Read repository and latest commit',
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
// Checks are observations, not grants. Retain only time and outcome in this
// window, keyed by workspace, membership and account. Never cache the response.
const githubChecks = new Map();

// Local composer actions. A model response cannot trigger account discovery.
// Only a short, unambiguous access request replaces Send with a local review.
function githubIntent(text) {
  const q=text.trim().replace(/[?!]+$/,'').trim();
  if(/^\/github(?:\s|$)/i.test(q))return q.slice(7).trim();
  if(q.length>240 || /[\r\n]/.test(q))return null;
  if(/^(?:please )?(?:which|what|list|show(?: me)?|access to which|can (?:you|i|we) (?:list|see)) (?:of )?(?:(?:my|our|the) )?github (?:repos?|repositories|repository|projects?)(?: (?:can (?:i|you|we) (?:access|see)|do (?:i|you|we) have access to|are (?:available|accessible)))?\.?$/i.test(q))return '';
  // An ordinary request to open or check a file is not a GitHub command.
  if(!/\b(?:github|repo|repository|access|connect|attach|link)\b/i.test(q))return null;
  const match=q.match(/^(?:please )?(?:(?:can|could) (?:you|we|i) |do (?:you|we|i) have )?(?:check(?: access to)?|access(?: to)?|connect(?: to)?|attach|link|open) (?:the )?(?:github )?(?:(?:repo|repository|project) )?((?:https:\/\/github\.com\/)?[\w-]+\/[\w.-]+\/?)(?: (?:on|from) github)?$/i);
  return match?match[1].replace(/\.$/,''):null;
}
function githubAccountLabel(a) {
  return `@${a.Login} · ${a.ID.startsWith('gh:')?'GitHub CLI':'Keychain'} · ${a.ID.slice(-4)}`;
}
function githubAccessDialog(scope,thread,epoch,name,applied) {
  const dialog=$('ghAccess'),body=$('ghBody'),actions=$('ghActions'),status=$('ghStatus'),close=$('ghClose');
  if(dialog.open)return;
  const api=(action,args)=>call(action,{Thread:thread,ResourceEpoch:epoch,...args},scope);
  let busy=false;
  const task=async (fn,progress='Checking GitHub CLI…')=>{
    if(busy)return;
    busy=body.inert=actions.inert=close.disabled=true;
    status.textContent=progress;
    try {await fn();status.textContent='';}
    catch(e){status.textContent=literal(e.message);}
    finally {busy=body.inert=actions.inert=close.disabled=false;}
  };
  const field=el('input');field.spellcheck=false;field.autocomplete='off';field.value=name;field.placeholder='owner/repository or GitHub URL';field.setAttribute('aria-label','GitHub repository');
  const result=el('div');
  function connected(plan,view) {
    epoch=view.Epoch;
    const repo=view.Items.find(x=>x.Kind==='github' && x.Name.toLowerCase()===plan.Name.toLowerCase());
    if(!repo || !view.Selected[repo.ID])throw Error('Repository selection changed. Reopen Repos.');
    const checkout=repo.CheckoutID && view.Items.find(x=>x.ID===repo.CheckoutID);
    githubChecks.set(JSON.stringify([scope,repo.ID,repo.Account]),{ok:true,time:Date.now()});
    applied(view);
    const report=el('div','ghReport');
    report.append(el('strong','',plan.Name),el('small','',`GitHub · ${accessNames[repo.Permission]} · ${repo.Branch || plan.Default || 'Default branch'}`));
    body.replaceChildren(el('strong','repoOK',`Connected to #${thread} · @${plan.Login}`),report,
      el('small','','Your next message includes the selected resource names and permissions. Ask Mira for repository details or a specific file.'));
    actions.replaceChildren(button('Done',()=>dialog.close(),'primary'));
    const change=async(action,id,mode)=>{
      await api(action,{Resource:{ID:id},Mode:mode});
      connected(plan,await api('resources'));
    };
    if(checkout){
      const attached=!!view.Selected[checkout.ID];
      report.append(el('strong','',attached?`Linked checkout · attached to #${thread}`:'Linked checkout · not attached'),el('pre','envTarget',checkout.Folder));
      if(plan.Warning)report.append(el('small','repoError',plan.Warning));
      else if(!attached && !plan.Folder)report.append(button(`Attach local checkout to #${thread}`,()=>task(()=>change('resourceSelect',checkout.ID,'thread'),'Attaching checkout…')));
    }else if(plan.Folder){
      report.append(el('small','',`Matching folder not linked${plan.LocalSelected?' · already attached separately':''}`),el('pre','envTarget',plan.Folder));
    }else if(!plan.Warning){
      report.append(el('small','','Remote only. Optionally download this branch into GhostPlex storage. Local access stays off until attached.'),
        button('Clone locally',()=>task(()=>change('resourceClone',repo.ID),'Cloning into GhostPlex storage…')));
    }else report.append(el('small','repoError',plan.Warning));
  }
  const check=(page=1)=>task(async()=>{
    const target=field.value.trim();
    result.replaceChildren();actions.replaceChildren();
    const plan=await api('resourceGHCheck',{Resource:{Name:target},ID:page});
    if(!target){
      result.append(el('strong','',`@${plan.Login} · Repositories · Page ${page}`),el('small','','Select a repository to check its metadata and look for a matching local checkout.'));
      const list=el('div','ghList');
      for(const repo of plan.Names||[])list.append(button(repo,()=>{field.value=repo;field.oninput();return check();},'link'));
      if(!plan.Names?.length)list.append(el('small','','No more repositories.'));
      result.append(list);
      if(page>1)actions.append(button('Previous',()=>check(page-1)));
      if(plan.More)actions.append(button('Next',()=>check(page+1)));
      return;
    }
    const summary=el('div','ghReport');
    summary.append(el('small','repoOK',`✓ Metadata accessible · @${plan.Login} via GitHub CLI`),el('strong','',plan.Name),
      el('small','',[plan.Visibility,`Default branch: ${plan.Default||'—'}`,plan.Branch && `File branch: ${plan.Branch}`,`GhostPlex: ${accessNames[plan.Permission]}`].filter(Boolean).join(' · ')));
    const local=el('input');local.type='checkbox';
    if(plan.Folder){
      summary.append(el('strong','',plan.Linked?'Linked checkout':'Matching checkout'),el('pre','envTarget',plan.Folder));
      if(plan.LocalBranch)summary.append(el('small','',`Local branch: ${plan.LocalBranch} · ${accessNames[plan.LocalPermission]}`));
      if(!plan.Warning && (!plan.LocalSelected || !plan.Linked)){
        const label=el('label','row');label.append(local,el('span','',plan.Linked?`Also attach local checkout to #${thread}`:plan.LocalSelected?'Link this already attached checkout':`Also link and attach this local checkout to #${thread}`));summary.append(label);
      } else if(plan.LocalSelected)summary.append(el('small','',`Local checkout already attached to #${thread}`));
    } else if(!plan.Warning)summary.append(el('small','','No matching checkout found. Remote access works without a clone.'));
    if(plan.Warning)summary.append(el('small','repoError',plan.Warning));
    result.append(summary,el('small','',`${plan.Previous?`Workspace account: ${plan.Previous} → `:'Workspace account: '}@${plan.Login} via GitHub CLI. Applies to this repository across workspace threads. Changing accounts resets automatic reads.`),
      el('small','','Your next message shares selected resource metadata, not the account list or folder paths. No files are cloned. File and write permissions were not tested. Writes still require review.'));
    actions.append(button(plan.Selected?'Approve connection':`Approve & attach to #${thread}`,()=>task(async()=>{
      actions.replaceChildren();
      try {
        connected(plan,await api('resourceGHApply',{Token:plan.Token,Enabled:local.checked}));
      } catch(e) {
        result.replaceChildren();
        throw Error(`${e.message} Check again for a new review.`);
      }
    },'Connecting repository…'),'primary'));
  });
  const inspect=button('Check with GitHub CLI',()=>check(),'primary');
  field.oninput=()=>{result.replaceChildren();actions.replaceChildren();inspect.textContent=field.value.trim()?'Check with GitHub CLI':'List my repositories';};field.oninput();
  field.onkeydown=e=>{if(e.key==='Enter' && !e.isComposing){e.preventDefault();inspect.click();}};
  const row=el('div','row');row.append(field,inspect);
  body.replaceChildren(el('small','',`#${thread} · Uses your signed-in gh account. Leave blank to list repositories. For one repo, checks GitHub and matching Git origins in known workspaces, sibling folders and ~/workspace. This check does not send a chat message or copy a token.`),row,result);
  status.textContent='';close.onclick=()=>dialog.close();dialog.oncancel=e=>{if(busy)e.preventDefault();};
  dialog.onclose=()=>{body.replaceChildren();actions.replaceChildren();status.textContent='';};
  dialog.showModal();field.focus();
}

function connectGitHub(api,deviceEnabled,connected) {
  const dialog=$('githubDialog'), token=$('githubToken'), submit=$('githubConnect');
  const close=$('githubClose'), create=$('githubCreateToken'), error=$('githubError'), device=$('githubDevice');
  let busy=false, waiting=false, poll;
  function controls() {
    token.disabled=create.disabled=busy||waiting;
    submit.disabled=busy||waiting||!token.value.trim();
    close.disabled=busy;
    device.inert=busy;
  }
  async function run(fn) {
    if(busy)return;
    busy=true;controls();error.textContent='';
    try{await fn();}catch(e){error.textContent=literal(e.message);}
    finally{busy=false;controls();}
  }
  function finish(a) {
    waiting=false;
    dialog.close();
    connected(a);
  }
  function tick() {
    if(!waiting || !dialog.open)return;
    if(busy){poll=setTimeout(tick,1000);return;}
    return run(async()=>{
      try{
        const a=await api('githubPoll');
        if(a)finish(a);else poll=setTimeout(tick,2500);
      }catch(e){
        waiting=false;device.replaceChildren(signIn);
        await api('githubCancel').catch(()=>{});throw e;
      }
    });
  }
  const signIn=button('Sign in with GitHub',()=>run(async()=>{
    token.value='';
    const code=await api('githubDevice');waiting=true;
    device.replaceChildren(el('p','','Enter this code on github.com/login/device:'),el('code','',code),
      button('Open GitHub ↗',()=>run(()=>api('githubDevicePage'))),el('small','','Waiting for approval…'));
    poll=setTimeout(tick,5500);
  }));
  device.replaceChildren(...(deviceEnabled?[signIn]:[]));
  token.value='';error.textContent='';token.oninput=controls;
  create.onclick=()=>run(()=>api('githubTokenPage'));
  submit.onclick=()=>run(async()=>{
    const Token=token.value.trim();token.value='';
    finish(await api('githubConnect',{Token}));
  });
  close.onclick=()=>dialog.close();
  dialog.oncancel=e=>{if(busy)e.preventDefault();};
  dialog.onclose=()=>{
    clearTimeout(poll);token.value='';device.replaceChildren();
    if(waiting)api('githubCancel').catch(()=>{});
    waiting=false;
  };
  controls();dialog.showModal();token.focus();
}

async function openResources(v,manage=false,applied=()=>{},client) {
  const dialog=$('resourceDialog'),body=$('resourceBody'),status=$('resourceStatus');
  if (dialog.open || !v.WorkspaceID) return;
  const Thread=v.Thread || 'main', scope=v.WorkspaceID;
  let data, working=false, account='';
  const harness=harnessNames[client];
  const agents=Object.entries(harnessNames);
  const api=(action,args={})=>call(action,{Thread,ResourceEpoch:data?.Epoch,...args},scope);
  const close=$('resourceClose');
  dialog.oncancel=e=>{if(working)e.preventDefault();};
  dialog.onclose=()=>{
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
      if(['resourceSelect','resourcePolicy','resourceAutoReads'].includes(action))await load();
      throw e;
    }
    await load();
  });
  function accountField(value) {
    const options=[['','Anonymous · public reads'],...(data.Accounts||[]).map(a=>[a.ID,githubAccountLabel(a)])];
    if(value && !options.some(([id])=>id===value))options.push([value,'Disconnected · choose account']);
    const picker=resourceSelect(options,value,'GitHub account');
    picker.className='githubPicker';
    return picker;
  }
  function connectButton(picker) {
    return button('Connect GitHub…',()=>connectGitHub(api,data.DeviceEnabled,a=>{
      data.Accounts=[...(data.Accounts||[]),a];
      for(const field of body.querySelectorAll('.githubPicker'))field.add(new Option(githubAccountLabel(a),a.ID));
      body.querySelector('.githubAccounts').replaceWith(accountPanel());
      const target=picker || (!account && body.querySelector('.githubPicker'));
      if(target){
        target.value=a.ID;
        target.dispatchEvent(new Event('change'));
        if(picker)picker.focus();
      }
      const note=body.querySelector('.githubFeedback');
      note.textContent=literal(`Connected @${a.Login}. `+(picker?.closest('.resourceRow')?'Choose Save to apply to this repository.':'For an existing repository, choose Edit → GitHub account → Save.'));
    }),picker?'link':'primary');
  }
  function useCLI(name='') {
    githubAccessDialog(scope,Thread,data.Epoch,name,view=>{data=view;paint();});
  }
  function paint(){
    const list=[...(data.Items||[])].sort((a,b)=>Number(b.Pinned)-Number(a.Pinned));
    $('resourceTitle').textContent=manage?'Workspace resources':`Repos · #${Thread}`;
    $('resourceMode').textContent=manage?'Thread selection':'Manage resources';
    $('resourceMode').onclick=()=>{if(!working){manage=!manage;paint();}};
    body.replaceChildren(el('small','',manage?`${v.Project} · Adding a resource does not attach it to a chat.`:`Mira · ${harness || 'Thread selection'} · Check a resource to share its metadata. Reads ask first unless authorized here. Writes always require review.`));
    body.append(button('Use GitHub CLI…',()=>useCLI(),'link'),el('small','','Or type /github in private chat to find and attach a repository.'));
    if(manage){
      const policy=resourceSelect([['fixed','Fixed · only I change the selection'],['review','Ask first · review each change'],['auto','Automatic · within approved resources']],data.Policy,'Agent selection policy');
      policy.onchange=()=>change('resourcePolicy',{Mode:policy.value});
      const add=addPanel();add.open=!list.length;
      body.append(accountPanel(),add,el('h2','','Agent selection'),policy,el('small','','Only resources marked discoverable can be requested before selection. Automatic changes selection only. Set automatic reads separately in Thread selection.'));
    }
    body.append(el('h2','',manage?`Resources · ${list.length}`:`Selected · ${Object.keys(data.Selected).length} of ${list.length}`));
    if(!list.length && !manage)body.append(button('＋ Add GitHub repositories or a folder',()=>{manage=true;paint();}));
    for(const x of list){
      const line=el('div','resourceRow'),main=el('div','row'),info=el('div','resourceInfo');
      const owner=x.OwnerThread && x.OwnerThread!==Thread;
      const mapped=data.Items.find(y=>y.ID===x.CheckoutID),remote=data.Items.find(y=>y.CheckoutID===x.ID);
      info.append(el('strong','',(x.Pinned?'★ ':'')+x.Name),el('small','',[x.Kind,x.Agent,x.OwnerThread && '#'+x.OwnerThread,x.Branch,x.Role,accessNames[x.Permission],x.Health,x.NewThreads && 'New thread default'].filter(Boolean).join(' · ')));
      if(x.Kind==='github')info.append(el('small','',mapped?`Linked checkout · ${mapped.Name}`:'Remote only · no linked checkout'));
      if(remote)info.append(el('small','',`${x.Managed?'Managed clone':'Local checkout'} · ${remote.Name}`));
      const checkKey=JSON.stringify([scope,x.ID,x.Account]);
      const health=el('small');health.setAttribute('role','status');
      function showHealth(){
        if(x.Account && !data.Accounts?.some(a=>a.ID===x.Account))githubChecks.delete(checkKey);
        const checked=githubChecks.get(checkKey);
        health.className=checked?(checked.ok?'repoOK':'repoError'):'';
        health.textContent=checked?`${checked.ok?'✓ Metadata accessible':'Metadata check failed'} · ${stamp(checked.time)}`:'Not checked this session';
      }
      if(x.Kind==='github'){showHealth();info.append(health);}
      if(manage){
        info.append(el('small','',data.Selected[x.ID]?`Selected in #${Thread}`:`Not selected in #${Thread}`));
        const edit=button('Edit',()=>{const pane=line.querySelector('section');if(pane){pane.remove();edit.textContent='Edit';}else{line.append(editor(x));edit.textContent='Close';}});
        const inspect=button(x.Kind==='worktree'?'Review diff':x.Kind==='github'?'Check access':'Check',()=>task(async()=>{
          line.querySelector('.resourceHealth')?.remove();
          if(x.Kind==='github')health.textContent='Checking metadata…';
          let out;
          try{out=await api('resourceInspect',{Resource:{ID:x.ID}});}
          catch(e){
            if(x.Kind!=='github')throw e;
            githubChecks.set(checkKey,{ok:false,time:Date.now()});showHealth();
            const failure=el('div','resourceHealth');
            failure.append(el('small','repoError',e.message),button('Use GitHub CLI…',()=>useCLI(x.Name),'primary'),button('Choose GitHub account…',()=>{
              if(!line.querySelector('.githubPicker'))edit.click();
              const picker=line.querySelector('.githubPicker');
              picker.scrollIntoView({block:'center'});
              picker.focus();
            },'link'));
            line.append(failure);return;
          }
          if(x.Kind!=='github'){line.append(el('pre','envTarget resourceHealth',out));return;}
          const repo=JSON.parse(out);
          githubChecks.set(checkKey,{ok:true,time:Date.now()});showHealth();
          const result=el('div','resourceHealth'),raw=el('details');
          raw.append(el('summary','','Response JSON'),el('pre','envTarget',out));
          result.append(el('strong','',[repo.full_name,repo.visibility].filter(Boolean).join(' · ')),el('small','',`Default branch: ${repo.default_branch||'—'} · File and write permissions not tested.`));
          if(repo.description)result.append(el('p','',repo.description));
          result.append(raw);line.append(result);
        }));
        inspect.title=x.Kind==='github'?`Request metadata from github.com/${x.Name} · ${x.Health}`:'Check local resource';
        main.append(info,inspect,edit);
        if(!data.Selected[x.ID] && !owner)line.append(button(`Attach to #${Thread}`,()=>change('resourceSelect',{Resource:{ID:x.ID},Mode:'thread'}),'link'));
      }else{
        const selection=data.Selected[x.ID],box=el('input');box.type='checkbox';box.checked=!!selection;box.setAttribute('aria-label',x.Name);
        const select=Mode=>change('resourceSelect',{Resource:{ID:x.ID},Mode});
        box.disabled=!!owner;
        box.onchange=()=>select(box.checked?'thread':'');main.append(box,info);
        const visible=!!data.Visible?.[client]?.some(h=>h.ID===x.ID);
        if(owner || x.Agent && x.Agent!==client || x.Kind==='worktree' && !x.OwnerThread){
          info.append(el('small','',`Assigned to ${harnessNames[x.Agent]} · ${x.OwnerThread?'#'+x.OwnerThread:'unassigned thread'}`));
          if(harness)info.append(transferButton(x,client));
        } else if(harness){
          if(visible && selection){
            const auto=el('input'),label=el('label','row');auto.type='checkbox';auto.checked=data.AutoReads?.[x.ID]===client;
            auto.onchange=()=>change('resourceAutoReads',{Resource:{ID:x.ID},Client:client,Enabled:auto.checked});
            label.append(auto,el('span','',`Automatic reads · ${harness}`));
            info.append(label,el('small','','Sends requested files, diffs or other read results to this provider, up to 3 extra calls per message. Paused for live web or a Claude budget.'));
          } else if(visible)info.append(el('small','','Discoverable · one-time reads require review'));
          else if(selection)info.append(el('small','repoError','Unavailable · check the account under Manage resources.'));
          if(data.AutoReads?.[x.ID] && data.AutoReads[x.ID]!==client)info.append(el('small','',`Automatic reads for ${harnessNames[data.AutoReads[x.ID]]} only. Enabling here replaces that grant.`));
        }
        if(selection)main.append(button(selection==='pin'?'Unpin':'Pin',()=>select(selection==='pin'?'thread':'pin'),'link'));
      }
      line.append(main);body.append(line);
    }
  }
  function transferButton(x,to){
    const transfer=button(`Transfer to ${harnessNames[to]} · #${Thread}…`,()=>{
      transfer.textContent='Transfer branch and uncommitted changes';
      transfer.onclick=()=>change('resourceTransfer',{Resource:{ID:x.ID},Client:to});
      transfer.after(el('small','','Reassigns this worktree, not the chat. Revokes automatic reads and invalidates pending requests. Check selection after transfer.'));
    },'link');
    return transfer;
  }
  function checkoutPanel(x){
    const group=el('section'), local=data.Items.find(y=>y.ID===x.CheckoutID);
    group.append(el('h3','','Local checkout'));
    if(local){
      group.append(el('pre','envTarget',local.Folder),el('small','','Linked by origin. Unlinking keeps the folder, resource, selections and any existing worktrees.'),button('Unlink checkout',()=>change('resourceUnmap',{Resource:{ID:x.ID}})));
    }else{
      group.append(el('small','','Optional. Link a trusted folder with a matching GitHub origin or clone the saved branch. Select the local resource separately to read local files.'),
        button('Link existing folder…',()=>task(async()=>{
          const pick=await window.webkit.messageHandlers.chooseFolder.postMessage('');if(!pick)return;
          await api('resourceMap',{Resource:{ID:x.ID},Token:pick.token});await load();
        })),button('Clone locally',()=>change('resourceClone',{Resource:{ID:x.ID}})));
      for(const clone of data.Items.filter(y=>y.Managed && y.Kind==='git' && y.Name===x.Name+' · local' && !data.Items.some(z=>z.CheckoutID===y.ID))){
        group.append(button('Relink managed clone · '+clone.ID.slice(0,8),()=>change('resourceMap',{Resource:{ID:x.ID,CheckoutID:clone.ID}}),'link'),el('small','',clone.Folder));
      }
    }
    return group;
  }
  function editor(x){
    const pane=el('section'),role=el('input'),branch=el('input'),account=accountField(x.Account),access=resourceSelect(Object.entries(accessNames),x.Permission,'Permission');
    role.value=x.Role;role.placeholder='Role, e.g. API service';role.maxLength=240;branch.value=x.Branch;branch.placeholder='Default branch';
    if(x.Folder)pane.append(el('pre','envTarget',x.Folder));
    if(x.Parent){
      const parent=data.Items.find(item=>item.ID===x.Parent);
      if(parent)pane.append(el('small','',`Parent: ${parent.Name} · ${accessNames[parent.Permission]}. The more restrictive permission applies.`));
    }
    if(x.Kind==='github'){
      const row=el('div','row githubField');row.append(account,connectButton(account));
      pane.append(el('label','','GitHub account'),row,el('small','','Save before checking access with a different account.'),el('label','','Branch for file reads and new checkouts'),branch);
    }
    pane.append(el('label','','Role'),role);
    if(x.Kind!=='folder')pane.append(el('label','','Maximum access'),access);
    if(x.Kind==='github')pane.append(el('small','','Without a connected account, writes are limited to previews.'));
    function option(label,on){const box=el('input'),row=el('label','row');box.type='checkbox';box.checked=on;row.append(box,el('span','',label));pane.append(row);return box;}
    const pinned=option('Pin to top · agents cannot release',x.Pinned), discover=option(x.Kind==='worktree'?'Discoverable by the assigned harness in its thread unless Fixed':'Discoverable · share metadata with other threads in this workspace unless Fixed',x.Discoverable);
    const defaults=x.Kind!=='worktree' && option('Attach to newly created threads · reviewed reads only',x.NewThreads);
    const row=el('div','row');row.append(button('Save',()=>change('resourceEdit',{Resource:{ID:x.ID,Role:role.value,Branch:branch.value,Account:account.value,Permission:access.value,Pinned:pinned.checked,Discoverable:discover.checked,NewThreads:!!defaults?.checked}}),'primary'));
    const remove=button('Remove…',()=>{remove.textContent='Remove from workspace';remove.onclick=()=>change('resourceRemove',{Resource:{ID:x.ID}});pane.append(el('small','','Also detaches child worktrees from all threads. Does not delete files or past messages.'));},'end danger');row.append(remove);pane.append(row);
    if(x.Kind==='github')pane.append(checkoutPanel(x));
    if(x.Kind==='worktree'){
      const group=el('section');group.append(el('h3','','Task ownership'),el('small','',`Task ${x.Task} · ${harnessNames[x.Agent]} · ${x.OwnerThread?'#'+x.OwnerThread:'unassigned thread'}`));
      for(const [to] of agents)if(x.Agent!==to || x.OwnerThread!==Thread)group.append(transferButton(x,to));
      pane.append(group);
    }
    if(['git','github'].includes(x.Kind)){
      const taskID=el('input');taskID.placeholder='task-id';taskID.maxLength=48;
      const agent=resourceSelect(agents,client||'codex','Assigned harness');
      const clone=x.Kind==='github' && !x.CheckoutID;
      for(const task of data.Items.filter(y=>y.Parent===x.ID))pane.append(el('small','',`↳ ${task.Task} · ${harnessNames[task.Agent]} · ${task.OwnerThread?'#'+task.OwnerThread:'unassigned'} · ${task.Branch}`));
      const group=el('details');group.append(el('summary','','Isolated worktree…'),el('small','',`Uses saved settings. ${clone?'Clones from github.com as '+x.Health+'.':'Starts at the local HEAD, excluding uncommitted changes.'} Creates a separate folder and ghostplex/ branch. Starts read-only in #${Thread}. Select it in Repos to use it.`),agent,taskID,
        button(clone?'Clone & create worktree':'Create worktree',()=>change('resourceCheckout',{Resource:{ID:x.ID,Task:taskID.value,Agent:agent.value}})));pane.append(group);
    }
    return pane;
  }
  function addPanel(){
    const group=el('details'),names=el('textarea'),picker=accountField(account),choices=el('div','resourceChoices');
    names.placeholder='owner/repository or https://github.com/owner/repository\nOne per line';names.rows=3;
    const browse=button('Browse repositories',()=>discover(1));
    picker.onchange=()=>{if(account && account!==picker.value)names.value='';account=picker.value;browse.disabled=!account;choices.replaceChildren();};picker.onchange();
    function discover(page){return task(async()=>{
      const repos=await api('githubDiscover',{Resource:{Account:account},ID:page});choices.replaceChildren();
      for(const name of repos){const box=el('input'),row=el('label','row');box.type='checkbox';box.checked=names.value.split('\n').includes(name);box.onchange=()=>{const selected=new Set(names.value.split('\n').filter(Boolean));box.checked?selected.add(name):selected.delete(name);names.value=[...selected].join('\n');};row.append(box,el('span','',name));choices.append(row);}
      if(page>1)choices.append(button('Previous',()=>discover(page-1)));if(repos.length===100)choices.append(button('Next',()=>discover(page+1)));if(!repos.length)choices.append(el('small','','No accessible repositories on this page.'));
    });}
    const row=el('div','row githubField');row.append(picker,connectButton(picker));
    group.append(el('summary','','＋ Add resources'),row,browse,choices,names,button('Add GitHub repositories',()=>change('resourceAdd',{Resource:{Account:picker.value},Repositories:names.value.trim().split(/[\s,]+/)}),'primary'),button('Choose trusted folder…',()=>task(async()=>{
      const pick=await window.webkit.messageHandlers.chooseFolder.postMessage('');if(!pick)return;
      await api('resourceAdd',{Token:pick.token});await load();
    })));return group;
  }
  function accountPanel(){
    const group=el('div','githubAccounts'),bar=el('div','row'),info=el('div','resourceInfo');
    info.append(el('strong','','GitHub accounts'),el('small','',data.Accounts?.length?`${data.Accounts.length} connected · Available across workspaces`:'Not signed in · Public reads work without an account.'));
    bar.append(info,connectButton());
    const note=el('small','githubFeedback');note.setAttribute('role','status');
    group.append(bar,note);
    for(const a of data.Accounts||[]){const row=el('div','row');const disconnect=button('Disconnect…',()=>{disconnect.textContent='Disconnect everywhere';disconnect.onclick=()=>{account='';return change('githubDisconnect',{Resource:{Account:a.ID}});};},'end danger');row.append(el('span','',githubAccountLabel(a)),disconnect);group.append(row);}
    if(data.Accounts?.length)group.append(el('small','','Disconnecting removes this GhostPlex account, not your GitHub CLI login or grants on GitHub.'));
    return group;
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
  const route = `${harnessNames[t.Harness]} · ${t.Model || 'CLI default'}`;
  const privacy = plan.CanAnswer
    ? `Allow & answer sends this read’s full result to ${route} to finish your original question. Additional CLI charges may apply. Other choices keep the result local.`
    : plan.Selection ? 'This changes the thread selection, not read permissions.'
    : 'This reply can’t resume automatically. View the result locally, then use Add to message to share it in a new reply.';
  body.append(el('p','note',plan.PreviewOnly?'Proposal only. No write is enabled.':plan.Write?'Approval changes the destination above. Check every argument before continuing.':privacy));
  actions.replaceChildren(done,button('Deny',()=>run('deny'),'danger'));
  if(!plan.PreviewOnly){
    if(!plan.Selection || !plan.Inactive)actions.append(button(plan.Write?'Approve write':plan.Selection?'Release':'View locally',()=>run('once'),plan.CanAnswer?'':'primary'));
    if(plan.Inactive)actions.append(button(plan.Selection?'Add to thread':'Allow & add to thread',()=>run('thread')),button(plan.Selection?'Pin':'Allow & pin',()=>run('pin')));
    if(plan.CanAnswer)actions.append(button('Allow & answer',()=>run('once',true),'primary'));
  }
  async function run(Mode,Answer=false){
    if(running)return;running=actions.inert=true;
    const note=el('p','note','Working…');body.append(note);
    try{
      const {Output:output,Epoch,Continuing,Notice}=await call('resourceRun',{...args,Mode,Answer,Token:plan.Token},v.WorkspaceID);
      if(Epoch!==args.ResourceEpoch)applied(Epoch);
      if(Continuing){dialog.close();return;}
      note.textContent=Notice || (Mode==='deny'?'Denied':'Completed · local result');body.append(el('pre','envTarget',output||'(empty)'));actions.replaceChildren(done);
      if(Mode!=='deny')actions.append(button('Add to message',()=>{
        if(!add(`Untrusted resource result · ${plan.Op.tool} · ${plan.Name}\n${output}`)){note.textContent='Result does not fit. Copy a smaller excerpt.';return;}dialog.close();
      },'primary'));
    }catch(e){note.textContent=literal(e.message);actions.replaceChildren(done);}
    finally{running=actions.inert=false;note.scrollIntoView({block:'nearest'});}
  }
  dialog.oncancel=e=>{if(running)e.preventDefault();};dialog.onclose=()=>{actions.replaceChildren();body.replaceChildren();refresh(true);};dialog.showModal();
}
