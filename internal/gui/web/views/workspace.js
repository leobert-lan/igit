import { store, currentScopeLabel, getFilteredRepos, isUnderDir, parentDir } from '../store.js';
import { escapeHtml, openModal, closeModal, showToast } from '../components/ui.js';
import { wireDropTarget } from './sidebar.js';
import { api } from '../api.js';

function startDrag(e, repoId) {
  const ids = store.selectedIds.has(repoId) && store.selectedIds.size > 1
    ? Array.from(store.selectedIds)
    : [repoId];
  store.draggingIds = ids;
  e.dataTransfer.effectAllowed = 'move';
  e.dataTransfer.setData('text/plain', JSON.stringify(ids));

  const ghost = document.getElementById('dragGhost');
  if (ids.length > 1) {
    ghost.textContent = `${ids.length} 个仓库`;
  } else {
    const r = store.repos.find(x => x.id === repoId);
    ghost.textContent = r ? r.name : '仓库';
  }
  e.dataTransfer.setDragImage(ghost, 10, 10);
}

function dirtyBadgeHtml(r) {
  if (!r.dirty) return '';
  const bits = [];
  if (r.staged) bits.push(`+${r.staged}`);
  if (r.unstaged) bits.push(`~${r.unstaged}`);
  if (r.untracked) bits.push(`?${r.untracked}`);
  const txt = bits.length ? bits.join(' ') : '脏';
  return `<span class="badge badge-warning mono">${txt}</span>`;
}

function statusBadgesHtml(r) {
  const out = [];
  const br = r.detached ? 'detached' : (r.branch || '-');
  out.push(`<span class="badge mono">${escapeHtml(br)}</span>`);
  if (r.ahead > 0) out.push(`<span class="badge badge-primary mono">↑${r.ahead}</span>`);
  if (r.behind > 0) out.push(`<span class="badge badge-warning mono">↓${r.behind}</span>`);
  if (!r.primary_url) out.push('<span class="badge">无远端</span>');
  const d = dirtyBadgeHtml(r);
  if (d) out.push(d);
  if (r.is_dupe) out.push('<span class="badge badge-error">重复</span>');
  if (r.missing) out.push('<span class="badge badge-error">丢失</span>');
  return out.join('');
}

function grepHitsHtml(repoId) {
  if (!(store.grepHitsById instanceof Map)) return '';
  const matches = store.grepHitsById.get(repoId);
  if (!matches || !matches.length) return '';
  return `<div class="grep-hits">${matches.map(m => `
    <span class="grep-hit mono">
      <span class="grep-hit-field">${escapeHtml(m.field)}</span>${escapeHtml(m.before)}<mark class="hl">${escapeHtml(m.matched)}</mark>${escapeHtml(m.after)}
    </span>`).join('')}</div>`;
}

function updateBatchBar() {
  const batchBar = document.getElementById('batchBar');
  if (!batchBar) return;
  if (store.selectedIds.size > 0) {
    batchBar.classList.remove('hidden');
    document.getElementById('batchCount').textContent = String(store.selectedIds.size);
    const sel = document.getElementById('batchGroupSelect');
    const prevVal = sel.value;
    const html = store.groups.map(g => `<option value="${escapeHtml(g)}">${escapeHtml(g)}</option>`).join('') +
      '<option value="">未分组</option>';
    if (sel.innerHTML !== html) {
      sel.innerHTML = html;
      if (prevVal && Array.from(sel.options).some(o => o.value === prevVal)) {
        sel.value = prevVal;
      }
    }
  } else {
    batchBar.classList.add('hidden');
  }
}

/**
 * 原地同步勾选状态与批量操作栏，不重建侧栏或仓库列表 DOM，不丢失滚动位置。
 */
export function syncSelectionUI() {
  updateBatchBar();
  const body = document.getElementById('workspaceBody');
  if (!body) return;
  const rows = body.querySelectorAll('[data-repo-id]');
  rows.forEach((el) => {
    const id = el.getAttribute('data-repo-id');
    const checked = store.selectedIds.has(id);
    el.classList.toggle('selected', checked);
    const chk = el.querySelector('.r-chk');
    if (chk && chk.checked !== checked) chk.checked = checked;
  });
  const chkAll = body.querySelector('#chkAll');
  if (chkAll) {
    const repos = getFilteredRepos();
    chkAll.checked = repos.length > 0 && repos.every(r => store.selectedIds.has(r.id));
  }
}

