import { store, isUnderDir, pathSep, getFilteredRepos } from '../store.js';
import { escapeHtml, openModal, closeModal, showToast } from '../components/ui.js';
import { api } from '../api.js';

export function wireDropTarget(el, targetGroup, onMoveRequest) {
  el.addEventListener('dragover', (e) => {
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    el.classList.add('drop-active');
  });
  el.addEventListener('dragleave', (e) => {
    if (!el.contains(e.relatedTarget)) el.classList.remove('drop-active');
  });
  el.addEventListener('drop', (e) => {
    e.preventDefault();
    el.classList.remove('drop-active');
    let ids = store.draggingIds;
    if (!ids.length) {
      try { ids = JSON.parse(e.dataTransfer.getData('text/plain')); } catch { ids = []; }
    }
    store.draggingIds = [];
    if (ids.length) onMoveRequest(ids, targetGroup);
  });
}

function navKeyOf(nav) {
  if (!nav) return 'quick:all';
  return `${nav.type}:${String(nav.id || '').toLowerCase()}`;
}

export function renderSidebar(actions) {
  renderSidebarNav(actions);
  renderTagFunnel(actions);
}

export function renderSidebarNav(actions) {
  const sidebar = document.getElementById('sidebar');
  const prevTop = sidebar ? sidebar.scrollTop : 0;
  renderQuickNav(actions);
  renderGroupList(actions);
  renderDirTree(actions);
  if (sidebar) sidebar.scrollTop = prevTop;
}

export function updateSidebarNavActive() {
  const activeKey = navKeyOf(store.nav);
  document.querySelectorAll('#sidebar [data-nav-key]').forEach((el) => {
    el.classList.toggle('active', el.getAttribute('data-nav-key') === activeKey);
  });
}

function renderQuickNav(actions) {
  const repos = store.repos;
  const items = [
    { id: 'all', label: '全部', icon: '◎', count: repos.length },
    { id: 'ungrouped', label: '未分组', icon: '◌', count: repos.filter(r => !r.group).length, dropUngroup: true },
    { id: 'dirty', label: '有改动', icon: '●', count: repos.filter(r => r.dirty).length },
    { id: 'unpushed', label: '待推送', icon: '↑', count: repos.filter(r => r.ahead > 0).length },
    { id: 'noremote', label: '无远端', icon: '⊘', count: repos.filter(r => !r.primary_url).length },
    { id: 'dupes', label: '重复', icon: '⧉', count: repos.filter(r => r.is_dupe).length },
  ];
  const el = document.getElementById('quickNav');
  el.innerHTML = '';
  for (const item of items) {
    const active = store.nav.type === 'quick' && store.nav.id === item.id;
    const btn = document.createElement('button');
    btn.className = `nav-item ${active ? 'active' : ''}`;
    btn.setAttribute('data-nav-key', `quick:${item.id}`);
    btn.innerHTML = `
      <span class="nav-item-main"><span class="muted">${item.icon}</span><span class="truncate">${item.label}</span></span>
      <span class="mono muted">${item.count}</span>
    `;
    btn.onclick = () => {
      store.nav = { type: 'quick', id: item.id };
      store.selectedIds.clear();
      actions.onNavChange();
    };
    if (item.dropUngroup) wireDropTarget(btn, '', actions.onMoveToGroup);
    el.appendChild(btn);
  }
}

function renderGroupList(actions) {
  const el = document.getElementById('groupList');
  el.innerHTML = '';
  for (const g of store.groups) {
    const cnt = store.repos.filter(r => (r.group || '').toLowerCase() === g.toLowerCase()).length;
    const active = store.nav.type === 'group' && store.nav.id.toLowerCase() === g.toLowerCase();
    const row = document.createElement('div');
    row.className = `nav-item group-item ${active ? 'active' : ''}`;
    row.setAttribute('data-nav-key', `group:${g.toLowerCase()}`);
    row.innerHTML = `
      <span class="nav-item-main"><span>📁</span><span class="truncate">${escapeHtml(g)}</span></span>
      <span class="nav-item-end">
        <button class="nav-hover-act rename-btn" title="重命名">✎</button>
        <button class="nav-hover-act danger del-btn" title="删除">×</button>
        <span class="mono muted">${cnt}</span>
      </span>
    `;
    row.onclick = (e) => {
      if (e.target.closest('button')) return;
      store.nav = { type: 'group', id: g };
      if (store.viewMode === 'kanban') store.viewMode = 'list';
      store.selectedIds.clear();
      actions.onNavChange();
    };
    row.querySelector('.rename-btn').onclick = (e) => {
      e.stopPropagation();
      openRenameGroupModal(g, actions);
    };
    row.querySelector('.del-btn').onclick = (e) => {
      e.stopPropagation();
      openDeleteGroupModal(g, cnt, actions);
    };
    wireDropTarget(row, g, actions.onMoveToGroup);
    el.appendChild(row);
  }
}

