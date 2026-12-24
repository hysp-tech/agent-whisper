// Run `swift scripts/test-artifacts.swift` on macOS. Exercise the bundled
// renderer in WebKit without a project, clipboard write or provider process.
import AppKit
import WebKit

func finish(_ error: String? = nil) -> Never {
    if let error { print("FAIL: \(error)"); exit(1) }
    print("PASS: private reply artifacts, thread menu, harness profiles, model picker and debug reports")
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
let profileTests = try String(contentsOfFile: "scripts/test-profiles.js", encoding: .utf8)
let js = try [read("artifacts.js"), read("workspace.js"), read("catalog.js"), read("profiles.js"), read("conversation.js"), read("thread-menu.js"), read("app.js").components(separatedBy: "\nrefresh();")[0], menuTests, profileTests, checks].joined(separator: "\n")
let html = try read("index.html")
    .replacingOccurrences(of: "__NONCE__", with: "testnonce")
    .replacingOccurrences(of: "__CSS__", with: read("style.css"))
    .replacingOccurrences(of: "__MARKED__", with: read("third_party/marked/marked.umd.js"))
    .replacingOccurrences(of: "__JS__", with: js)
view.loadHTMLString(html, baseURL: nil)
DispatchQueue.main.asyncAfter(deadline: .now() + 12) { finish("WebKit timed out") }
app.run()
