'use strict';

// Format only completed private replies. The original string remains the source
// for history, handoffs and drafts. Never put provider markup in the dashboard.
function renderReply(answer, make = artifact) {
  const text = answer.trim();
  if (/^(?:<!doctype\s+html\b|<html\b)/i.test(text)) return make('html', answer);
  if (/^(?:<\?xml[^>]*>\s*)?<svg\b/i.test(text) && /<\/svg>$/i.test(text)) return make('svg', answer);
  if (embeddedImage(text)) return make('image', text);
  return markdown(answer,false,make);
}

function embeddedImage(url) {
  return /^data:image\/(?:png|jpe?g|gif|webp|avif|svg\+xml);base64,[a-z\d+/]+=*$/i.test(url) ||
    /^data:image\/svg\+xml(?:;charset=utf-8|;utf8)?,.+/i.test(url);
}

function imagePreview(url, alt) {
  const image = el('img','replyImage');
  image.alt = literal(alt || 'Embedded image');
  image.loading = 'lazy';
  image.onerror = () => image.replaceWith(el('span','imageNote','Image unavailable · '+image.alt));
  image.src = url;
  return image;
}

// Use the lexer, not the HTML renderer. Tags are fixed here, never chosen by
// raw HTML in the message. Even ordinary links are inert and show their target.
function markdown(source, documentPreview = false, make = artifact) {
  const root = el('div','richText');
  let budget = 6000, cards = 0;
  function append(parent, tokens) {
    for (const t of tokens) {
      if (--budget < 0) throw Error('Long document');
      let node;
      switch (t.type) {
        case 'space': continue;
        case 'heading': node = el('h'+t.depth); break;
        case 'paragraph': node = el('p'); break;
        case 'blockquote': case 'strong': case 'em': case 'del': case 'br': case 'hr':
          node = el(t.type); break;
        case 'codespan': parent.append(el('code','',t.text)); continue;
        case 'checkbox': parent.append(t.checked ? '☑ ' : '☐ '); continue;
        case 'list':
          node = el(t.ordered ? 'ol' : 'ul');
          if (t.ordered) node.start = t.start;
          append(node,t.items);
          break;
        case 'list_item': node = el('li'); break;
        case 'table': {
          const wrap = el('div','tableWrap'), table = el('table');
          for (const row of [t.header,...t.rows]) {
            const tr = el('tr');
            for (const cell of row) {
              if (--budget < 0) throw Error('Long table');
              const td = el(cell.header ? 'th' : 'td');
              append(td,cell.tokens);
              tr.append(td);
            }
            table.append(tr);
          }
          wrap.append(table);
          parent.append(wrap);
          continue;
        }
        case 'link':
          node = el('span','replyLink');
          append(node,t.tokens);
          if (t.text !== t.href && t.href !== 'mailto:'+t.text) node.append(literal(` (${t.href})`));
          parent.append(node);
          continue;
        case 'image':
          parent.append(embeddedImage(t.href) && ++cards <= 16 ?
            (documentPreview ? imagePreview(t.href,t.text) : make('image',t.href,t.text)) :
            el('span','imageNote',`Image not loaded · ${t.text || 'Image'} (${t.href})`));
          continue;
        case 'code': {
          const lang = (t.lang || '').split(/\s+/)[0].toLowerCase();
          // Don't recursively build preview cards inside document previews.
          parent.append(documentPreview || ++cards > 16 ? el('pre','',t.text) : make(lang,t.text));
          continue;
        }
        case 'text':
          if (t.tokens) append(parent,t.tokens);
          else parent.append(literal(t.text));
          continue;
        default: parent.append(literal(t.text ?? t.raw)); continue;
      }
      if (t.tokens) append(node,t.tokens);
      parent.append(node);
    }
  }
  try {
    append(root,marked.lexer(source));
    if (root.hasChildNodes()) return root;
  } catch (_) { /* Keep malformed or unusually complex responses readable. */ }
  return el('p','',source);
}

// srcdoc inherits the parent's policy (including permission for inline CSS).
// Give it its own stricter policy before any supplied content, and no sandbox
// exceptions: no scripts, same origin, popups, forms or native bridge access.
function htmlPreview(source) {
  const frame = el('iframe');
  frame.setAttribute('sandbox','');
  frame.referrerPolicy = 'no-referrer';
  frame.title = 'Static HTML preview';
  frame.srcdoc = `<!doctype html><meta charset="utf-8">
    <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'">
    <meta name="referrer" content="no-referrer">` + source;
  return frame;
}

// Keep off-screen history from accumulating live web views. The placeholder
// retains its height so that loading a preview never moves the conversation.
const previewObserver = new IntersectionObserver(entries => {
  for (const {target,isIntersecting} of entries) {
    if (!target.isConnected || !target.classList.contains('htmlPreview')) continue;
    if (isIntersecting && !target.firstChild) target.append(htmlPreview(target.source));
    if (!isIntersecting) target.replaceChildren();
  }
}, {rootMargin:'300px'});