function renderDirTree(actions) {
  const dirCounts = new Map();
  const dirDepths = new Map();

  for (const r of store.repos) {
    const sep = pathSep(r.path);
    const clean = r.path.replace(/[\\/]+$/, '');
    const parts = clean.split(sep).filter(Boolean);
    const leadingSlash = clean.startsWith('/') ? '/' : '';

    // 最多展到两级有意义目录，避免侧栏深嵌套过宽
    const maxLevels = Math.min(parts.length - 1, leadingSlash ? 3 : 3);
    const startIdx = leadingSlash ? 1 : 1;
    for (let lvl = startIdx; lvl < maxLevels; lvl++) {
      const full = leadingSlash + parts.slice(0, lvl + 1).join(sep);
      if (full.toLowerCase() === clean.toLowerCase()) continue;
      dirCounts.set(full, (dirCounts.get(full) || 0) + 1);
      dirDepths.set(full, lvl - startIdx);
    }
  }

  const foldedSet = new Set(store.foldedDirs.map(x => x.path.toLowerCase()));
  const dirs = Array.from(dirCounts.entries()).sort((a, b) => a[0].localeCompare(b[0]));
  const el = document.getElementById('dirTree');
  el.innerHTML = '';

  for (const [dir, cnt] of dirs) {
    const depth = dirDepths.get(dir) || 0;
    const isFolded = foldedSet.has(dir.toLowerCase());
    const active = store.nav.type === 'dir' && store.nav.id.toLowerCase() === dir.toLowerCase();
    const sep = pathSep(dir);
    const label = depth === 0 ? dir : dir.split(sep).pop();

    const row = document.createElement('div');
    row.className = `nav-item ${active ? 'active' : ''}`;
    row.setAttribute('data-nav-key', `dir:${dir.toLowerCase()}`);
    row.style.paddingLeft = `${8 + depth * 14}px`;
    row.title = dir;
    row.innerHTML = `
      <span class="nav-item-main">
        <span class="muted">${depth === 0 ? '📂' : '└'}</span>
        <span class="mono truncate">${escapeHtml(label)}</span>
        ${isFolded ? '<span class="badge">折</span>' : ''}
      </span>
      <span class="nav-item-end">
        <button class="nav-hover-act fold-btn">${isFolded ? '展' : '折'}</button>
        <button class="nav-hover-act danger hide-btn">隐</button>
        <span class="mono muted">${cnt}</span>
      </span>
    `;
    row.onclick = (e) => {
      if (e.target.closest('button')) return;
      store.nav = { type: 'dir', id: dir };
      store.selectedIds.clear();
      actions.onNavChange();
    };
    row.querySelector('.fold-btn').onclick = async (e) => {
      e.stopPropagation();
      try {
        if (isFolded) {
          await api.unfoldDir(dir);
          showToast(`已展开 ${label}`);
        } else {
          await api.foldDir(dir);
          showToast(`已折叠 ${label}`);
        }
        await actions.reload();
      } catch (err) {
        showToast(err.message);
      }
    };
    row.querySelector('.hide-btn').onclick = (e) => {
      e.stopPropagation();
      openHideDirModal(dir, cnt, actions);
    };
    el.appendChild(row);
  }
  document.getElementById('rulesCount').textContent = store.hiddenDirs.length + store.foldedDirs.length;
}

