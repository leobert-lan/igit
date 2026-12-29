export function escapeHtml(s) {
  return String(s ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

export function showToast(message, opts = {}) {
  const stack = document.getElementById('toastStack');
  const el = document.createElement('div');
  el.className = 'toast';
  el.innerHTML = `
    <span style="flex:1">${escapeHtml(message)}</span>
    ${opts.onUndo ? '<button class="toast-undo">撤销</button>' : ''}
    <button class="mini-btn" aria-label="关闭">✕</button>
  `;
  if (opts.onUndo) {
    el.querySelector('.toast-undo').onclick = () => {
      el.remove();
      opts.onUndo();
    };
  }
  el.querySelector('.mini-btn').onclick = () => el.remove();
  stack.appendChild(el);
  setTimeout(() => { if (el.isConnected) el.remove(); }, opts.onUndo ? 6000 : 3500);
}

let currentModalOnClose = null;

export function openModal(html, opts = {}) {
  const backdrop = document.getElementById('modalBackdrop');
  const card = document.getElementById('modalCard');
  currentModalOnClose = typeof opts.onClose === 'function' ? opts.onClose : null;
  card.classList.remove('modal-card-lg');
  card.innerHTML = html;
  backdrop.classList.remove('hidden');
}

/**
 * 关闭当前弹窗。传入 { silent: true } 时跳过 onClose，避免成功分支误触取消回调。
 */
export function closeModal(opts = {}) {
  const onClose = currentModalOnClose;
  currentModalOnClose = null;
  document.getElementById('modalCard').classList.remove('modal-card-lg');
  document.getElementById('modalBackdrop').classList.add('hidden');
  if (onClose && !opts.silent) onClose();
}

export function wireModalBackdrop() {
  const backdrop = document.getElementById('modalBackdrop');
  backdrop.addEventListener('click', (e) => {
    if (e.target === backdrop) closeModal();
  });
}

export function renderDiffHtml(raw) {
  if (!raw) return '<div class="code-view muted">无差异内容</div>';
  const lines = raw.split('\n');
  return `<div class="diff-view">${lines.map((line) => {
    let cls = 'diff-line';
    if (line.startsWith('@@')) cls += ' diff-hunk';
    else if (line.startsWith('+') && !line.startsWith('+++')) cls += ' diff-add';
    else if (line.startsWith('-') && !line.startsWith('---')) cls += ' diff-del';
    return `<div class="${cls}">${escapeHtml(line || ' ')}</div>`;
  }).join('')}</div>`;
}

// 轻量安全 Markdown 渲染器（纯转义 + 常见标题/代码块/列表/引用/行内代码/加粗）
export function renderMarkdownHtml(src) {
  const lines = String(src || '').replace(/\r\n/g, '\n').split('\n');
  const out = [];
  let inCode = false;
  let codeBuf = [];
  let inList = false;

  const flushList = () => {
    if (inList) { out.push('</ul>'); inList = false; }
  };
  const inlineFmt = (raw) => {
    let s = escapeHtml(raw);
    s = s.replace(/`([^`]+)`/g, '<code>$1</code>');
    s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    return s;
  };

  for (const line of lines) {
    if (line.trim().startsWith('```')) {
      flushList();
      if (!inCode) { inCode = true; codeBuf = []; }
      else { out.push(`<pre><code>${escapeHtml(codeBuf.join('\n'))}</code></pre>`); inCode = false; }
      continue;
    }
    if (inCode) { codeBuf.push(line); continue; }

    const h = line.match(/^(#{1,3})\s+(.*)$/);
    if (h) {
      flushList();
      const lvl = h[1].length;
      out.push(`<h${lvl}>${inlineFmt(h[2])}</h${lvl}>`);
      continue;
    }
    const li = line.match(/^\s*[-*]\s+(.*)$/);
    if (li) {
      if (!inList) { out.push('<ul>'); inList = true; }
      out.push(`<li>${inlineFmt(li[1])}</li>`);
      continue;
    }
    flushList();
    if (line.startsWith('> ')) {
      out.push(`<blockquote>${inlineFmt(line.slice(2))}</blockquote>`);
      continue;
    }
    if (line.trim() === '') {
      continue;
    }
    out.push(`<p>${inlineFmt(line)}</p>`);
  }
  flushList();
  if (inCode) out.push(`<pre><code>${escapeHtml(codeBuf.join('\n'))}</code></pre>`);
  return `<div class="md-view">${out.join('')}</div>`;
}