function artifact(lang, source, alt, mode = 'inline', startOnSource = false) {
  const expanded = mode === 'dialog';
  const html = lang === 'html' || lang === 'htm';
  const md = lang === 'md' || lang === 'markdown';
  const svg = lang === 'svg' && /^\s*(?:<\?xml[^>]*>\s*)?<svg\b/i.test(source);
  const image = embeddedImage(source.trim()) && /^(image|png|jpg|jpeg|webp|gif|svg|avif)?$/.test(lang);
  const visual = html || md || svg || image;
  const label = html ? 'HTML' : md ? 'Markdown' : image ? 'Image' : svg ? 'SVG' : lang || 'Code';
  const card = el('div','artifact'), bar = el('div','row artifactBar'), body = el('div','artifactBody');
  bar.append(el('strong','artifactLabel',label));
  if (html) bar.append(el('span','staticNote','Static · offline'));
  let sourceMode;
  const preview = button('Preview',() => show(false)), code = button('Source',() => show(true));
  if (visual) {
    const tabs = el('div','row format');
    tabs.append(preview,code);
    bar.append(tabs);
  }
  const copy = button('Copy',() => copySource(copy,source),'end');
  copy.title = 'Copy source';
  bar.append(copy,button(expanded ? 'Close' : 'Expand',() => {
    if (expanded) return card.closest('dialog').close();
    const dialog = el('dialog','artifactDialog');
    dialog.setAttribute('aria-label',literal(label+' artifact'));
    dialog.append(artifact(lang,source,alt,'dialog',sourceMode));
    dialog.onclose = () => dialog.remove();
    document.body.append(dialog);
    dialog.showModal();
  }));
  function show(asSource) {
    if (sourceMode === asSource) return;
    sourceMode = asSource;
    preview.setAttribute('aria-pressed',!asSource);
    code.setAttribute('aria-pressed',asSource);
    previewObserver.unobserve(body);
    body.replaceChildren();
    if (asSource) body.append(sourceView(lang,source));
    else if (md) body.append(markdown(source,true));
    else if (html) {
      body.source = source;
      if (mode !== 'inline') body.append(htmlPreview(source));
      else previewObserver.observe(body);
    } else {
      // Standalone SVG images require an XML namespace, unlike inline HTML SVG.
      const drawing = s => s.replace(/<svg\b[^>]*>/i,tag => /\sxmlns\s*=/.test(tag) ? tag : tag.replace('<svg','<svg xmlns="http://www.w3.org/2000/svg"'));
      const url = image ? source.trim() : 'data:image/svg+xml;charset=utf-8,'+encodeURIComponent(drawing(source));
      body.append(imagePreview(url,alt || label));
    }
    body.classList.toggle('htmlPreview',html && !asSource);
    body.scrollTop = body.scrollLeft = 0;
  }
  card.append(bar,body);
  show(!visual || startOnSource);
  return card;
}

function copyText(parent,source) {
  // WKWebView doesn't always expose the async clipboard on about:blank.
  const field = el('textarea','artifactCopy');
  field.readOnly = true;
  field.value = source;
  parent.append(field);
  field.focus({preventScroll:true});
  field.select();
  let copied = false;
  try { copied = document.execCommand('copy'); } catch (_) { /* manual fallback */ }
  field.remove();
  return copied;
}

function copySource(button,source) {
  const copied = copyText(button.parentNode,source);
  button.focus({preventScroll:true});
  button.textContent = copied ? 'Copied' : 'Select source and press ⌘C';
  setTimeout(() => { button.textContent = 'Copy'; },2000);
}

// Lightweight lexical accents only: no eval, HTML strings or language plugins.
function sourceView(lang,source) {
  const pre = el('pre','artifactSource');
  const text = literal(source);
  const markup = /^(html?|svg|xml|jsx|tsx)$/.test(lang);
  const pattern = markup ? /<\/?[\w:-]+|"[^"\n]*"|'[^'\n]*'/g :
    /\/\/[^\n]*|#[^\n]*|"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'|`[^`\n]*`|\b(?:as|async|await|break|case|catch|class|const|continue|def|do|else|export|false|for|from|func|function|if|import|in|let|new|null|package|return|switch|throw|true|try|type|var|while|yield|\d+)\b/g;
  let offset = 0, count = 0;
  for (const match of text.matchAll(pattern)) {
    if (++count > 1200) break;
    const token = match[0];
    const cls = /^['"`]/.test(token) ? 'str' : /^[#/]/.test(token) ? 'comment' : 'keyword';
    pre.append(text.slice(offset,match.index),el('span',cls,token));
    offset = match.index + token.length;
  }
  pre.append(text.slice(offset));
  return pre;
}
