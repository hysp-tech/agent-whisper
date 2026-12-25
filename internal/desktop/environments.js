// Outbound discovery is separate from Connections (incoming access to this
// project). Nothing in chat rendering or refresh starts an MCP server.
function initEnvironments() {
  const dialog = $('environmentDialog'), body = $('envBody'), list = $('envList');
  let project, global, usage, tab, group, pending = false, test;
  let data, current; // scope and environment being edited, independent of the current filter
  const notion = 'https://mcp.notion.com/mcp';
  const entries = () => mcpEntries(project,global);
  function select(registry,env = registry.Environments[0]) { data = registry; current = env; }
  function update(isGlobal,result) {
    if (isGlobal) global = result;
    else project = result;
    select(result,result.Environments.find(e => e.ID === current?.ID));
  }
  function warn(message = '') {
    $('envError').textContent = message;
    $('envError').hidden = !message;
  }
  function row(...children) {
    const node = el('div','row');
    node.append(...children);
    return node;
  }
  function input(label, value = '', placeholder = '', secret = false) {
    const field = el('input');
    field.setAttribute('aria-label', label);
    field.type = secret ? 'password' : 'text';
    field.autocomplete = 'off';
    field.spellcheck = false;
    field.value = value;
    field.placeholder = placeholder;
    return field;
  }
  function field(title, control) {
    const label = el('label','',title);
    label.append(control);
    return label;
  }
  function screen(title, ...controls) {
    warn();
    list.inert = true;
    body.replaceChildren(row(el('h3','',title),...controls));
    body.scrollTop = 0;
  }
  function actions(label, submit, cls = 'primary') {
    const buttons = row(button('Cancel', () => show(), 'end'),button(label, e => {
      if (e.detail <= 1) return submit();
    }, cls));
    buttons.classList.add('envActions');
    body.append(buttons);
  }
  function lock(on) {
    pending = on;
    $('envLayout').inert = $('envClose').disabled = on;
  }
  async function save(action, edit, enabled, next) {
    if (pending) return;
    lock(true);
    try {
      const isGlobal = data === global;
      const result = await call(action, {Global:isGlobal,Base:data.Version,EnvironmentEdit:edit,Enabled:enabled});
      update(isGlobal,result);
      if (action === 'saveEnvironment' && !edit.Environment) return browse(isGlobal ? 'global' : 'project',result.Environments.at(-1).ID);
      if (action === 'deleteEnvironment') group = null;
      if (next) return next(current.Servers.find(s=>s.ID === edit.Server) || current.Servers.at(-1));
      show(edit.Server);
      warn(result.Warning);
    } catch (e) { warn(e.message); }
    finally { lock(false); }
  }
  async function fetchSetting(action,args,render) {
    if (pending) return;
    lock(true);
    try { render(await call(action,args)); }
    catch(e) { warn(e.message); }
    finally { lock(false); }
  }
  function transferField(text = '') {
    const area = el('textarea');
    area.value = text;
    area.rows = 12;
    area.spellcheck = false;
    area.autocomplete = 'off';
    area.readOnly = !!text;
    area.placeholder = 'Paste a GhostPlex environment or mcpServers JSON…';
    body.append(field('Environment JSON',area));
    return area;
  }
  function exportSetup() {
    return fetchSetting('exportEnvironment',{Global:data===global,Base:data.Version,EnvironmentEdit:{Environment:current.ID}},text => {
      screen('Export '+current.Name);
      body.append(el('p','envHint','Check paths, arguments, names and URLs before sharing. Variable names are included, but not Keychain values, test history or permissions.'));
      const area = transferField(text);
      actions('Copy JSON', e => {
        if (copyText(dialog,text)) body.lastChild.lastChild.textContent = 'Copied';
        else { area.focus(); area.select(); warn('Selected. Press ⌘C to copy.'); }
      });
    });
  }
  function reviewImport(doc) {
    screen('Review new environment · '+(data === global ? 'Global' : 'This workspace'));
    const name = input('Environment name',doc.Name);
    body.append(field('Environment name',name),el('p','envHint','Creates a separate environment. All servers start disabled. Check each destination, edit placeholders and add any missing values before enabling. No tests or permissions carry over.'));
    for (const server of doc.Servers) {
      const preview = el('section','envCard');
      preview.append(el('strong','',server.Name),el('small','',server.Transport === 'stdio' ? 'Local program · runs with your user permissions' : 'HTTPS endpoint'),
        el('pre','envTarget',server.Transport === 'stdio' ? JSON.stringify([server.Target,...(server.Args || [])],null,2) : server.Target));
      if (server.Keys?.length) preview.append(el('small','','Values required: '+server.Keys.join(', ')));
      body.append(preview);
    }
    actions('Create disabled',() => fetchSetting('importEnvironment',{Global:data===global,Base:data.Version,Text:JSON.stringify({...doc,Name:name.value.trim()})},result => {
      const shared = data === global;
      update(shared,result);
      browse(shared ? 'global' : 'project',result.Environments.at(-1).ID);
    }));
  }
  function importSetup() {
    screen('Import JSON · '+(data === global ? 'Global' : 'This workspace'));
    body.append(el('p','envHint','Paste a GhostPlex environment or mcpServers JSON (url or absolute command and args), up to 512 KiB. Remove tokens, headers and environment values first.'));
    const area = transferField();
    actions('Preview import',() => fetchSetting('previewEnvironment',{Text:area.value},reviewImport));
    area.focus();
  }
  function templates() {
    select(project);
    return fetchSetting('environmentTemplates',{},docs => {
      screen('Start from a template',button('Back',() => show(),'link end'));
      const hints = ['Read published threads from this workspace. No credentials needed.',
        'Replace the example endpoint and supply a bearer token if needed.',
        'Choose an installed program, arguments and environment variables.'];
      docs.forEach((doc,i) => {
        const icon = el('span','envIcon');
        icon.append($(doc.Servers[0].Transport === 'stdio' ? 'envLocal' : 'envRemote').content.cloneNode(true));
        const text = el('div','envIdentity');
        text.append(el('strong','',doc.Name),el('small','',hints[i]));
        const option = row(icon,text,button('Preview',() => reviewImport(doc),'end'));
        option.classList.add('templateChoice');
        body.append(option);
      });
    });
  }
  function editEnvironment(existing) {
    const name = input('Environment name', existing?.Name, 'e.g. Research');
    screen((existing ? 'Rename environment' : 'New environment')+' · '+(data === global ? 'Global' : 'This workspace'));
    body.append(field('Environment name',name));
    const submit = () => save('saveEnvironment',{Environment:existing?.ID,Name:name.value.trim()});
    actions(existing ? 'Save name' : 'Create environment', submit);
    name.onkeydown = e => { if (e.key === 'Enter' && !e.isComposing) submit(); };
    name.focus();
  }
  function remove(server) {
    screen(server ? 'Remove server?' : 'Delete environment?');
    body.append(el('p','note',server ? `Remove ${server.Name} and its saved values from ${current.Name}?` :
      `Delete ${current.Name}, its ${current.Servers?.length || 0} servers and their saved values?`));
    if (data === global) body.append(el('p','envHint','This removes the registration for every workspace on this Mac.'));
    actions(server ? 'Remove server' : 'Delete environment', () => save(server ? 'deleteServer' : 'deleteEnvironment',
      {Environment:current.ID,Server:server?.ID}), 'danger');
  }
  function editServer(server) {
    screen(server?.ID ? 'Edit MCP server' : 'Add MCP server');
    const name = input('Server name',server?.Name,'e.g. Documentation');
    const scope = el('select'), destination = el('select');
    scope.setAttribute('aria-label','Availability');
    scope.append(new Option('This workspace','project'),new Option('Global · all workspaces','global'));
    scope.value = data === global ? 'global' : 'project';
    scope.disabled = destination.disabled = !!server?.ID || server?.Transport === 'stdio';
    const location = el('div','pair');
    location.append(field('Availability',scope),field('Environment',destination));
    const scopeNote = el('small');
    scope.onchange = () => {
      const registry = scope.value === 'global' ? global : project;
      destination.replaceChildren(...registry.Environments.map(e=>new Option(e.Name,e.ID)));
      if (registry === data) destination.value = current.ID;
      scopeNote.textContent = server?.ID && registry === global ? 'Editing this global server resets its tool selections in every workspace on this Mac.' : registry === global ? 'Available in every workspace on this Mac, including any saved credentials. No tools are selected automatically.' : 'Available only in this workspace. Choose tools separately in chat or New chat defaults.';
    };
    scope.onchange();
    body.append(location,scopeNote);
    const transport = el('select');
    transport.append(new Option('Local · stdio','stdio'),new Option('Remote · HTTPS','https'));
    transport.value = server?.Transport || 'https';
    transport.setAttribute('aria-label','Transport');
    transport.disabled = !!server?.ID;
    const pair = el('div','pair');
    pair.append(field('Server name',name),field('Transport',transport));
    const settings = el('div');
    body.append(pair,settings);
    const target = input('Server address',server?.Target);
    const args = el('textarea');
    args.rows = 3; args.spellcheck = false;
    args.value = (server?.Args || []).join('\n');
    args.placeholder = '/absolute/path/to/server.js\n--stdio';
    const vars = el('div','envVars');
    function addVariable(key = '') {
      const k = input('Variable name', key, 'VARIABLE_NAME');
      const v = input('Variable value','',key && !server?.NeedsValues ? 'Saved · blank keeps value' : 'Value in Keychain',true);
      const line = row(k,v,button('Remove',() => line.remove(),'link'));
      vars.append(line);
    }
    const token = input('Bearer token','',server?.NeedsValues ? 'Enter token or remove requirement' : server?.Keys?.length ? 'Saved · blank keeps token' : 'Optional token in Keychain',true);
    const auth = el('select');
    auth.setAttribute('aria-label','Authentication');
    auth.append(new Option('None','none'),new Option('Bearer token','bearer'),new Option('OAuth · Notion','oauth'));
    auth.value = server?.OAuth || server?.Target===notion && !server?.Keys?.length ? 'oauth' : server?.Keys?.length ? 'bearer' : 'none';
    const extra = el('div'), review = button('Save & review test…',()=>submit(true));
    auth.onchange = () => {
      token.value = ''; extra.replaceChildren();
      review.hidden = auth.value === 'oauth';
      if (auth.value === 'bearer') extra.append(field('Bearer token',token));
      if (auth.value === 'oauth') extra.append(el('small','','For https://mcp.notion.com/mcp only. Sign in via your browser after saving. Sign in again when the token expires.'));
    };
    function renderTransport() {
      const local = transport.value === 'stdio';
      target.placeholder = local ? '/opt/homebrew/bin/node' : 'https://example.org/mcp';
      settings.replaceChildren(field(local ? 'Executable · absolute path' : 'Streamable HTTP endpoint',target));
      if (local) {
        review.hidden = false;
        settings.append(field('Arguments · one per line, without shell quoting',args),
          el('small','','Paths and arguments are stored as plain text. Use variables for secrets.'),
          row(el('strong','','Environment variables'),button('＋ Variable',() => addVariable(),'link end')),vars);
      } else {
        settings.append(el('small','','No credentials, query parameters or fragments in the URL. Redirects are blocked.'),field('Authentication',auth),extra);
        auth.onchange();
      }
      settings.append(el('p','envHint','Values stay in macOS Keychain. Changing the destination or arguments requires re-entering them. Saving never starts a test.'));
    }
    if (server?.Transport === 'stdio') (server.Keys || []).forEach(addVariable);
    transport.onchange = () => { target.value = token.value = args.value = ''; vars.replaceChildren(); renderTransport(); };
    renderTransport();
    function submit(testAfter) {
      const local = transport.value === 'stdio', Keys = [], Values = Object.create(null);
      if (local) {
        for (const line of vars.children) {
          const [k,v] = line.querySelectorAll('input');
          Keys.push(k.value.trim());
          if (v.value) Values[k.value.trim()] = v.value;
        }
      } else if (auth.value === 'bearer') {
        if (!token.value && server?.OAuth) return warn('Enter a replacement bearer token.');
        Keys.push('Bearer');
        if (token.value) Values.Bearer = token.value;
      } else if (auth.value === 'oauth') {
        if (target.value.trim() !== notion) return warn('Use the hosted Notion endpoint for browser sign-in.');
        if (server?.Keys?.length && !server.NeedsValues && server.Target === notion) Keys.push('Bearer');
      }
      const Config = {Name:name.value.trim(), Transport:transport.value,Target:target.value.trim(),
        Args:local ? args.value.split('\n').filter(Boolean) : [], Keys};
      const registry = scope.value === 'global' ? global : project;
      select(registry,registry.Environments.find(e=>e.ID===destination.value));
      if (registry !== (tab==='global' ? global : project) || group && group!==current.ID) {
        tab = registry === global ? 'global' : 'project'; group = null;
      }
      const login = !local && auth.value === 'oauth' && !server?.OAuth;
      return save('saveServer',{Environment:current.ID,Server:server?.ID,Config,Values},undefined,
        login ? reviewLogin : testAfter ? reviewTest : null);
    }
    actions('Save server', () => submit(false));
    if (!server?.ID) body.lastChild.append(review);
    if (!server) body.firstChild.append(button('Import JSON…',()=>{
      select(scope.value === 'global' ? global : project);
      importSetup();
    },'link end'));
    name.focus();
  }
  function reviewTest(server) {
    const local = server.Transport === 'stdio';
    screen(`Test ${server.Name}?`);
    body.append(el('p','note',local ? 'This starts a program with your Mac user permissions. It runs in a temporary folder, not a sandbox. Only run a server you trust.' :
      'GhostPlex will connect to this HTTPS endpoint. Only test a server you trust.'),
      el('pre','envTarget',local ? JSON.stringify([server.Target,...(server.Args || [])],null,2) : server.Target),
      el('p','note',local ? `Variables: PATH, HOME, TMPDIR${(server.Keys || []).map(k => ', '+k).join('')}` : server.Keys?.length ? 'Sends your saved bearer token.' : 'No bearer token.'),
      el('p','','GhostPlex will initialize MCP, list tools and their input names and types, then disconnect. No tools will be called. A new test invalidates previous tool selections for this server.'));
    if (data === global) body.append(el('p','envHint','This test affects all workspaces using this global server.'));
    actions(local ? 'Start & test' : 'Connect & test',() => runTest(server));
  }
  function reviewLogin(server) {
    screen('Sign in to Notion');
    body.append(el('p','envHint',`Opens Notion in your browser. Allow only the workspace you intend to share. Your access token is stored in Keychain for ${data === global ? 'all workspaces on this Mac' : 'this workspace'}. Sign-in replaces any previous token and clears tool selections. No tools run.`),el('pre','envTarget',server.Target));
    actions('Open browser',()=>runTest(server,true));
  }
  function stop() {
    if (test?.Token) call('cancel'+test.kind,{Token:test.Token}).catch(() => {});
    test = null;
  }
  async function runTest(server,login=false) {
    if (test) return;
    const kind = login ? 'SignIn' : 'Discovery';
    const job = test = {kind,Global:data===global,Base:data.Version,EnvironmentEdit:{Environment:current.ID,Server:server.ID}};
    screen((login ? 'Signing in · ' : 'Testing ')+server.Name,button('Stop',() => {stop();show();},'end'));
    body.append(el('p','note',login ? 'Finish signing in with Notion in your browser within three minutes.' : 'Connecting and listing tools…'));
    try {
      job.Token = await call('start'+kind, job);
      if (test !== job) { await call('cancel'+kind,{Token:job.Token}); return; }
      while (test === job) {
        const result = await call('read'+kind, job);
        if (test !== job) return;
        if (result) {
          update(job.Global,result);
          test = null;
          show(server.ID);
          warn(result.Warning);
          return;
        }
        await new Promise(resolve => setTimeout(resolve,200));
      }
    } catch (e) { if (test === job) {stop(); show(); warn(e.message);} }
  }
  function card({registry,env,server,scope,blocked,ticket},focus) {
    const shared = registry === global;
    const action = (text,fn,cls='link') => button(text,()=>{select(registry,env);return fn();},cls);
    const node = el('section','envCard');
    const local = server.Transport === 'stdio', last = server.Last;
    const icon = el('span','envIcon'+(local ? '' : ' remote'));
    icon.append($(local ? 'envLocal' : 'envRemote').content.cloneNode(true));
    const text = el('div','envIdentity');
    text.append(el('strong','',server.Name),el('small','',`${scope} · ${env.Name} · ${local ? 'stdio' : 'HTTPS'} · ${server.Target}`));
    const status = el('span','end envStatus',server.Enabled ? 'Enabled' : 'Disabled');
    const toggle = action((server.Enabled ? 'Disable' : 'Enable')+(shared ? ' globally' : ''),() => save('enableServer',
      {Environment:current.ID, Server:server.ID}, !server.Enabled),'link');
    const check = action('Test…',() => reviewTest(server),'end');
    toggle.disabled = !!server.NeedsValues;
    check.disabled = !server.Enabled || blocked;
    if (blocked) status.textContent = 'Blocked here';
    node.append(row(icon,text,status));
    if (ticket) {
      const count = usage.Counts[ticket] || 0;
      const defaults = usage.Default.split('\n').some(key=>key.startsWith(ticket+':'));
      node.append(el('small','',`${count} ${count===1?'chat':'chats'} in this workspace${defaults ? ' · New chat default' : ''}`));
    }
    const info = row(el('span',last ? last.Error ? 'envFail' : 'envOK' : '',
      last ? `${last.Error ? 'Test failed' : 'Test passed'} · ${stamp(last.At)}` : 'Not tested'));
    if (server.NeedsValues) info.append(el('span','envFail','· Edit to enter missing values'));
    else if (server.Keys?.length) info.append(el('span','','· '+(local ? `${server.Keys.length} in Keychain` : server.OAuth ? 'OAuth · token in Keychain' : 'Bearer token in Keychain')));
    info.classList.add('envInfo'); node.append(info);
    if (last?.Error) node.append(el('p','envFail',last.Error));
    else if (last) {
      const tools = el('details');
      tools.append(el('summary','',`Advertised tools (${last.Tools?.length || 0})`));
      for (const tool of last.Tools || []) tools.append(el('code','',tool));
      tools.open = focus || (last.Tools?.length || 0) <= 6;
      node.append(tools);
    }
    if (shared) node.append(action(blocked ? 'Allow in this workspace' : 'Block in this workspace',()=>{
      select(project);
      return save('projectServer',{Server:server.ID},blocked);
    }));
    const controls = row(action('Edit',()=>editServer(server)),toggle,action('Remove',()=>remove(server),'link danger'));
    if (server.Transport === 'https' && server.Target === notion) {
      controls.append(action(server.OAuth ? 'Sign in again…' : 'Sign in…',()=>reviewLogin(server)));
      if (server.OAuth) controls.append(action('Sign out',()=>save('signOut',{Environment:env.ID,Server:server.ID})));
    }
    controls.append(check); node.append(controls);
    return node;
  }
  function browse(scope,id=null) {
    tab = scope; group = id; show();
  }
  function defaults() {
    screen('New chat defaults');
    const search = input('Search default tools','','Search servers and tools');
    const note = el('small'), choices = el('div','mcpChecklist');
    body.append(el('p','envHint','Applies to new private chats in this workspace only. Existing conversations and web/Python settings stay unchanged.'),search,choices,note);
    const read = mcpChecklist(choices,note,search,entries(),usage.Default,()=>{});
    actions('Save defaults',()=>{
      const MCP = read();
      return fetchSetting('setMCPDefaults',{Tools:{MCP},PreviousTools:{MCP:usage.Default}},()=>{
        usage.Default = MCP; show(); refresh();
      });
    });
  }
  function catalog() {
    screen('MCP catalog',button('Back',()=>show(),'link end'));
    const search = input('Search catalog','','Search the built-in catalog');
    body.append(search,el('p','envHint','Preview a connection before saving. Browsing is offline. Nothing is installed or tested automatically.'));
    const results = el('div'); body.append(results);
    const items = [
      ['Microsoft Learn','Search Microsoft documentation and code samples','https://learn.microsoft.com/api/mcp'],
      ['Cloudflare Docs','Search Cloudflare developer documentation','https://docs.mcp.cloudflare.com/mcp'],
      ['Notion','Workspace pages and databases · OAuth sign-in',notion],
      ['GhostPlex','Published workspace threads · read only','']
    ];
    search.oninput = () => {
      results.replaceChildren();
      for (const [Name,desc,Target] of items) {
        if (![Name,desc,Target].join(' ').toLowerCase().includes(search.value.trim().toLowerCase())) continue;
        const text = el('div','envIdentity'), icon = el('span','envIcon'+(Target?' remote':''));
        icon.append($(Target?'envRemote':'envLocal').content.cloneNode(true));
        text.append(el('strong','',Name),el('small','',desc),el('small','',Target || 'Local · this workspace'));
        const item = row(icon,text,button('Preview',()=>{
          if (Target) return editServer({Name,Transport:'https',Target});
          select(project); return fetchSetting('environmentExample',{},editServer);
        },'end'));
        item.classList.add('templateChoice'); results.append(item);
      }
      if (!results.children.length) results.append(el('p','envHint','No matches. Use Add MCP to enter your own endpoint.'));
    };
    search.oninput(); search.focus();
  }
  function show(tested) {
    const registry = tab === 'global' ? global : project;
    const env = registry.Environments.find(e=>e.ID===group);
    select(registry,env);
    const all = entries(), rows = all.filter(item=>tab === 'all' || item.registry === registry && (!env || item.env===env));
    const tabs = [['all','All servers'],['global','Global'],['project','This workspace']];
    screen(env?.Name || tabs.find(([id])=>id===tab)[1],button('＋ Add MCP',()=>editServer(),'primary end'));
    list.inert = false;
    list.replaceChildren(el('h2','','Library'));
    function nav(title,count,fn,active) {
      const b = button(title,fn,'row'); b.append(el('span','end',count));
      if (active) b.setAttribute('aria-current','true');
      list.append(b);
    }
    for (const [id,title] of tabs) nav(title,all.filter(x=>id==='all'||x.registry===(id==='global'?global:project)).length,()=>browse(id),id===tab&&!env);
    list.append(button('New chat defaults',defaults,'link'),button('Browse catalog',catalog,'link'),button('Templates…',templates,'link'),button('Import JSON…',importSetup,'link'));
    list.append(el('h2','envSection',tab==='global' ? 'Global environments' : 'Workspace environments'));
    for (const e of registry.Environments) nav(e.Name,e.Servers?.length||0,()=>browse(registry===global?'global':'project',e.ID),e===env);
    list.append(button('＋ New environment',()=>editEnvironment(),'link'));
    if (env) {
      const tools = row(button('Rename',()=>editEnvironment(current),'link'),button('Export…',exportSetup,'link'));
      if (registry.Environments.length>1) tools.append(button('Delete',()=>remove(),'link danger'));
      body.append(tools);
    }
    const search = input('Search MCP servers','','Search by server, URL or tool name');
    body.append(search);
    const results = el('div'); body.append(results);
    search.oninput = () => {
      const query = search.value.trim().toLowerCase();
      results.replaceChildren();
      for (const item of rows) {
        const s = item.server;
        if (![s.Name,item.env.Name,s.Target,...(s.Last?.Tools||[])].join(' ').toLowerCase().includes(query)) continue;
        const node = card(item,s.ID===tested || !!query);
        results.append(node);
        if (s.ID===tested) node.scrollIntoView({block:'nearest'});
      }
      if (results.children.length) return;
      const empty = el('div','envEmpty');
      empty.append($('envRemote').content.cloneNode(true),el('strong','',query ? 'No matches' : 'No servers yet'),el('p','',query ? 'Search for a different server or tool.' : 'Add a remote HTTPS link or local command, or start from the catalog.'));
      if (!query) {
        empty.append(button('Browse catalog',catalog));
        if (registry===project) empty.append(button('Use read-only GhostPlex example',()=>fetchSetting('environmentExample',{},editServer),'link'));
      }
      results.append(empty);
    };
    search.oninput();
  }
  dialog.oncancel = e => {if (pending) e.preventDefault();};
  $('envClose').onclick = () => dialog.close();
  dialog.onclose = () => {if (dialog.open) return; stop();body.replaceChildren();list.replaceChildren();};
  async function open(add) {
    if (dialog.open) return;
    warn(); lock(true); dialog.showModal();
    try {
      [project,global,usage] = await Promise.all([call('environments'),call('environments',{Global:true}),call('mcpUsage')]);
      browse('all');
      if (add) editServer();
    } catch (e) {warn(e.message);}
    finally {lock(false);}
  }
  $('environments').onclick = $('toolsEnvironments').onclick = () => open(false);
  $('toolsAddMCP').onclick = () => open(true);
}
