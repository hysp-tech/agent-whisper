// Outbound discovery is separate from Connections (incoming access to this
// project). Nothing in chat rendering or refresh starts an MCP server.
function initEnvironments() {
  const dialog = $('environmentDialog'), body = $('envBody'), list = $('envList');
  let data, current, pending = false, test;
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
  async function save(action, edit, enabled) {
    if (pending) return;
    lock(true);
    try {
      data = await call(action, {Base:data.Version, EnvironmentEdit:edit, Enabled:enabled});
      show(action === 'saveEnvironment' && !edit.Environment ? data.Environments.at(-1).ID : current.ID);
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
    area.placeholder = 'Paste a ghostplex.environment.v1 document…';
    body.append(field('Environment JSON',area));
    return area;
  }
  function exportSetup() {
    return fetchSetting('exportEnvironment',{Base:data.Version,EnvironmentEdit:{Environment:current.ID}},text => {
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
    screen('Review new environment');
    const name = input('Environment name',doc.Name);
    body.append(field('Environment name',name),el('p','envHint','Creates a separate environment. All servers start disabled. Check each destination, edit placeholders and add any missing values before enabling. No tests or permissions carry over.'));
    for (const server of doc.Servers) {
      const preview = el('section','envCard');
      preview.append(el('strong','',server.Name),el('small','',server.Transport === 'stdio' ? 'Local program · runs with your user permissions' : 'HTTPS endpoint'),
        el('pre','envTarget',server.Transport === 'stdio' ? JSON.stringify([server.Target,...(server.Args || [])],null,2) : server.Target));
      if (server.Keys?.length) preview.append(el('small','','Values required: '+server.Keys.join(', ')));
      body.append(preview);
    }
    actions('Create disabled',() => fetchSetting('importEnvironment',{Base:data.Version,Text:JSON.stringify({...doc,Name:name.value.trim()})},result => {
      data = result;
      show(data.Environments.at(-1).ID);
    }));
  }
  function importSetup() {
    screen('Import JSON');
    body.append(el('p','envHint','Use an exported GhostPlex environment, up to 512 KiB. Never paste credentials or private values.'));
    const area = transferField();
    actions('Preview import',() => fetchSetting('previewEnvironment',{Text:area.value},reviewImport));
    area.focus();
  }
  function templates() {
    return fetchSetting('environmentTemplates',{},docs => {
      screen('Start from a template',button('Back',() => show(),'link end'));
      const hints = ['Read published threads from this project. No credentials needed.',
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
    screen(existing ? 'Rename environment' : 'New environment');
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
    actions(server ? 'Remove server' : 'Delete environment', () => save(server ? 'deleteServer' : 'deleteEnvironment',
      {Environment:current.ID,Server:server?.ID}), 'danger');
  }
  function editServer(server) {
    screen(server?.ID ? 'Edit MCP server' : 'Add MCP server');
    const name = input('Server name',server?.Name,'e.g. Documentation');
    const transport = el('select');
    transport.append(new Option('Local · stdio','stdio'),new Option('Remote · HTTPS','https'));
    transport.value = server?.Transport || 'stdio';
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
    const clear = el('input'); clear.type='checkbox';
    clear.onchange = () => { token.value = ''; token.disabled = clear.checked; };
    function renderTransport() {
      const local = transport.value === 'stdio';
      target.placeholder = local ? '/opt/homebrew/bin/node' : 'https://example.org/mcp';
      settings.replaceChildren(field(local ? 'Executable · absolute path' : 'Streamable HTTP endpoint',target));
      if (local) {
        settings.append(field('Arguments · one per line, without shell quoting',args),
          el('small','','Paths and arguments are stored as plain text. Use variables for secrets.'),
          row(el('strong','','Environment variables'),button('＋ Variable',() => addVariable(),'link end')),vars);
      } else {
        settings.append(el('small','','No credentials, query parameters or fragments in the URL. Redirects are blocked.'),field('Bearer token',token));
        if (server?.Keys?.length) settings.append(row(clear,el('span','',server?.NeedsValues ? 'No token required' : 'Remove saved token')));
        clear.setAttribute('aria-label','Remove saved token');
      }
      settings.append(el('p','envHint','Values stay in macOS Keychain. Changing the destination or arguments requires re-entering them. Saving never starts a test.'));
    }
    if (server?.Transport === 'stdio') (server.Keys || []).forEach(addVariable);
    transport.onchange = () => { target.value = token.value = args.value = ''; vars.replaceChildren(); renderTransport(); };
    renderTransport();
    actions('Save server', () => {
      const local = transport.value === 'stdio', Keys = [], Values = Object.create(null);
      if (local) {
        for (const line of vars.children) {
          const [k,v] = line.querySelectorAll('input');
          Keys.push(k.value.trim());
          if (v.value) Values[k.value.trim()] = v.value;
        }
      } else if (token.value || (server?.Keys?.length && !clear.checked)) {
        Keys.push('Bearer');
        if (token.value) Values.Bearer = token.value;
      }
      const Config = {Name:name.value.trim(), Transport:transport.value,Target:target.value.trim(),
        Args:local ? args.value.split('\n').filter(Boolean) : [], Keys};
      return save('saveServer',{Environment:current.ID,Server:server?.ID,Config,Values});
    });
    name.focus();
  }
  function reviewTest(server) {
    const local = server.Transport === 'stdio';
    screen(`Test ${server.Name}?`);
    body.append(el('p','note',local ? 'This starts a program with your Mac user permissions. It runs in a temporary folder, not a sandbox. Only run a server you trust.' :
      'GhostPlex will connect to this HTTPS endpoint. Only test a server you trust.'),
      el('pre','envTarget',local ? JSON.stringify([server.Target,...(server.Args || [])],null,2) : server.Target),
      el('p','note',local ? `Variables: PATH, HOME, TMPDIR${(server.Keys || []).map(k => ', '+k).join('')}` : server.Keys?.length ? 'Sends your saved bearer token.' : 'No bearer token.'),
      el('p','','GhostPlex will initialize MCP, list tools and their input names and types, then disconnect. No tools will be called. A new test resets previous thread selections for this server.'));
    actions(local ? 'Start & test' : 'Connect & test',() => runTest(server));
  }
  function stop() {
    if (test?.Token) call('cancelDiscovery',{Token:test.Token}).catch(() => {});
    test = null;
  }
  async function runTest(server) {
    if (test) return;
    const job = test = {Base:data.Version,EnvironmentEdit:{Environment:current.ID,Server:server.ID}};
    screen('Testing '+server.Name,button('Stop',() => {stop();show();},'end'));
    body.append(el('p','note','Connecting and listing tools…'));
    try {
      job.Token = await call('startDiscovery', job);
      if (test !== job) { await call('cancelDiscovery',{Token:job.Token}); return; }
      while (test === job) {
        const result = await call('readDiscovery', job);
        if (test !== job) return;
        if (result) {
          data = result;
          test = null;
          show(current.ID,server.ID);
          return;
        }
        await new Promise(resolve => setTimeout(resolve,200));
      }
    } catch (e) { if (test === job) {stop(); show(); warn(e.message);} }
  }
  function card(server, focus) {
    const node = el('section','envCard');
    const local = server.Transport === 'stdio', last = server.Last;
    const icon = el('span','envIcon'+(local ? '' : ' remote'));
    icon.append($(local ? 'envLocal' : 'envRemote').content.cloneNode(true));
    const text = el('div','envIdentity');
    text.append(el('strong','',server.Name),el('small','',`${local ? 'stdio' : 'HTTPS'} · ${server.Target}`));
    const status = el('span','end envStatus',server.Enabled ? 'Enabled' : 'Disabled');
    const toggle = button(server.Enabled ? 'Disable' : 'Enable',() => save('enableServer',
      {Environment:current.ID, Server:server.ID}, !server.Enabled),'link');
    const check = button('Test…',() => reviewTest(server),'end');
    toggle.disabled = !!server.NeedsValues;
    check.disabled = !server.Enabled;
    node.append(row(icon,text,status));
    const info = row(el('span',last ? last.Error ? 'envFail' : 'envOK' : '',
      last ? `${last.Error ? 'Test failed' : 'Test passed'} · ${stamp(last.At)}` : 'Not tested'));
    if (server.NeedsValues) info.append(el('span','envFail','· Edit to enter missing values'));
    else if (server.Keys?.length) info.append(el('span','','· '+(local ? `${server.Keys.length} in Keychain` : 'Bearer token in Keychain')));
    info.classList.add('envInfo'); node.append(info);
    if (last?.Error) node.append(el('p','envFail',last.Error));
    else if (last) {
      const tools = el('details');
      tools.append(el('summary','',`Advertised tools (${last.Tools?.length || 0})`));
      for (const tool of last.Tools || []) tools.append(el('code','',tool));
      tools.open = focus || (last.Tools?.length || 0) <= 6;
      node.append(tools);
    }
    node.append(row(button('Edit',() => editServer(server),'link'),toggle,button('Remove',() => remove(server),'link danger'),check));
    return node;
  }
  function show(id = current?.ID, tested) {
    current = data.Environments.find(e => e.ID === id) || data.Environments[0];
    screen(current.Name,button('Rename',() => editEnvironment(current),'link end'));
    body.firstChild.append(button('Export…',exportSetup,'link'));
    if (data.Environments.length > 1) body.firstChild.append(button('Delete',() => remove(),'link danger'));
    list.inert = false;
    list.replaceChildren(el('h2','','Environments'));
    for (const env of data.Environments) {
      const b = button(env.Name,() => show(env.ID),'row');
      b.append(el('span','end',env.Servers?.length || 0));
      if (env === current) b.setAttribute('aria-current','true');
      list.append(b);
    }
    list.append(button('＋ New environment',() => editEnvironment(),'link'),button('Templates…',templates,'link'),button('Import JSON…',importSetup,'link'));
    const servers = current.Servers || [];
    body.append(row(el('h2','','MCP servers'),button('＋ Add server',() => editServer(),'primary end')));
    if (!servers.length) {
      const empty = el('div','envEmpty');
      empty.append($('envLocal').content.cloneNode(true),el('strong','','No servers yet'),el('p','','Add a local program or a remote HTTPS endpoint. Test it when you’re ready to see its tools.'));
      empty.append(button('Use read-only GhostPlex example',async () => {
        lock(true);
        try { editServer(await call('environmentExample')); }
        catch (e) { warn(e.message); }
        finally { lock(false); }
      },'link'));
      body.append(empty);
    }
    for (const server of servers) {
      const node = card(server,server.ID === tested);
      body.append(node);
      if (server.ID === tested) node.scrollIntoView({block:'nearest'});
    }
    warn(data.Warning);
  }
  dialog.oncancel = e => {if (pending) e.preventDefault();};
  $('envClose').onclick = () => dialog.close();
  dialog.onclose = () => {stop();body.replaceChildren();list.replaceChildren();};
  $('environments').onclick = $('toolsEnvironments').onclick = async () => {
    if (dialog.open) return;
    warn();lock(true);dialog.showModal();
    try { data = await call('environments');show(); }
    catch (e) {warn(e.message);}
    finally {lock(false);}
  };
}