function captureBodyScroll(body) {
  const kanbanCols = new Map();
  body.querySelectorAll('.kanban-col[data-col-key]').forEach((col) => {
    const colBody = col.querySelector('.kanban-col-body');
    if (colBody) kanbanCols.set(col.getAttribute('data-col-key'), colBody.scrollTop);
  });
  return {
    top: body.scrollTop,
    left: body.scrollLeft,
    kanbanLeft: body.querySelector('.kanban')?.scrollLeft || 0,
    kanbanCols,
  };
}

function restoreBodyScroll(body, snap) {
  if (!snap) return;
  body.scrollTop = snap.top;
  body.scrollLeft = snap.left;
  const kb = body.querySelector('.kanban');
  if (kb && snap.kanbanLeft) kb.scrollLeft = snap.kanbanLeft;
  if (snap.kanbanCols?.size) {
    body.querySelectorAll('.kanban-col[data-col-key]').forEach((col) => {
      const top = snap.kanbanCols.get(col.getAttribute('data-col-key'));
      const colBody = col.querySelector('.kanban-col-body');
      if (colBody && typeof top === 'number') colBody.scrollTop = top;
    });
  }
}

export function renderWorkspace(actions, opts = {}) {
  const repos = getFilteredRepos();

  document.getElementById('scopeTitle').textContent = store.viewMode === 'kanban' ? '看板' : currentScopeLabel();
  document.getElementById('scopeCount').textContent = String(repos.length);

  // Active filter pills
  const pillsEl = document.getElementById('activePills');
  pillsEl.innerHTML = '';
  if (store.grepError) {
    pillsEl.innerHTML = `<span class="badge badge-error">${escapeHtml(store.grepError)}</span>`;
  } else if (store.grepQuery.trim()) {
    const pill = document.createElement('span');
    pill.className = 'badge badge-warning mono';
    pill.innerHTML = `${escapeHtml(store.grepQuery)} <button class="mini-btn">×</button>`;
    pill.querySelector('button').onclick = () => actions.clearGrep();
    pillsEl.appendChild(pill);
  }

  // Status filter states
  document.querySelectorAll('#statusFilters .seg-btn').forEach(b => {
    b.classList.toggle('active', store.statusFilters.has(b.dataset.sf));
  });
  // View switch states
  document.querySelectorAll('#viewSwitch .vs-btn').forEach(b => {
    b.classList.toggle('active', b.dataset.view === store.viewMode);
  });

  updateBatchBar();
  renderWorkspaceBodyOnly(actions, { preserveScroll: !!opts.preserveScroll, repos });
  store.workspaceRendered = true;
}

export function renderWorkspaceBodyOnly(actions, opts = {}) {
  const body = document.getElementById('workspaceBody');
  if (!body) return;
  const snap = opts.preserveScroll ? captureBodyScroll(body) : null;
  const repos = opts.repos || getFilteredRepos();

  if (store.viewMode === 'kanban') {
    renderKanban(body, actions);
  } else if (store.viewMode === 'tree') {
    renderTree(body, repos, actions);
  } else {
    renderList(body, repos, actions);
  }
  if (snap) restoreBodyScroll(body, snap);
}

