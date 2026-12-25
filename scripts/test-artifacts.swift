// Run `swift scripts/test-artifacts.swift` on macOS. Exercise the bundled
// renderer in WebKit without a project, clipboard write or provider process.
import AppKit
import WebKit

func finish(_ error: String? = nil) -> Never {
    if let error { print("FAIL: \(error)"); exit(1) }
    print("PASS: repository selection and review, workspace navigation and isolation, private reply artifacts, thread menu, harness profiles, model picker, debug reports, research timeline, Python review and MCP scopes, defaults, catalog, templates, imports and reviewed continuation")
    exit(0)
}

final class Test: NSObject, WKScriptMessageHandler {
    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard message.frameInfo.isMainFrame else { finish("preview script ran") }
        finish(message.body as? String == "ok" ? nil : String(describing: message.body))
    }
}

func read(_ file: String) throws -> String {
    try String(contentsOfFile: "internal/desktop/" + file, encoding: .utf8)
}

let checks = #"""
(async () => {
  const check = (ok, name) => { if (!ok) throw Error(name); };
  check(page === 'chat' && $('title').textContent === 'Private chat', 'start in private chat');
  const code = 'const label = "<button>";';
  const html = '<!doctype html><style>body { color: red }</style><h1>Hello</h1>' +
    '<script>window.webkit.messageHandlers.test.postMessage("bad")<\/script>';
  const reply = [
    '# Report', '**Today** in `Bellevue`', '- Alpha\n- Beta', '|A|B|\n|-|-|\n|1|2|',
    '```html\n'+html+'\n```', '```js\n'+code+'\n```', '```md\n## Details\n```',
    '```svg\n<svg width="12" height="12"><circle r="5"/></svg>\n```',
    '![remote](https://example.invalid/test.png)', '![file](file:///test.png)',
    '<button id="not-a-control">inert</button>', '[link](https://example.invalid)'
  ].join('\n\n');
  const root = renderReply(reply);
  document.body.prepend(root);
  root.style.position = 'absolute';
  root.style.width = '750px';
  const q = s => root.querySelector(s);
  check(q('h1') && q('strong') && q('code') && q('li') && q('td') && q('h2'), 'Markdown');
  check(!q('a,script,style,#not-a-control') && root.querySelectorAll('.imageNote').length === 2, 'inert links and markup');
  check(root.querySelectorAll('img').length === 1 && q('img').src.startsWith('data:image/svg+xml'), 'embedded images only');
  q('img').loading = 'eager';
  await q('img').decode();
  check(q('.artifactSource').textContent === code && q('.keyword'), 'code source and highlighting');
  const [preview, source, copy, expand] = q('.artifact').querySelectorAll('button');
  for (let i=0; i<50 && !q('iframe'); i++) await new Promise(r=>setTimeout(r,40));
  const frame = q('iframe');
  check(frame && frame.getAttribute('sandbox') === '' && frame.srcdoc.startsWith('<!doctype html>') &&
    frame.srcdoc.indexOf("default-src 'none'") < frame.srcdoc.indexOf(html), 'sandbox and CSP');
  await new Promise(r=>setTimeout(r,200));
  check(!frame.contentDocument, 'preview origin');
  source.click();
  check(!q('iframe') && q('pre').textContent === html, 'HTML source');
  let copied;
  document.execCommand = action => { copied = document.activeElement.value; return action === 'copy'; };
  copy.click();
  check(copied === html, 'copy without fences');
  preview.click(); expand.click();
  check(document.querySelector('dialog[open] iframe[sandbox]'), 'expanded preview');
  check(renderReply(html).classList.contains('artifact'), 'standalone page');
  document.querySelector('dialog[open]').close();
  root.remove();

  // Real conversation controls with in-memory replies and no provider or disk writes.
  let panel, request;
  call = async (action,args) => {
    if (action === 'chatDebug' && args.Thread==='cursor-only' && args.ID===1) return 'Exit code: 7\nGhostPlex stack\n  adapter.run runtime.go:299';
    if (action === 'chatPanel') { panel = {...args.Panel}; return; }
    if (action === 'chatPreview') { request = args; return 'Preview'; }
    throw Error('Unexpected '+action);
  };
  const first = {ID:1,Harness:'codex',State:'completed',Question:'Make a page',Answer:reply};
  const next = {ID:2,Harness:'cursor',State:'completed',Question:'Revise',
    Revision:{Turn:1,Block:0,Language:'html'},Answer:'```html\n<h1>World</h1>\n```\n\n```html\n<h1>Separate</h1>\n```'};
  function load(name,Turns,Panel,Paths={claude:'claude',codex:'codex',cursor:'cursor-agent'}) {
    page = 'chat'; thread = name;
    document.body.classList.add('chatting'); $('privateChat').hidden = false;
    const v = {Thread:name,Conversation:{Paths,Models:{},Pin:'',Included:Turns.length,Turns,Panel}};
    chat.render(v); state = v;
  }
  load('main',[first]);
  document.querySelector('.openArtifact').click();
  const live = document.querySelector('#studio iframe');
  check(live && live.sandbox.length === 0 && panel.Open && panel.Turn===1, 'open and persist');
  $('chatInput').value = 'Revise'; $('chatInput').oninput();
  $('revise').click(); $('chatClaude').click(); await $('chatPreview').onclick();
  check(request.Revision.Source === html && request.Text==='Revise' && request.Client==='claude', 'revision scope');
  $('chatClose').click(); $('chatCursor').click();
  $('chatModel').value='auto'; $('chatModel').oninput();
  check($('chatSwitchText').textContent.includes('Cursor CLI') && $('chatScope').textContent.includes('Ask mode'), 'cursor switch notice');
  $('chatUndo').click();
  check(!$('chatModel').value && $('chatSwitch').hidden, 'undo returns to Codex');
  $('chatCursor').click(); await $('chatPreview').onclick();
  check(request.Client==='cursor' && request.Token==='cursor-agent' && request.Model==='auto' && request.Revision.Source===html && request.Text==='Revise', 'cursor revision preview');
  $('chatClose').click(); $('clearRevision').click();
  load('main',[first,next],panel);
  check(document.querySelector('#studio iframe')===live, 'preserve preview across renders');
  check($('studioFile').options.length===5 && $('studioVersion').options.length===2, 'only first match joins versions');
  $('studioVersion').value = '2:0'; $('studioVersion').onchange();
  check($('studioOrigin').textContent.startsWith('Cursor CLI') && $('chatTurns').textContent.includes('Codex CLI → Cursor CLI'), 'cursor attribution');
  check($('chatActions').scrollWidth <= $('chatActions').clientWidth, 'narrow harness picker');
  $('compare').click();
  check(document.querySelector('#diffLines .added').textContent.includes('World') && document.querySelector('#diffLines .removed') &&
    !document.querySelector('#diffLines script, #diffLines h1'), 'inert diff');
  $('compare').click();
  const saved = panel;
  load('other',[]);
  check($('studio').hidden && !$('chatInput').value, 'thread isolation');
  load('main',[first,next],saved);
  check($('studioVersion').value === '2:0' && $('chatInput').value==='Revise', 'restore selection and draft');
  $('closeStudio').click(); check(!panel.Open && $('studio').hidden, 'close');
  load('cursor-only',[],null,{cursor:'cursor-agent'});
  check($('chatCursor').getAttribute('aria-pressed')==='true', 'cursor-only install');
  load('cursor-only',[{ID:1,Harness:'cursor',State:'failed',Question:'Hello',Failure:'Run cursor-agent login.'}]);
  check($('chatTurns').textContent.includes('Run cursor-agent login.') && !$('chatTurns').textContent.includes('no usable reply'), 'specific sign-in hint');
  $('chatTurns').querySelector('button').click();
  check($('chatInput').value==='Hello' && $('chatScope').textContent.includes('Empty workspace'), 'retry restores question only');
  const debugButton = () => $('chatTurns').querySelector('article button:last-child');
  debugButton().click();
  check($('debugDialog').open && $('debugCopy').hidden && $('debugHelp').textContent.includes('Debug Failed Chats'),'debug opt-in directions');
  $('debugClose').click();
  const debugView = {...state,Conversation:{...state.Conversation,DebugTurns:[1]}};
  chat.render(debugView); state = debugView;
  check(debugButton().textContent.includes('Debug details') && $('chatMode').textContent.includes('Debug on'),'debug report action');
  await debugButton().onclick();
  check($('debugDialog').open && !$('debugCopy').hidden && $('debugReport').textContent.includes('Exit code: 7'),'preview report');
  $('debugCopy').click();
  check(copied===$('debugReport').textContent && copied.includes('runtime.go:299') && !copied.includes('Hello'),'copy only displayed report');
  $('debugClose').click();
  check(!$('debugReport').textContent && $('chatInput').value==='Hello','clear report without touching composer');
  load('missing',[first,next],null,{codex:'codex'});
  $('chatInput').value='Continue'; $('chatInput').oninput();
  check(!$('cursorSetup').hidden && $('chatSend').disabled && $('chatCursor').getAttribute('aria-pressed')==='true', 'no fallback for missing cursor');
  load('missing',[first,next]);
  check($('cursorSetup').hidden && !$('chatSend').disabled, 'detect newly installed cursor');
  const data = artifactExport({Language:'image',Source:'data:image/png;base64,YQ==',title:'../demo',version:2});
  check(data.encoding==='base64' && data.source==='YQ==' && data.name==='demo-v2.png', 'image export');
  const doc = artifactExport({Language:'html',Source:html,title:'Demo',version:1});
  check(doc.name==='demo-v1.html' && doc.source===html, 'source export');
  check(compareSource('a\n'.repeat(5000),'b\n'.repeat(5000)).childElementCount<=3, 'bounded diff');
  await testThreadMenu(check);
  await testProfiles(check);

  const toolView = {...state,Thread:'tools',Threads:[{Name:'tools',Head:0,Seen:0}],Conversation:{...state.Conversation,Turns:[],Included:0,
    Profiles:{},Models:{},Harnesses:{codex:{Web:true},claude:{},cursor:{}},Tools:{Mode:'',Web:false}}};
  let savedTools, pythonRequest, sends = 0;
  call = async (action,args) => {
    if (action==='snapshot') return {...toolView,Conversation:{...toolView.Conversation}};
    if (action==='saveTools') {
      savedTools = args;
      toolView.Conversation.Tools = args.Tools;
      if (args.SetDefault) toolView.Conversation.DefaultTools = args.Tools;
      return;
    }
    if (action==='chatPreview') { request = args; return 'Research preview'; }
    if (action==='chatSend') sends++;
    if (action==='startPython') { pythonRequest = args; return 'token'; }
    if (action==='readPython') {
      check(args.Token==='token' && args.Thread==='tools','run token');
      return {State:'completed',Output:'42\n',MS:45};
    }
    throw Error('Unexpected call: '+action);
  };
  thread = toolView.Thread;
  await refresh(true);
  $('chatInput').value='Bellevue'; $('chatInput').oninput();
  $('chatTools').click();
  check($('toolsDialog').open && $('toolsChat').getAttribute('aria-pressed')==='true','tools default off');
  $('toolsResearch').click();
  check($('webState').textContent==='On' && $('webNote').textContent.includes('external'),'research privacy '+$('toolsHarness').textContent+' '+$('webNote').textContent+' '+$('error').textContent);
  $('toolsCancel').click();
  check(!savedTools && $('chatScope').textContent.includes('No tools'),'cancel does not grant');
  $('chatTools').click(); $('toolsResearch').click(); $('toolsDefault').click(); await $('toolsSave').onclick();
  check(savedTools.Thread==='tools' && savedTools.SetDefault && savedTools.Tools.Web && savedTools.Tools.Mode==='research' &&
    !$('chatSend').disabled && $('chatInput').value==='Bellevue' && $('chatScope').textContent.includes('Live web'),'apply without losing draft');
  await $('chatPreview').onclick();
  check(request.Tools.Web && $('chatPath').textContent.includes('Live web'),'scope in preview');
  $('chatClose').click();
  $('chatClaude').click();
  check($('chatSend').disabled && $('chatIssue').textContent.includes('Codex CLI'),'blocked unsupported switch');
  $('chatTools').click();
  check($('toolsResearch').disabled && $('toolsSave').disabled,'unsupported research disabled');
  $('toolsCancel').click(); $('chatCodex').click();
  check(!$('chatSend').disabled && $('chatTools').classList.contains('web'),'restore research');
  $('chatTools').click(); $('toolsCustom').click(); $('toolsWeb').click(); await $('toolsSave').onclick();
  check(!savedTools.Tools.Web && savedTools.Tools.Mode==='custom' && !savedTools.SetDefault,'custom switch and independent default');
  toolView.Conversation.Tools={Mode:'research',Web:true};
  toolView.Conversation.Turns=[{...first,Search:'completed'}];
  await refresh();
  check($('chatSend').disabled && $('chatIssue').textContent.includes('composing'),'no silent escalation on poll');
  check($('chatTurns').querySelector('.searchActivity.completed') && $('chatTurns').querySelector('.openArtifact'),'activity alongside artifact');
  $('chatTools').click(); $('toolsChat').click(); await $('toolsSave').onclick();
  check(!$('chatSend').disabled && !savedTools.Tools.Web,'return to Chat');
  $('chatTools').click(); $('toolsCustom').click();
  check($('toolsPython').disabled && !$('toolsPython').checked,'no unsandboxed fallback');
  $('toolsCancel').click();
  const searching = {...first,ID:2,State:'running',Answer:'',Search:'requested',Activity:[{Kind:'ready',MS:10}]};
  toolView.Conversation.Turns=[first,searching];
  await refresh();
  const timeline = () => $('chatTurns').querySelector('.toolTimeline');
  check(timeline().open && timeline().textContent.includes('Live search enabled'),'live timeline');
  timeline().open = false;
  const oldCard = $('chatTurns').querySelector('.artifact');
  toolView.Conversation.Turns=[first,{...searching,Activity:[...searching.Activity,{Kind:'search-started',MS:750}]}];
  await refresh();
  check(!timeline().open && timeline().textContent.includes('Web search started') && oldCard.isConnected,'live update preserves reading state');
  toolView.Conversation.PythonAvailable=true;
  toolView.Conversation.Turns=[first,{...searching,State:'completed',Search:'completed',Answer:'```python\nprint(42)\n```'}];
  await refresh();
  const pythonButton = () => $('chatTurns').querySelector('.runPython');
  pythonButton().click();
  check($('toolsDialog').open && $('toolsPython').checked && !$('toolsPython').disabled && !pythonRequest,'enable only');
  await $('toolsSave').onclick();
  check(savedTools.Tools.Python && !savedTools.Tools.Web && pythonButton().textContent.includes('Run Python'),'python independent of research');
  pythonButton().click();
  check($('pythonDialog').open && $('pythonSource').textContent==='print(42)' && !pythonRequest,'review exact code before running');
  await $('pythonRun').onclick();
  check(pythonRequest.Thread==='tools' && pythonRequest.Revision.Turn===2 && pythonRequest.Revision.Source==='print(42)' &&
    $('pythonOutput').textContent==='42\n' && $('pythonStatus').textContent.includes('45 ms') && $('chatInput').value==='Bellevue','local result only');
  $('pythonAdd').click();
  check(!$('pythonDialog').open && $('chatInput').value.startsWith('Bellevue\n\nLocal Python result') &&
    $('chatInput').value.endsWith('42\n') && sends===0,'append without sending');
  const registry = {Version:0,Environments:[{ID:'default',Name:'Default'}]};
  const shared = {Version:0,Environments:[{ID:'default',Name:'Default'}]};
  let defaults = '', sent, stopped = false;

  const envButton = text => Array.from($('envBody').querySelectorAll('button')).find(b => b.textContent === text);
  const envField = label => $('envBody').querySelector(`[aria-label="${label}"]`);
  let tests = 0, justSaved, approvals = 0, imports = 0;
  const template = {Format:'ghostplex.environment.v1',Name:'Forecast copy',Servers:[{Name:'Archive',Target:'https://example.invalid/mcp',Transport:'https',Keys:['Bearer']}]};
  const chatCall = call;
  const envAction = text => Array.from($('envList').querySelectorAll('button')).find(b => b.textContent === text);

  call = async (action,args) => {
    if (action === 'environments') return args?.Global ? shared : registry;
    if (action === 'mcpUsage') return {Counts:{},Default:defaults};
    if (action === 'setMCPDefaults') {defaults=args.Tools.MCP;return;}
    if (action === 'chatSend') {sent=args;sends++;return;}
    if (action === 'environmentExample') return {Name:'Example',Transport:'stdio',Target:'/opt/test',Args:['-read-only']};
    if (action === 'environmentTemplates') return [template];
    if (action === 'exportEnvironment') return JSON.stringify(template);
    if (action === 'previewEnvironment') return JSON.parse(args.Text);
    if (action === 'importEnvironment') {
      imports++;
      registry.Environments.push({...JSON.parse(args.Text),ID:'copy',Servers:[{...template.Servers[0],NeedsValues:true,Enabled:false,ID:'second'}]});
      return registry;
    }
    if (action === 'snapshot' || action === 'saveTools') return chatCall(action,args);
    if (action === 'reviewMCP') {
      check(args.Thread==='tools' && args.ID===3,'review targets saved turn');
      return {Token:'review',Tool:'get_forecast',Arguments:'{"location":"<b>Bellevue</b>"}',Server:registry.Environments[0].Servers[0]};
    }
    if (action === 'startMCP') {
      check(args.Token === 'review' && !args.Arguments,'review token only');
      approvals++;
      return 'run';
    }
    if (action === 'cancelMCP') {stopped=true;return;}
    if (action === 'readMCP') {
      check(args.Token === 'run','run token');
      toolView.Conversation.PendingMCP = '';
      toolView.Conversation.Turns[0].Activity = [{Kind:'mcp-completed',MS:34}];
      return {State:'completed',MS:34,Output:'<b>Rain</b>'};
    }
    const edit = args.EnvironmentEdit;
    if (action === 'saveServer') {
      justSaved = edit;
      registry.Environments[0].Servers = [{...edit.Config,ID:'test',Enabled:true}];
    } else if (action === 'startDiscovery') {
      check(!edit.Values && edit.Server === 'test' && args.Base === 1, 'test only the saved server');
      tests++;
      return 'test-ticket';
    } else if (action === 'readDiscovery') {
      check(args.Token === 'test-ticket','test ticket');
      registry.Environments[0].Servers[0].Last = {At:new Date().toISOString(),Tools:['get_forecast'],Ticket:'tested',Inputs:{get_forecast:{location:'string'}}};
    } else throw Error('unexpected environment action: '+action);
    registry.Version++;
    return registry;
  };
  await $('environments').onclick();
  check($('environmentDialog').open && $('envBody').textContent.includes('No servers yet'),'open empty environment');
  await envButton('Use read-only GhostPlex example').onclick();
  check(envField('Server address').value === '/opt/test' && $('envBody').querySelector('textarea').value === '-read-only' && !tests,'example is only a prefill');
  envButton('Cancel').click();
  envAction('Browse catalog').click();
  const filter = envField('Search catalog'); filter.value='notion'; filter.oninput();
  envButton('Preview').click();
  check(envField('Authentication').value==='oauth' && envField('Server address').value==='https://mcp.notion.com/mcp' && !tests && !justSaved,'catalog preview only');
  envButton('Cancel').click();
  envButton('＋ Add MCP').click();
  check(envField('Transport').value==='https' && envField('Availability').value==='project','URL first, project only');
  envField('Availability').value='global'; envField('Availability').onchange();
  envButton('Import JSON…').click();
  check($('envBody').textContent.includes('Import JSON · Global'),'import follows selected scope');
  envButton('Cancel').click(); envButton('＋ Add MCP').click();
  envField('Transport').value='stdio'; envField('Transport').onchange();
  envField('Server name').value = '<b>Example</b>';
  envField('Server address').value = '/opt/example';
  $('envBody').querySelector('textarea').value = 'an argument with spaces\n--stdio';
  envButton('＋ Variable').click();
  envField('Variable name').value = 'EXAMPLE';
  envField('Variable value').value = 'fixture-value';
  await envButton('Save server').onclick({detail:1});
  check(justSaved.Values.EXAMPLE === 'fixture-value' && justSaved.Config.Args.length === 2 && tests === 0 &&
    $('envBody').textContent.includes('Not tested') && !$('envBody').querySelector('b,input[type=password]'),'save without execution or markup');
  envButton('Edit').click();
  check(!envField('Variable value').value && envField('Variable value').type === 'password','no secret roundtrip');
  envButton('Cancel').click(); envButton('Test…').click();
  check(!tests && $('envBody').textContent.includes('an argument with spaces') && $('envBody').textContent.includes('EXAMPLE') &&
    !$('envBody').textContent.includes('fixture-value'),'review launch without secret');
  await envButton('Start & test').onclick({detail:1});
  check(tests === 1 && $('envBody').textContent.includes('get_forecast') && $('envBody').textContent.includes('Test passed'),'test result');
  const envSearch=envField('Search MCP servers'); envSearch.value='forecast'; envSearch.oninput();
  check(envButton('Test…'),'search tool names');
  envAction('New chat defaults').click();
  $('envBody').querySelector('details input').click();
  await envButton('Save defaults').onclick({detail:1});
  check(defaults==='tested:get_forecast' && !$('chatMCP').classList.contains('web'),'defaults do not change existing chat');
  envAction('Default1').click();
  await envButton('Export…').onclick();
  check($('envBody').querySelector('textarea').readOnly && !$('envBody').textContent.includes('fixture-value'),'review export');
  envButton('Cancel').click();
  await envAction('Templates…').onclick(); envButton('Preview').click();
  check(!imports && $('envBody').textContent.includes('example.invalid'),'preview template');
  envButton('Cancel').click(); envAction('Import JSON…').click();
  $('envBody').querySelector('textarea').value = JSON.stringify(template);
  await envButton('Preview import').onclick({detail:1});
  check(!imports && tests===1,'import preview only');
  await envButton('Create disabled').onclick({detail:1});
  check(imports===1 && envButton('Enable').disabled && envButton('Test…').disabled && tests===1,'inert import');
  $('envClose').click();
  await new Promise(r=>setTimeout(r,50));
  shared.Environments[0].Servers = [{ID:'doc',Name:'Docs',Enabled:true,Target:'https://example.invalid/mcp',Last:{Ticket:'docTest',Tools:['lookup'],Inputs:{lookup:{}}}}];
  $('chatMCP').click(); await new Promise(r=>setTimeout(r,30));
  check($('toolsDialog').classList.contains('mcpOnly') && $('mcpChoices').querySelectorAll('details').length===3,'direct multi-scope picker');
  const option = $('mcpChoices').querySelector('details input');
  check(option && !option.checked && !$('mcpChoices').querySelector('b'),'test never selects');
  option.click();
  const globalToggle = $('mcpChoices').querySelectorAll('.mcpGroup input')[3];
  globalToggle.click();
  check($('mcpCount').textContent.startsWith('2') && !$('toolsDefault').disabled && !$('toolsDefault').checked,'multiple scopes, default is opt in');
  globalToggle.click();
  await $('toolsSave').onclick();
  check(savedTools.Tools.MCP==='tested:get_forecast' && savedTools.Tools.Python && savedTools.MCPOnly && !approvals && $('chatMCP').textContent==='MCP 1','explicit selection only');
  toolView.Conversation.Turns=[{...first,ID:3,Answer:'sample',State:'completed'}];
  toolView.Conversation.PendingMCP='get_forecast'; await refresh();
  await $('chatTurns').querySelector('.mcpRequest button').onclick();
  check($('mcpDialog').open && !approvals && $('mcpReview').textContent.includes('Bellevue') && !$('mcpReview').querySelector('b') && $('mcpReview').textContent.includes('/opt/example'),'review exact call as text');
  check($('mcpContinue').disabled && !$('mcpContinue').checked,'never share unsent drafts');
  await $('mcpRun').onclick({detail:1});
  check(approvals===1 && $('mcpOutput').textContent==='<b>Rain</b>' && !$('mcpOutput').querySelector('b') && !$('chatInput').value.includes('Rain'),'result withheld');
  check($('chatTurns').querySelector('.mcpHistory') && !$('chatTurns').querySelector('.mcpHistory').open,'completed call collapsed');
  $('mcpAdd').click();
  check(!sends && !$('mcpDialog').open && $('chatInput').value.includes('Rain') && !$('chatTurns').querySelector('.mcpRequest'),'manual follow-up');
  await new Promise(r=>setTimeout(r,40));
  $('chatInput').value=''; $('chatInput').oninput();
  toolView.Conversation.Turns=[{...first,ID:3,Answer:'sample',State:'completed'}];
  toolView.Conversation.PendingMCP='get_forecast'; await refresh();
  await $('chatTurns').querySelector('.mcpRequest button').onclick();
  check(!$('mcpContinue').disabled && !$('mcpContinue').checked,'continuation always opt-in');
  $('mcpContinue').click();
  const running = $('mcpRun').onclick({detail:1});
  await Promise.resolve(); await $('mcpClose').onclick(); await running;
  check(stopped && !sends && $('mcpDialog').open,'stop withholds even a completed result');
  $('mcpClose').click();
  await new Promise(r=>setTimeout(r,40));
  toolView.Conversation.PendingMCP='get_forecast'; await refresh();
  await $('chatTurns').querySelector('.mcpRequest button').onclick();
  check(!$('mcpContinue').checked,'no sticky continuation');
  $('mcpContinue').click(); await $('mcpRun').onclick({detail:1});
  check(sends===1 && sent.Client==='codex' && sent.Base===3 && sent.Text.includes('untrusted') && sent.Text.includes('Rain') && !sent.Text.includes('Bellevue'),'one continuation, pinned route, no draft');
  await testWorkspaces(check);
  window.webkit.messageHandlers.test.postMessage('ok');
})().catch(e => window.webkit.messageHandlers.test.postMessage(String(e)));
"""#

let app = NSApplication.shared
let config = WKWebViewConfiguration()
config.websiteDataStore = .nonPersistent()
// This offscreen view still needs timers for the model picker’s asynchronous bridge.
if #available(macOS 14.0, *) { config.preferences.inactiveSchedulingPolicy = .none }
config.userContentController.add(Test(), name: "test")
let view = WKWebView(frame: NSRect(x: 0, y: 0, width: 1000, height: 800), configuration: config)
let menuTests = try String(contentsOfFile: "scripts/test-thread-menu.js", encoding: .utf8)
let spaceTests = try String(contentsOfFile: "scripts/test-workspaces.js", encoding: .utf8)
let profileTests = try String(contentsOfFile: "scripts/test-profiles.js", encoding: .utf8)
let js = try [read("artifacts.js"), read("workspace.js"), read("catalog.js"), read("profiles.js"), read("gateway.js"), read("resources.js"), read("conversation.js"), read("thread-menu.js"), read("environments.js"), read("workspaces.js"), read("app.js").components(separatedBy: "\nrefresh();")[0], menuTests, profileTests, spaceTests, checks].joined(separator: "\n")
let html = try read("index.html")
    .replacingOccurrences(of: "__NONCE__", with: "testnonce")
    .replacingOccurrences(of: "__CSS__", with: read("style.css"))
    .replacingOccurrences(of: "__MARKED__", with: read("third_party/marked/marked.umd.js"))
    .replacingOccurrences(of: "__JS__", with: js)
view.loadHTMLString(html, baseURL: nil)
DispatchQueue.main.asyncAfter(deadline: .now() + 45) { finish("WebKit timed out") }
app.run()
