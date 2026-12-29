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
