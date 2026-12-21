import { api, connectEvents } from './api.js';
import { store, currentScopeExpr, applyInitialURLParams } from './store.js';
import { escapeHtml, showToast, openModal, closeModal, wireModalBackdrop } from './components/ui.js';
import { renderSidebar, openRulesModal, openManageTagsModal } from './views/sidebar.js';
import { renderWorkspace } from './views/workspace.js';
import { loadAndRenderRepo, renderRepoWorkbench } from './views/repo.js';
import { openSettingsModal } from './views/settings.js';

let grepTimer = null;

function initTheme() {
  const saved = localStorage.getItem('igit_theme');
  if (saved === 'dark' || saved === 'light') {
    document.documentElement.dataset.theme = saved;
  } else if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
    document.documentElement.dataset.theme = 'dark';
  }
}

function toggleTheme() {
  const next = document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark';
  document.documentElement.dataset.theme = next;
  localStorage.setItem('igit_theme', next);
}

async function reloadWorkspace() {
  const data = await api.workspace();
  store.repos = data.repos || [];
  store.groups = data.groups || [];
  store.tags = data.tags || [];
  store.hiddenDirs = data.hidden_dirs || [];
  store.foldedDirs = data.folded_dirs || [];
  store.roots = data.roots || [];
  store.lastScan = data.last_scan || null;
  store.scanProgress = data.scan_progress || { running: false };
  updateScanBanner();

  if (store.grepQuery.trim()) {
    await runGrepSearch();
  } else {
    store.grepHitsById = null;
    store.grepError = '';
  }

  renderAll();
  if (store.activeRepoId) {
    await loadAndRenderRepo(store.activeRepoId, actions, true);
  }
}

async function runGrepSearch() {
  const q = store.grepQuery.trim();
  if (!q) {
    store.grepHitsById = null;
    store.grepError = '';
    return;
  }
  try {
    const res = await api.search({
      scope: currentScopeExpr(),
      q,
      regex: store.grepRegex,
    });
    const m = new Map();
    for (const h of (res.hits || [])) {
      m.set(h.repo_id, h.matches || []);
    }
    store.grepHitsById = m;
    store.grepError = '';
  } catch (err) {
    store.grepHitsById = new Map();
    store.grepError = err.message;
  }
}

function updateScanBanner() {
  const p = store.scanProgress || {};
  const banner = document.getElementById('scanBanner');
  const stat = document.getElementById('scanStat');
  const btn = document.getElementById('scanBtn');
  if (p.running) {
    banner.classList.remove('hidden');
    stat.textContent = `${p.dirs_visited || 0} 目录 · ${p.repos_found || 0} 仓库`;
    btn.disabled = true;
  } else {
    banner.classList.add('hidden');
    btn.disabled = false;
  }
}