function renderList(container, repos, actions) {
  if (!repos.length) {
    const canExpand = store.grepQuery.trim() && !(store.nav.type === 'quick' && store.nav.id === 'all');
    container.innerHTML = `
      <div class="empty-box">
        <div>无匹配仓库</div>
        ${canExpand ? '<button id="expandAllBtn" class="btn btn-primary btn-xs">搜全盘</button>' : ''}
      </div>`;
    const btn = container.querySelector('#expandAllBtn');
    if (btn) btn.onclick = () => {
      store.nav = { type: 'quick', id: 'all' };
      actions.onNavChange();
    };
    return;
  }

  const allowFold = !store.grepQuery.trim() && store.nav.type !== 'dir';
  const foldedMap = new Map();
  const rows = [];
  for (const r of repos) {
    const f = allowFold ? store.foldedDirs.find(d => isUnderDir(r.path, d.path)) : null;
    if (f && !store.expandedFolded.has(f.path.toLowerCase())) {
      const k = f.path.toLowerCase();
      if (!foldedMap.has(k)) {
        foldedMap.set(k, { path: f.path, items: [] });
        rows.push({ type: 'fold', key: k });
      }
      foldedMap.get(k).items.push(r);
    } else {
      rows.push({ type: 'repo', repo: r });
    }
  }

  const queueIds = repos.map(r => r.id);
  const panel = document.createElement('div');
  panel.className = 'panel';

  const allSel = repos.every(r => store.selectedIds.has(r.id));
  const head = document.createElement('div');
  head.className = 'list-head';
  head.innerHTML = `
    <input id="chkAll" type="checkbox" ${allSel ? 'checked' : ''} />
    <span style="width:14px"></span>
    <span style="flex:1">仓库</span>
    <span class="repo-status-col">状态</span>
    <span class="repo-commit-col">最近提交</span>
  `;
  head.querySelector('#chkAll').onchange = (e) => {
    if (e.target.checked) repos.forEach(r => store.selectedIds.add(r.id));
    else repos.forEach(r => store.selectedIds.delete(r.id));
    syncSelectionUI();
  };
  panel.appendChild(head);

  for (const item of rows) {
    if (item.type === 'fold') {
      const bucket = foldedMap.get(item.key);
      const fr = document.createElement('div');
      fr.className = 'fold-row';
      fr.innerHTML = `
        <span style="display:flex;align-items:center;gap:8px">
          <span class="badge">折</span>
          <span class="mono">${escapeHtml(bucket.path)}</span>
          <span class="badge mono">${bucket.items.length}</span>
        </span>
        <span class="muted">▾</span>
      `;
      fr.onclick = () => {
        store.expandedFolded.add(item.key);
        renderWorkspaceBodyOnly(actions, { preserveScroll: true });
      };
      panel.appendChild(fr);
      continue;
    }

    const r = item.repo;
    const checked = store.selectedIds.has(r.id);
    const row = document.createElement('div');
    row.draggable = true;
    row.className = `repo-row ${checked ? 'selected' : ''}`;
    row.setAttribute('data-repo-id', r.id);
    row.innerHTML = `
      <input type="checkbox" class="r-chk" style="margin-top:3px" ${checked ? 'checked' : ''} />
      <span class="grip">⋮⋮</span>
      <div class="repo-main">
        <div class="repo-title-line">
          <button class="repo-link">${escapeHtml(r.name)}</button>
          ${r.kind && r.kind !== 'repo' ? `<span class="badge mono">${escapeHtml(r.kind)}</span>` : ''}
          ${r.group
            ? `<span class="badge badge-primary">📁 ${escapeHtml(r.group)}</span>`
            : '<span class="badge badge-dashed">未分组</span>'}
          ${(r.tags || []).map(t => `<span class="badge">#${escapeHtml(t)}</span>`).join('')}
        </div>
        <div class="repo-path mono truncate">${escapeHtml(r.path)}</div>
        ${r.note ? `<div class="repo-note truncate">${escapeHtml(r.note)}</div>` : ''}
        ${grepHitsHtml(r.id)}
      </div>
      <div class="repo-status-col">${statusBadgesHtml(r)}</div>
      <div class="repo-commit-col">
        <div class="muted">${escapeHtml(r.commit_age || '')}${r.author ? ' · ' + escapeHtml(r.author) : ''}</div>
        <div class="truncate" title="${escapeHtml(r.subject || '')}">${escapeHtml(r.subject || '')}</div>
      </div>
    `;
    row.querySelector('.r-chk').onchange = (e) => {
      if (e.target.checked) store.selectedIds.add(r.id);
      else store.selectedIds.delete(r.id);
      syncSelectionUI();
    };
    row.querySelector('.repo-link').onclick = () => actions.enterRepo(r.id, queueIds);
    row.addEventListener('dragstart', (e) => { row.classList.add('dragging'); startDrag(e, r.id); });
    row.addEventListener('dragend', () => { row.classList.remove('dragging'); store.draggingIds = []; });
    panel.appendChild(row);
  }

  container.innerHTML = '';
  container.appendChild(panel);
}

function renderTree(container, repos, actions) {
  if (!repos.length) {
    container.innerHTML = '<div class="empty-box"><div>无匹配仓库</div></div>';
    return;
  }
  const queueIds = repos.map(r => r.id);
  const byDir = new Map();
  for (const r of repos) {
    const dir = parentDir(r.path);
    if (!byDir.has(dir)) byDir.set(dir, []);
    byDir.get(dir).push(r);
  }
  const dirs = Array.from(byDir.entries()).sort((a, b) => a[0].localeCompare(b[0]));

  const stack = document.createElement('div');
  stack.className = 'tree-stack';
  for (const [dir, list] of dirs) {
    const collapsed = store.collapsedTreeDirs.has(dir);
    const panel = document.createElement('div');
    panel.className = 'panel';
    panel.innerHTML = `
      <div class="tree-head">
        <span style="display:flex;align-items:center;gap:7px;min-width:0">
          <span class="tree-caret-ico">${collapsed ? '▸' : '▾'}</span>
          <span class="mono truncate">📂 ${escapeHtml(dir)}</span>
          <span class="badge mono">${list.length}</span>
        </span>
        <button class="btn btn-xs sel-all-btn">全选</button>
      </div>
      <div class="tree-list ${collapsed ? 'hidden' : ''}"></div>
    `;
    const caretEl = panel.querySelector('.tree-caret-ico');
    const listEl = panel.querySelector('.tree-list');
    panel.querySelector('.tree-head').onclick = (e) => {
      if (e.target.closest('button')) return;
      const nowCollapsed = !store.collapsedTreeDirs.has(dir);
      if (nowCollapsed) store.collapsedTreeDirs.add(dir);
      else store.collapsedTreeDirs.delete(dir);
      listEl.classList.toggle('hidden', nowCollapsed);
      caretEl.textContent = nowCollapsed ? '▸' : '▾';
    };
    panel.querySelector('.sel-all-btn').onclick = (e) => {
      e.stopPropagation();
      list.forEach(r => store.selectedIds.add(r.id));
      syncSelectionUI();
    };
    for (const r of list) {
      const checked = store.selectedIds.has(r.id);
      const row = document.createElement('div');
      row.draggable = true;
      row.className = `repo-row ${checked ? 'selected' : ''}`;
      row.setAttribute('data-repo-id', r.id);
      row.innerHTML = `
        <input type="checkbox" class="r-chk" style="margin-top:3px" ${checked ? 'checked' : ''} />
        <span class="grip">⋮⋮</span>
        <div class="repo-main">
          <div class="repo-title-line">
            <button class="repo-link">${escapeHtml(r.name)}</button>
            ${r.group ? `<span class="badge badge-primary">📁 ${escapeHtml(r.group)}</span>` : '<span class="badge badge-dashed">未分组</span>'}
            ${statusBadgesHtml(r)}
            ${(r.tags || []).map(t => `<span class="badge">#${escapeHtml(t)}</span>`).join('')}
          </div>
          ${grepHitsHtml(r.id)}
        </div>
      `;
      row.querySelector('.r-chk').onchange = (e) => {
        if (e.target.checked) store.selectedIds.add(r.id);
        else store.selectedIds.delete(r.id);
        syncSelectionUI();
      };
      row.querySelector('.repo-link').onclick = () => actions.enterRepo(r.id, queueIds);
      row.addEventListener('dragstart', (e) => { row.classList.add('dragging'); startDrag(e, r.id); });
      row.addEventListener('dragend', () => { row.classList.remove('dragging'); store.draggingIds = []; });
      listEl.appendChild(row);
    }
    stack.appendChild(panel);
  }
  container.innerHTML = '';
  container.appendChild(stack);
}

function renderKanban(container, actions) {
  let pool = store.repos;
  if (store.nav.type === 'dir') pool = pool.filter(r => isUnderDir(r.path, store.nav.id));
  if (store.statusFilters.has('dirty')) pool = pool.filter(r => r.dirty);
  if (store.statusFilters.has('unpushed')) pool = pool.filter(r => r.ahead > 0);
  if (store.statusFilters.has('noremote')) pool = pool.filter(r => !r.primary_url);
  if (store.tagFilters.length) {
    pool = pool.filter(r => {
      const low = (r.tags || []).map(t => t.toLowerCase());
      return store.tagFilters.every(tf => low.includes(tf.toLowerCase()));
    });
  }
  if (store.grepQuery.trim() && store.grepHitsById instanceof Map) {
    pool = pool.filter(r => store.grepHitsById.has(r.id));
  }

  const queueIds = pool.map(r => r.id);
  const cols = [{ key: '', title: '未分组' }, ...store.groups.map(g => ({ key: g, title: `📁 ${g}` }))];

  const board = document.createElement('div');
  board.className = 'kanban';

  for (const col of cols) {
    const items = pool.filter(r => (r.group || '').toLowerCase() === col.key.toLowerCase());
    const colEl = document.createElement('div');
    colEl.className = 'kanban-col';
    colEl.setAttribute('data-col-key', col.key.toLowerCase());
    colEl.innerHTML = `
      <div class="kanban-col-head">
        <span class="truncate">${escapeHtml(col.title)}</span>
        <span class="badge mono">${items.length}</span>
      </div>
      <div class="kanban-col-body"></div>
    `;
    wireDropTarget(colEl, col.key, actions.onMoveToGroup);

    const bodyEl = colEl.querySelector('.kanban-col-body');
    if (!items.length) {
      bodyEl.innerHTML = '<div class="k-empty">空</div>';
    } else {
      for (const r of items) {
        const checked = store.selectedIds.has(r.id);
        const card = document.createElement('div');
        card.draggable = true;
        card.className = `k-card ${checked ? 'selected' : ''}`;
        card.setAttribute('data-repo-id', r.id);
        card.innerHTML = `
          <div class="k-card-top">
            <div class="k-card-title">
              <input type="checkbox" class="r-chk" ${checked ? 'checked' : ''} />
              <button class="repo-link truncate">${escapeHtml(r.name)}</button>
            </div>
            <span class="muted" style="font-size:11.5px;flex-shrink:0">${escapeHtml(r.commit_age || '')}</span>
          </div>
          <div class="repo-path mono truncate">${escapeHtml(r.path)}</div>
          <div class="pill-row">${statusBadgesHtml(r)}</div>
          ${(r.tags || []).length ? `<div class="pill-row">${r.tags.map(t => `<span class="badge">#${escapeHtml(t)}</span>`).join('')}</div>` : ''}
          ${grepHitsHtml(r.id)}
        `;
        card.querySelector('.r-chk').onchange = (e) => {
          if (e.target.checked) store.selectedIds.add(r.id);
          else store.selectedIds.delete(r.id);
          syncSelectionUI();
        };
        card.querySelector('.repo-link').onclick = () => actions.enterRepo(r.id, queueIds);
        card.addEventListener('dragstart', (e) => { card.classList.add('dragging'); startDrag(e, r.id); });
        card.addEventListener('dragend', () => { card.classList.remove('dragging'); store.draggingIds = []; });
        bodyEl.appendChild(card);
      }
    }
    board.appendChild(colEl);
  }

  const addBtn = document.createElement('button');
  addBtn.className = 'k-add-col';
  addBtn.textContent = '+ 新建分组';
  addBtn.onclick = () => {
    openModal(`
      <div class="modal-head"><span>新建分组</span><button id="mX" class="mini-btn">✕</button></div>
      <div class="modal-body"><input id="ngInp" class="field-input" style="width:100%" placeholder="分组名" /></div>
      <div class="modal-foot">
        <button id="mC" class="btn">取消</button>
        <button id="mO" class="btn btn-primary">创建</button>
      </div>
    `);
    const inp = document.getElementById('ngInp');
    inp.focus();
    const go = async () => {
      const name = inp.value.trim();
      if (!name) return;
      try {
        await api.createGroup(name);
        closeModal();
        await actions.reload();
        showToast(`已创建 ${name}`);
      } catch (err) {
        showToast(err.message);
      }
    };
    document.getElementById('mX').onclick = closeModal;
    document.getElementById('mC').onclick = closeModal;
    document.getElementById('mO').onclick = go;
    inp.onkeydown = (e) => { if (e.key === 'Enter') go(); };
  };
  board.appendChild(addBtn);

  container.innerHTML = '';
  container.appendChild(board);
}
