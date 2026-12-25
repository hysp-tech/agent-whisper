'use strict';

function modelIssue(name,model,effort) {
  const base = name === 'claude' ? model?.replace(/\[1m\]$/,'') : model;
  if (model && (model.length > 120 || !/^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$/.test(base))) {
    return 'Enter a model ID without spaces or flags, or leave it blank.';
  }
  if (name === 'cursor' && effort && (!model || model.toLowerCase() === 'auto')) {
    return 'Choose a specific Cursor model or set reasoning effort to CLI default in Profiles.';
  }
  return '';
}

// One edit buffer per harness. Changing tabs never changes the route, invokes a
// provider or writes a partial edit. The bridge checks versions on save and send.
function initProfiles() {
  const dialog = $('profileDialog'), save = $('profileSave'), error = $('profileError');
  const model = $('profileModel'), effort = $('profileEffort'), verbosity = $('profileVerbosity');
  const budget = $('profileBudget'), history = $('profileHistory'), timeout = $('profileTimeout');
  const defaults = {Version:0,Model:'',Effort:'',Verbosity:'',Budget:0,History:0,Timeout:0};
  let initial, edits, tabs, specs, paths, selected, saving = false;
  const catalog = initCatalog();
  const notice = $('modelNotice');
  function capabilities(choice, picked = false) {
    const cursorDefault = selected === 'cursor' && ['', 'auto'].includes(model.value.trim().toLowerCase());
    const levels = cursorDefault ? [] : choice?.Efforts ?? specs[selected].Efforts;
    const reset = [];
    if (picked && effort.value && !levels.includes(effort.value)) {
      effort.value = ''; reset.push('reasoning effort');
    }
    if (picked && verbosity.value && choice?.Verbosity === false) {
      verbosity.value = ''; reset.push('response detail');
    }
    for (const option of effort.options) option.disabled = !!option.value && !levels.includes(option.value);
    effort.disabled = !levels.length && !effort.value;
    verbosity.disabled = choice?.Verbosity === false && !verbosity.value;
    notice.textContent = reset.length ? `Switched ${reset.join(' and ')} to CLI default for this model.` :
      !levels.length ? 'This model uses its own reasoning settings.' :
      choice?.Verbosity === false ? 'This model uses its own response detail.' : '';
    notice.hidden = !notice.textContent;
  }
  function pick(choice) {
    model.value = choice.ID;
    capabilities(choice,true);
    edit();
  }
  $('browseModels').onclick = () => catalog.open(selected,paths[selected],model.value.trim(),pick);
  const changes = () => Object.keys(edits).filter(name => Object.keys(defaults).some(k => initial[name][k] !== edits[name][k]));
  function summary() {
    const dirty = changes();
    for (const [name,tab] of Object.entries(tabs)) {
      tab.setAttribute('aria-pressed',name === selected);
      tab.classList.toggle('edited',dirty.includes(name));
      tab.querySelector('small').textContent = literal(edits[name].Model || 'CLI default');
    }
    $('profileChanges').textContent = dirty.length ? `${dirty.length} profile${dirty.length === 1 ? '' : 's'} changed` : 'No CLI runs when you save.';
    save.disabled = saving || !dirty.length;
  }
  function edit(event) {
    if (event?.target === model) capabilities(catalog.find(selected,paths[selected],model.value.trim()),event.type === 'change');
    const p = edits[selected];
    p.Model = model.value.trim();
    p.Effort = effort.value;
    p.Verbosity = verbosity.value;
    p.Budget = budget.validity.valid ? Number(budget.value) : budget.value;
    p.History = Number(history.value);
    p.Timeout = Number(timeout.value);
    error.hidden = true;
    summary();
  }
  for (const field of [model,effort,verbosity,budget,history,timeout]) field.oninput = field.onchange = edit;
  function select(name) {
    selected = name;
    const p = edits[name], spec = specs[name];
    model.value = p.Model;
    $('profileExamples').replaceChildren(el('span','','Examples'),...spec.Examples.map(id => button(id,() => pick(catalog.find(name,paths[name],id) || {ID:id}))));
    $('browseModels').disabled = !paths[name];
    $('profileHint').textContent = !paths[name] ? 'You can type a model ID now. Install the CLI to browse models.' :
      name === 'codex' ? 'Browse shows bundled models, not account access. Private chat ignores custom providers in config.toml.' :
      'Browse asks the CLI for models and may contact its provider. No chat is sent. Or type an ID above.';
    effort.replaceChildren(new Option('CLI default',''),...spec.Efforts.map(id => new Option(id === 'xhigh' ? 'Extra high' : displayName(id),id)));
    effort.value = p.Effort;
    $('verbosityField').hidden = !spec.Verbosity;
    $('budgetField').hidden = !spec.Budget;
    verbosity.value = p.Verbosity;
    budget.value = p.Budget || '';
    history.value = p.History;
    timeout.value = p.Timeout;
    capabilities(catalog.find(name,paths[name],p.Model));
    $('profileAccess').textContent = `${harnessNames[name]} · ${name === 'cursor' ? 'Ask mode · Empty workspace' : spec.Web ? 'Optional live search in Tools' : 'No tools'}`;
    $('profilePath').textContent = literal(paths[name] || 'CLI not found. You can save settings before installing it.');
    error.hidden = true;
    summary();
  }
  $('profileReset').onclick = () => {
    edits[selected] = {...defaults,Version:initial[selected].Version};
    select(selected);
  };
  $('profileCancel').onclick = () => dialog.close();
  dialog.oncancel = e => { if (saving) e.preventDefault(); };
  function issue(message) {
    error.textContent = literal(message);
    error.hidden = false;
    error.scrollIntoView({block:'nearest'});
  }
  save.onclick = async () => {
    if (saving || save.disabled) return;
    const Profiles = {};
    for (const name of changes()) {
      const p = edits[name];
      const message = modelIssue(name,p.Model,p.Effort);
      if (message) {
        select(name); model.focus(); return issue(message);
      }
      if (!Number.isInteger(p.Budget) || p.Budget < 0 || p.Budget > 100) {
        select(name); budget.focus(); return issue('Enter 1–100 whole USD for Claude or leave the budget blank.');
      }
      Profiles[name] = p;
    }
    saving = save.disabled = $('profileCancel').disabled = $('profileEditor').inert = $('profileTabs').inert = true;
    try {
      await call('saveProfiles',{Profiles});
      await refresh();
      dialog.close();
      notify('Harness profiles saved for this workspace.');
    } catch (e) { issue(e.message); }
    finally {
      saving = $('profileCancel').disabled = $('profileEditor').inert = $('profileTabs').inert = false;
      summary();
    }
  };
  return (v,client) => {
    const c = v.Conversation;
    specs = c.Harnesses;
    paths = c.Paths;
    initial = {}; edits = {}; tabs = {};
    $('profileScope').textContent = literal(`Defaults for all private chats in ${v.Project}. A model typed in chat overrides the saved model for one reply.`);
    for (const name of Object.keys(harnessNames)) {
      initial[name] = {...defaults,...c.Profiles?.[name]};
      edits[name] = {...initial[name]};
      const tab = button(null,() => select(name),'row'), title = el('span');
      title.append(el('strong','',harnessNames[name]),el('small'));
      tab.append(avatar(name),title);
      tabs[name] = tab;
    }
    $('profileTabs').replaceChildren(...Object.values(tabs));
    select(client);
    dialog.showModal();
    dialog.querySelector('.scroll').scrollTop = 0;
    tabs[client].focus();
  };
}