export function renderTagFunnel(actions) {
  const pool = getFilteredRepos();
  const coCounts = new Map();
  const canon = new Map();
  const activeLow = new Set(store.tagFilters.map(t => t.toLowerCase()));

  for (const r of pool) {
    for (const t of (r.tags || [])) {
      const low = t.toLowerCase();
      if (activeLow.has(low)) continue;
      if (!canon.has(low)) canon.set(low, t);
      coCounts.set(low, (coCounts.get(low) || 0) + 1);
    }
  }

  const el = document.getElementById('tagFunnel');
  el.innerHTML = '';
  document.getElementById('clearTagsBtn').classList.toggle('hidden', store.tagFilters.length === 0);

  const onFilterChange = () => {
    if (typeof actions.renderFiltered === 'function') actions.renderFiltered();
    else actions.render();
  };

  for (const t of store.tagFilters) {
    const chip = document.createElement('button');
    chip.className = 'chip active';
    chip.innerHTML = `<span>#${escapeHtml(t)}</span><span>×</span>`;
    chip.onclick = () => {
      store.tagFilters = store.tagFilters.filter(x => x.toLowerCase() !== t.toLowerCase());
      onFilterChange();
    };
    el.appendChild(chip);
  }

  const facets = Array.from(coCounts.entries())
    .map(([low, cnt]) => [canon.get(low), cnt])
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));

  if (!facets.length && !store.tagFilters.length) {
    el.innerHTML = '<span class="muted" style="font-size:12px;padding:0 4px">暂无标签</span>';
    return;
  }
  for (const [tag, cnt] of facets) {
    const chip = document.createElement('button');
    chip.className = 'chip';
    chip.innerHTML = `<span>#${escapeHtml(tag)}</span><span class="mono muted">${cnt}</span>`;
    chip.onclick = () => {
      store.tagFilters.push(tag);
      onFilterChange();
    };
    el.appendChild(chip);
  }
}

function openRenameGroupModal(oldName, actions) {
  openModal(`
    <div class="modal-head"><span>重命名分组</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <input id="mInp" class="field-input" value="${escapeHtml(oldName)}" />
    </div>
    <div class="modal-foot">
      <button id="mCancel" class="btn">取消</button>
      <button id="mOk" class="btn btn-primary">确定</button>
    </div>
  `);
  const inp = document.getElementById('mInp');
  inp.focus(); inp.select();
  const submit = async () => {
    const next = inp.value.trim();
    if (!next || next === oldName) { closeModal(); return; }
    try {
      await api.renameGroup(oldName, next);
      if (store.nav.type === 'group' && store.nav.id.toLowerCase() === oldName.toLowerCase()) {
        store.nav.id = next;
      }
      closeModal();
      await actions.reload();
      showToast(`已重命名为 ${next}`);
    } catch (err) {
      showToast(err.message);
    }
  };
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mCancel').onclick = closeModal;
  document.getElementById('mOk').onclick = submit;
  inp.onkeydown = (e) => { if (e.key === 'Enter') submit(); };
}

