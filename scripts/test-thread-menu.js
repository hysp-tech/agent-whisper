// Loaded by test-artifacts.swift with the actual WebKit dashboard and a fake bridge.
async function testThreadMenu(check) {
  const menu = $('threadMenu');
  const row = name => document.querySelector(`[data-thread="${name}"]`);
  const more = name => row(name).querySelector('.threadMore');
  const action = label => [...menu.querySelectorAll('button')].find(b => b.textContent === label);
  const key = (key,shiftKey = false) => document.activeElement.dispatchEvent(new KeyboardEvent('keydown',{key,shiftKey,bubbles:true}));
  const tick = () => new Promise(r => setTimeout(r,0));
  const main = {Name:'main',Head:0,Seen:0,Description:'',Version:0};
  const plan = {Name:'plan',Head:4,Seen:2,DisplayName:'Launch plan',Description:'Milestones',Version:3};
  const archived = {Name:'old',Archived:true,Pinned:false,Head:2,Seen:2,Version:1};
  const v = {Project:'Example',Thread:'main',Threads:[main,plan,archived],Inbox:{Filter:'',New:2},Pending:0,
    Agents:[{Name:'codex',CanAssign:true,Thread:'plan',CanFollow:true}],
    Conversation:{Paths:{codex:'codex'},Models:{},Pin:'',Included:0,Turns:[]}};
  state = undefined; thread = 'main'; page = 'chat';
  render(v); state = v;
  $('chatInput').value = 'Private draft';
  $('chatInput').dispatchEvent(new Event('input'));
  const requests = [];
  call = async (action,args) => {
    requests.push({action,...args});
    if (action === 'createThread') {v.Threads.push({...main,Name:args.Thread});return;}
    if (action === 'snapshot' && args.Private) return {...v,Thread:args.Thread};
    if (action === 'snapshot' && args.Before === 5) return {...v,Thread:'plan',Conversation:null,
      Entries:[{rev:4,agent:'codex',kind:'message',text:'Published summary'}]};
    if (action === 'snapshot' && args.Thread==='plan') return {...v,Thread:'plan',Head:4,
      Conversation:null,Tracking:{handoffs:[]},LastPublished:{}};
    if (action === 'snapshot') return v;
    if (action !== 'editThread' && action !== 'seen') throw Error('Unexpected call: '+action);
  };
  const rightClick = new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:innerWidth-1,clientY:innerHeight-1});
  row('plan').querySelector('.threadLabel').dispatchEvent(rightClick);
  const rect = menu.getBoundingClientRect();
  check(rightClick.defaultPrevented && !menu.hidden && menu.querySelector('strong').textContent === '#plan' &&
    rect.width && rect.right<=innerWidth && rect.bottom<=innerHeight && !requests.length,'context menu target and bounds');
  key('ArrowUp'); check(document.activeElement===action('Archive thread'),'arrow wrap');
  key('Escape'); check(menu.hidden && document.activeElement===more('plan'),'return focus');
  key('F10',true); check(!menu.hidden,'keyboard menu');
  document.body.dispatchEvent(new Event('pointerdown',{bubbles:true})); check(menu.hidden,'outside dismissal');
  more('main').click(); check(!action('Archive thread') && !action('Branch from posts…'),'main and empty guards');
  more('main').click(); check(menu.hidden,'ellipsis toggles');
  let clipboard;
  document.execCommand = key => { clipboard = document.activeElement.value; return key==='copy'; };
  more('plan').click(); action('Copy thread ID').click(); check(clipboard==='plan','copy stable ID');
  more('plan').click(); action('Pin to top').click(); await tick();
  const pin = requests[0];
  check(pin.action==='editThread' && pin.Thread==='plan' && pin.Settings.Pinned && pin.Settings.Version===3 &&
    pin.Settings.DisplayName==='Launch plan' && pin.Settings.Description==='Milestones','targeted pin preserves metadata');
  more('plan').click(); action('Mark seen through r4').click(); await tick();
  check(requests.some(r => r.action==='seen' && r.Through.plan===4 && !r.Through.main),'seen boundary');
  more('plan').click(); action('Rename & settings…').click();
  const label = $('threadDisplayName');
  check(label.value==='Launch plan' && $('threadTitle').textContent.includes('#plan'),'edit target');
  label.value = 'x'.repeat(81); label.dispatchEvent(new Event('input',{bubbles:true}));
  check($('saveThread').disabled && !$('displayNameLimit').hidden,'name validation');
  label.value = 'Plan B'; label.dispatchEvent(new Event('input',{bubbles:true})); $('saveThread').click(); await tick();
  check(requests.some(r => r.Thread==='plan' && r.Settings?.DisplayName==='Plan B'),'rename keeps ID');
  more('plan').click(); action('Draft a post…').click();
  check($('threadTitle').textContent.includes('#plan · r4') && !$('postText').value,'private content not included');
  $('cancelThread').click();
  more('plan').click(); action('Assign work…').click();
  check($('assignThread').value==='plan' && !$('brief').value,'handoff target'); $('cancelAssign').click();
  more('plan').click(); action('Manage Follow…').click();
  check($('followers').querySelectorAll('input')[1].checked,'Follow for target'); $('cancelThread').click();
  more('plan').click(); action('Branch from posts…').click(); await tick();
  const branch = requests.at(-1);
  check(branch.Thread==='plan' && !branch.Private && branch.Before===5 && $('sourcePosts').textContent.includes('Published summary'),'branch shared posts only');
  $('cancelThread').click();
  $('archive').open = true;
  more('old').click(); check(!action('Pin to top') && action('Restore thread'),'archived actions');
  action('Restore thread').click(); await tick();
  check(requests.some(r => r.Thread==='old' && r.Settings?.Archived===false),'restore');
  check(page==='chat' && thread==='main' && $('chatInput').value==='Private draft','preserve current draft and selection');
  more('plan').click(); action('Open shared context').click(); await tick();
  check(state.Thread==='plan' && page==='thread' && $('error').hidden && $('title').textContent==='Launch plan · #plan' &&
    $('agents').textContent.includes('Codex'),'open shared with local name and agents');
  await row('main').querySelector('button').onclick();
  check(requests.at(-1).Private && state.Thread==='main' && !$('privateChat').hidden,'sidebar defaults to private from shared');
  await row('plan').querySelector('button').onclick();
  await $('toggleChat').onclick();
  check(!requests.at(-1).Private && page==='thread' && $('privateChat').hidden,'explicit shared timeline');
  $('addThread').click(); $('threadName').value='new-topic';
  $('threadName').dispatchEvent(new Event('input',{bubbles:true}));
  await $('saveThread').onclick();
  check(requests.at(-1).Private && state.Thread==='new-topic' && !$('privateChat').hidden,'new thread defaults to private from shared');
  more('main').click(); action('Open private chat').click(); await tick();
  check(state.Thread==='main' && page==='chat' && $('chatInput').value==='Private draft','reopen private chat');
}