async function handleMoveToGroup(repoIds, targetGroup) {
  const target = (targetGroup || '').trim();
  const repos = repoIds.map(id => store.repos.find(r => r.id === id)).filter(Boolean);
  const effective = repos.filter(r => (r.group || '').toLowerCase() !== target.toLowerCase());
  if (!effective.length) {
    showToast(`已在 ${target || '未分组'}`);
    return;
  }

  const hasConflict = effective.some(r => (r.group || '') !== '');
  if (!hasConflict && target !== '') {
    await executeGroupMove(effective.map(r => r.id), target);
    return;
  }

  const rows = effective.map(r => `
    <div class="modal-row">
      <span class="truncate">${escapeHtml(r.name)}</span>
      <span class="mono" style="flex-shrink:0">
        <span class="badge">${escapeHtml(r.group || '未分组')}</span> → <span class="badge badge-primary">${escapeHtml(target || '未分组')}</span>
      </span>
    </div>`).join('');

  openModal(`
    <div class="modal-head"><span>变更分组</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body">${rows}</div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">确认 ${effective.length}</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    closeModal();
    await executeGroupMove(effective.map(r => r.id), target);
  };
}

async function executeGroupMove(repoIds, targetGroup) {
  try {
    const res = await api.moveReposToGroup(repoIds, targetGroup);
    const changes = res.changes || [];
    if (!changes.length) return;
    store.undoStack.push(changes);
    store.selectedIds.clear();
    await reloadWorkspace();
    const label = res.target_group || '未分组';
    const msg = changes.length === 1
      ? `${changes[0].name} → ${label}`
      : `${changes.length} 个仓库 → ${label}`;
    showToast(msg, { onUndo: undoLastMove });
  } catch (err) {
    showToast(err.message);
  }
}

async function undoLastMove() {
  const changes = store.undoStack.pop();
  if (!changes || !changes.length) return;
  try {
    await api.undoGroupChanges(changes);
    await reloadWorkspace();
    showToast(`已撤销 ${changes.length} 项变更`);
  } catch (err) {
    showToast(err.message);
  }
}

function renderAll() {
  const inRepo = !!store.activeRepoId;
  document.getElementById('workspaceShell').classList.toggle('hidden', inRepo);
  document.getElementById('repoWorkbench').classList.toggle('hidden', !inRepo);

  const grepInput = document.getElementById('grepInput');
  if (grepInput.value !== store.grepQuery) grepInput.value = store.grepQuery;
  document.getElementById('grepClearBtn').classList.toggle('hidden', !store.grepQuery);
  document.getElementById('grepRegexBtn').classList.toggle('active', store.grepRegex);

  if (inRepo) {
    renderRepoWorkbench(actions);
  } else {
    renderSidebar(actions);
    renderWorkspace(actions);
  }
}

function closeMobileSidebar() {
  document.getElementById('sidebar').classList.remove('open');
  document.getElementById('sidebarBackdrop').classList.add('hidden');
}

const actions = {
  render: renderAll,
  reload: reloadWorkspace,
  onNavChange: async () => {
    closeMobileSidebar();
    if (store.grepQuery.trim()) await runGrepSearch();
    renderAll();
  },
  onMoveToGroup: handleMoveToGroup,
  clearGrep: () => {
    store.grepQuery = '';
    store.grepHitsById = null;
    store.grepError = '';
    document.getElementById('grepInput').value = '';
    renderAll();
  },
  enterRepo: async (repoId, queueIds) => {
    store.activeRepoId = repoId;
    if (queueIds && queueIds.length) store.repoQueueIds = queueIds;
    renderAll();
    await loadAndRenderRepo(repoId, actions, false);
  },
  exitRepo: () => {
    store.activeRepoId = null;
    store.repoDetail = null;
    renderAll();
  },
  stepRepo: async (delta) => {
    const idx = store.repoQueueIds.indexOf(store.activeRepoId);
    if (idx < 0) return;
    const next = idx + delta;
    if (next >= 0 && next < store.repoQueueIds.length) {
      await actions.enterRepo(store.repoQueueIds[next], store.repoQueueIds);
    }
  },
};

function bindUI() {
  wireModalBackdrop();

  document.getElementById('themeBtn').onclick = toggleTheme;
  document.getElementById('brandBtn').onclick = () => {
    store.activeRepoId = null;
    store.nav = { type: 'quick', id: 'all' };
    actions.onNavChange();
  };

  document.getElementById('mobileMenuBtn').onclick = () => {
    document.getElementById('sidebar').classList.toggle('open');
    document.getElementById('sidebarBackdrop').classList.toggle('hidden');
  };
  document.getElementById('sidebarBackdrop').onclick = closeMobileSidebar;

  const grepInput = document.getElementById('grepInput');
  grepInput.addEventListener('input', () => {
    store.grepQuery = grepInput.value;
    if (store.activeRepoId) store.activeRepoId = null;
    clearTimeout(grepTimer);
    grepTimer = setTimeout(async () => {
      await runGrepSearch();
      renderAll();
    }, 120);
  });
  document.getElementById('grepClearBtn').onclick = actions.clearGrep;
  document.getElementById('grepRegexBtn').onclick = async () => {
    store.grepRegex = !store.grepRegex;
    if (store.grepQuery.trim()) await runGrepSearch();
    renderAll();
  };

  document.getElementById('scanBtn').onclick = async () => {
    try {
      const roots = store.nav.type === 'dir' ? [store.nav.id] : [];
      await api.startScan({ roots });
    } catch (err) {
      showToast(err.message);
    }
  };
  document.getElementById('configBtn').onclick = () => openSettingsModal(actions, 'roots');

  // New group inline
  document.getElementById('newGroupBtn').onclick = () => {
    const form = document.getElementById('newGroupForm');
    form.classList.toggle('hidden');
    if (!form.classList.contains('hidden')) document.getElementById('newGroupInput').focus();
  };
  const submitGroup = async () => {
    const inp = document.getElementById('newGroupInput');
    const name = inp.value.trim();
    if (!name) return;
    try {
      await api.createGroup(name);
      inp.value = '';
      document.getElementById('newGroupForm').classList.add('hidden');
      await reloadWorkspace();
      showToast(`已创建 ${name}`);
    } catch (err) {
      showToast(err.message);
    }
  };
  document.getElementById('newGroupOk').onclick = submitGroup;
  document.getElementById('newGroupInput').onkeydown = (e) => { if (e.key === 'Enter') submitGroup(); };

  document.getElementById('rulesBtn').onclick = () => openRulesModal(actions);
  document.getElementById('manageTagsBtn').onclick = () => openManageTagsModal(actions);
  document.getElementById('clearTagsBtn').onclick = () => { store.tagFilters = []; renderAll(); };

  document.querySelectorAll('#statusFilters .seg-btn').forEach(b => {
    b.onclick = () => {
      const k = b.dataset.sf;
      if (store.statusFilters.has(k)) store.statusFilters.delete(k);
      else store.statusFilters.add(k);
      renderAll();
    };
  });
  document.querySelectorAll('#viewSwitch .vs-btn').forEach(b => {
    b.onclick = () => { store.viewMode = b.dataset.view; renderAll(); };
  });

  document.getElementById('batchMoveBtn').onclick = () => {
    const target = document.getElementById('batchGroupSelect').value;
    handleMoveToGroup(Array.from(store.selectedIds), target);
  };
  document.getElementById('batchClearBtn').onclick = () => { store.selectedIds.clear(); renderAll(); };

  document.addEventListener('keydown', (e) => {
    const tag = (document.activeElement?.tagName || '').toLowerCase();
    const typing = tag === 'input' || tag === 'textarea' || tag === 'select';
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      grepInput.focus();
      return;
    }
    if (!typing && e.key === '/') {
      e.preventDefault();
      grepInput.focus();
      return;
    }
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'z' && !typing && store.undoStack.length) {
      e.preventDefault();
      undoLastMove();
      return;
    }
    if (e.key === 'Escape') {
      if (!document.getElementById('modalBackdrop').classList.contains('hidden')) {
        closeModal();
      } else if (store.activeRepoId) {
        actions.exitRepo();
      }
      return;
    }
    if (store.activeRepoId && !typing) {
      if (e.key === '[') actions.stepRepo(-1);
      else if (e.key === ']') actions.stepRepo(1);
    }
  });
}

async function boot() {
  initTheme();
  applyInitialURLParams();
  bindUI();

  connectEvents({
    connected: (p) => { if (p) { store.scanProgress = p; updateScanBanner(); } },
    state_changed: () => { reloadWorkspace().catch(() => {}); },
    scan_progress: (p) => { store.scanProgress = p; updateScanBanner(); },
    scan_done: (p) => {
      store.scanProgress = p;
      updateScanBanner();
      reloadWorkspace().catch(() => {});
      showToast(`扫描完成 · ${p.repos_found || 0} 仓库`);
    },
    scan_error: (p) => {
      store.scanProgress = p;
      updateScanBanner();
      showToast(p?.error || '扫描失败');
    },
  });

  try {
    await reloadWorkspace();
  } catch (err) {
    showToast(err.message);
  }
}

boot();