function openDeleteGroupModal(name, count, actions) {
  openModal(`
    <div class="modal-head"><span>删除分组</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body">
      删除 <strong>${escapeHtml(name)}</strong>，组内 ${count} 个仓库将回到未分组。
    </div>
    <div class="modal-foot">
      <button id="mCancel" class="btn">取消</button>
      <button id="mOk" class="btn btn-danger">删除</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mCancel').onclick = closeModal;
  document.getElementById('mOk').onclick = async () => {
    try {
      await api.deleteGroup(name);
      if (store.nav.type === 'group' && store.nav.id.toLowerCase() === name.toLowerCase()) {
        store.nav = { type: 'quick', id: 'all' };
      }
      closeModal();
      await actions.reload();
      showToast(`已删除分组 ${name}`);
    } catch (err) {
      showToast(err.message);
    }
  };
}

function openHideDirModal(dir, count, actions) {
  openModal(`
    <div class="modal-head"><span>隐藏目录</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div class="mono badge">${escapeHtml(dir)}</div>
      <div>该目录下 ${count} 个仓库将从列表与扫描中隐藏。</div>
    </div>
    <div class="modal-foot">
      <button id="mCancel" class="btn">取消</button>
      <button id="mOk" class="btn btn-danger">隐藏</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mCancel').onclick = closeModal;
  document.getElementById('mOk').onclick = async () => {
    try {
      await api.hideDir(dir);
      if (store.nav.type === 'dir' && isUnderDir(store.nav.id, dir)) {
        store.nav = { type: 'quick', id: 'all' };
      }
      closeModal();
      await actions.reload();
      showToast(`已隐藏 ${dir}`);
    } catch (err) {
      showToast(err.message);
    }
  };
}

export function openRulesModal(actions) {
  const hiddenHtml = store.hiddenDirs.length
    ? store.hiddenDirs.map(r => `
      <div class="modal-row">
        <span class="mono truncate">${escapeHtml(r.path)}</span>
        <button data-unhide="${escapeHtml(r.path)}" class="btn btn-xs">恢复</button>
      </div>`).join('')
    : '<div class="muted">无</div>';

  const foldedHtml = store.foldedDirs.length
    ? store.foldedDirs.map(r => `
      <div class="modal-row">
        <span class="mono truncate">${escapeHtml(r.path)}</span>
        <button data-unfold="${escapeHtml(r.path)}" class="btn btn-xs">展开</button>
      </div>`).join('')
    : '<div class="muted">无</div>';

  openModal(`
    <div class="modal-head"><span>目录规则</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div><strong>已隐藏</strong>${hiddenHtml}</div>
      <div><strong>已折叠</strong>${foldedHtml}</div>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.querySelectorAll('[data-unhide]').forEach(b => {
    b.onclick = async () => {
      await api.unhideDir(b.getAttribute('data-unhide'));
      await actions.reload();
      openRulesModal(actions);
    };
  });
  document.querySelectorAll('[data-unfold]').forEach(b => {
    b.onclick = async () => {
      await api.unfoldDir(b.getAttribute('data-unfold'));
      await actions.reload();
      openRulesModal(actions);
    };
  });
}

export function openManageTagsModal(actions) {
  const rows = store.tags.length
    ? store.tags.map(t => `
      <div class="modal-row">
        <span>#${escapeHtml(t.name)} <span class="mono muted">${t.count}</span></span>
        <span style="display:flex;gap:6px">
          <button data-rtag="${escapeHtml(t.name)}" class="btn btn-xs">重命名</button>
          <button data-dtag="${escapeHtml(t.name)}" class="btn btn-xs btn-danger">删除</button>
        </span>
      </div>`).join('')
    : '<div class="muted">暂无标签</div>';

  openModal(`
    <div class="modal-head"><span>标签管理</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body">${rows}</div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.querySelectorAll('[data-rtag]').forEach(b => {
    b.onclick = () => {
      const oldTag = b.getAttribute('data-rtag');
      openModal(`
        <div class="modal-head"><span>重命名标签</span><button id="mX" class="mini-btn">✕</button></div>
        <div class="modal-body"><input id="rtInp" class="field-input" style="width:100%" value="${escapeHtml(oldTag)}" /></div>
        <div class="modal-foot">
          <button id="mC" class="btn">取消</button>
          <button id="mO" class="btn btn-primary">确定</button>
        </div>
      `);
      const inp = document.getElementById('rtInp');
      inp.focus(); inp.select();
      const go = async () => {
        const next = inp.value.trim();
        if (!next || next === oldTag) { closeModal(); return; }
        await api.renameGlobalTag(oldTag, next);
        closeModal();
        await actions.reload();
        showToast(`已重命名 #${oldTag} → #${next}`);
      };
      document.getElementById('mX').onclick = closeModal;
      document.getElementById('mC').onclick = closeModal;
      document.getElementById('mO').onclick = go;
      inp.onkeydown = (e) => { if (e.key === 'Enter') go(); };
    };
  });
  document.querySelectorAll('[data-dtag]').forEach(b => {
    b.onclick = () => {
      const tag = b.getAttribute('data-dtag');
      openModal(`
        <div class="modal-head"><span>删除标签</span><button id="mX" class="mini-btn">✕</button></div>
        <div class="modal-body">从全部仓库移除 <strong>#${escapeHtml(tag)}</strong>？</div>
        <div class="modal-foot">
          <button id="mC" class="btn">取消</button>
          <button id="mO" class="btn btn-danger">删除</button>
        </div>
      `);
      document.getElementById('mX').onclick = closeModal;
      document.getElementById('mC').onclick = closeModal;
      document.getElementById('mO').onclick = async () => {
        await api.deleteGlobalTag(tag);
        store.tagFilters = store.tagFilters.filter(x => x.toLowerCase() !== tag.toLowerCase());
        closeModal();
        await actions.reload();
        showToast(`已删除标签 #${tag}`);
      };
    };
  });
}
