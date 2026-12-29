import { api, connectEvents, hasInFlightWrites, isOwnedStateSeq, onWritesIdle } from './api.js';
import { store, currentScopeExpr, applyInitialURLParams, patchStoreRepo } from './store.js';
import { escapeHtml, showToast, openModal, closeModal, wireModalBackdrop } from './components/ui.js';
import { renderSidebar, renderTagFunnel, updateSidebarNavActive, openRulesModal, openManageTagsModal } from './views/sidebar.js';
import { renderWorkspace, syncSelectionUI } from './views/workspace.js';
import { loadAndRenderRepo, unmountRepoWorkbench, updateActiveRepoGroup } from './views/repo.js';
import { openSettingsModal } from './views/settings.js';

let grepTimer = null;
let sseDebounceTimer = null;
let queuedStateEvents = [];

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

function syncTopbarAndShell() {
  const inRepo = !!store.activeRepoId;
  document.getElementById('workspaceShell').classList.toggle('hidden', inRepo);
  document.getElementById('repoWorkbench').classList.toggle('hidden', !inRepo);

  const grepInput = document.getElementById('grepInput');
  if (document.activeElement !== grepInput && grepInput.value !== store.grepQuery) {
    grepInput.value = store.grepQuery;
  }
  document.getElementById('grepClearBtn').classList.toggle('hidden', !store.grepQuery);
  document.getElementById('grepRegexBtn').classList.toggle('active', store.grepRegex);
}

async function fetchWorkspaceData() {
  const data = await api.workspace();
  store.repos = data.repos || [];
  store.groups = data.groups || [];
  store.tags = data.tags || [];
  store.hiddenDirs = data.hidden_dirs || [];
  store.foldedDirs = data.folded_dirs || [];
  store.roots = data.roots || [];
  store.lastScan = data.last_scan || null;
  store.scanProgress = data.scan_progress || { running: false };
  store.workspaceDirty = false;
  updateScanBanner();

  if (store.grepQuery.trim()) {
    await runGrepSearch();
  } else {
    store.grepHitsById = null;
    store.grepError = '';
  }
}

async function reloadWorkspace(opts = {}) {
  const { preserveScroll = true, refreshActiveRepo = false } = opts;
  await fetchWorkspaceData();
  syncTopbarAndShell();

  if (store.activeRepoId) {
    if (refreshActiveRepo) {
      await loadAndRenderRepo(store.activeRepoId, actions, true, { preserveFocus: true });
    }
  } else {
    renderSidebar(actions);
    renderWorkspace(actions, { preserveScroll });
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

function updateVaultButton(st) {
  const btn = document.getElementById('vaultBtn');
  if (!btn || !st) return;
  if (!st.initialized) {
    btn.textContent = '🔐 密钥';
    btn.title = '密钥保险库未初始化';
  } else if (!st.protected) {
    btn.textContent = '⚡ 免密';
    btn.title = '保险库免密模式';
  } else if (st.unlocked) {
    btn.textContent = '🔓 已解锁';
    btn.title = '保险库已解锁';
  } else {
    btn.textContent = '🔒 已锁定';
    btn.title = '保险库已锁定';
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
  const repos = repoIds.map(id => {
    const fromStore = store.repos.find(r => r.id === id);
    if (fromStore) return fromStore;
    if (store.repoDetail?.repo?.id === id) return store.repoDetail.repo;
    return null;
  }).filter(Boolean);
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

    const label = res.target_group || '未分组';
    if (store.activeRepoId) {
      // 单仓内修改分组时仅原地更新分组下拉与内存缓存，避免重载整个单仓工作台
      for (const ch of changes) {
        patchStoreRepo({ id: ch.repo_id, group: res.target_group });
        if (ch.repo_id === store.activeRepoId) {
          updateActiveRepoGroup(res.target_group);
        }
      }
      if (res.target_group && !store.groups.some(g => g.toLowerCase() === res.target_group.toLowerCase())) {
        store.groups = [...store.groups, res.target_group].sort();
      }
      store.workspaceDirty = true;
    } else {
      await reloadWorkspace({ preserveScroll: true });
    }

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
    if (store.activeRepoId) {
      for (const ch of changes) {
        patchStoreRepo({ id: ch.repo_id, group: ch.prev_group });
        if (ch.repo_id === store.activeRepoId) {
          updateActiveRepoGroup(ch.prev_group);
        }
      }
      store.workspaceDirty = true;
    } else {
      await reloadWorkspace({ preserveScroll: true });
    }
    showToast(`已撤销 ${changes.length} 项变更`);
  } catch (err) {
    showToast(err.message);
  }
}

function renderWorkspaceFiltered(preserveScroll = false) {
  syncTopbarAndShell();
  if (store.activeRepoId) return;
  renderTagFunnel(actions);
  renderWorkspace(actions, { preserveScroll });
}

function renderAll(preserveScroll = false) {
  syncTopbarAndShell();
  if (!store.activeRepoId) {
    renderSidebar(actions);
    renderWorkspace(actions, { preserveScroll });
  }
}

function closeMobileSidebar() {
  document.getElementById('sidebar').classList.remove('open');
  document.getElementById('sidebarBackdrop').classList.add('hidden');
}

function processExternalStateEvents(events) {
  if (!events.length) return;
  let needWorkspace = false;
  const repoEvents = new Map();

  for (const ev of events) {
    if (!ev) {
      needWorkspace = true;
      continue;
    }
    if (ev.source === 'local' && isOwnedStateSeq(ev.seq)) {
      continue;
    }
    if (ev.scope === 'repo' && ev.repo_id) {
      repoEvents.set(ev.repo_id, ev);
    } else {
      needWorkspace = true;
    }
  }

  if (!needWorkspace && repoEvents.size === 0) return;

  if (store.activeRepoId) {
    const activeEv = repoEvents.get(store.activeRepoId);
    if (needWorkspace) {
      store.workspaceDirty = true;
      // 外部（如 CLI/另一标签页）改了全局状态：静默拉最新工作区数据，若当前仓受影响则原地轻量刷新
      fetchWorkspaceData()
        .then(() => loadAndRenderRepo(store.activeRepoId, actions, true, { preserveFocus: true }))
        .catch(() => {});
    } else if (activeEv) {
      store.workspaceDirty = true;
      loadAndRenderRepo(store.activeRepoId, actions, true, { preserveFocus: true, kind: activeEv.kind }).catch(() => {});
    } else {
      // 仅其他非当前仓库变更：静默标脏，绝不打扰用户正在操作的仓库
      store.workspaceDirty = true;
    }
    return;
  }

  // 当前在工作区视图：仅局部重载并保留滚动位置
  reloadWorkspace({ preserveScroll: true }).catch(() => {});
}

function scheduleSSEFlush() {
  if (hasInFlightWrites()) return;
  clearTimeout(sseDebounceTimer);
  sseDebounceTimer = setTimeout(() => {
    if (hasInFlightWrites()) return;
    const batch = queuedStateEvents;
    queuedStateEvents = [];
    processExternalStateEvents(batch);
  }, 160);
}

const actions = {
  render: () => renderAll(true),
  renderFiltered: () => renderWorkspaceFiltered(false),
  reload: () => reloadWorkspace({ preserveScroll: true }),
  onVaultChanged: (st) => updateVaultButton(st),
  onNavChange: async () => {
    closeMobileSidebar();
    syncTopbarAndShell();
    updateSidebarNavActive();
    if (store.grepQuery.trim()) await runGrepSearch();
    renderTagFunnel(actions);
    renderWorkspace(actions, { preserveScroll: false });
  },
  onMoveToGroup: handleMoveToGroup,
  clearGrep: () => {
    store.grepQuery = '';
    store.grepHitsById = null;
    store.grepError = '';
    document.getElementById('grepInput').value = '';
    renderWorkspaceFiltered(false);
  },
  enterRepo: async (repoId, queueIds) => {
    if (!store.activeRepoId) {
      const wsBody = document.getElementById('workspaceBody');
      const sb = document.getElementById('sidebar');
      store.savedWorkspaceScroll = {
        bodyTop: wsBody ? wsBody.scrollTop : 0,
        bodyLeft: wsBody ? wsBody.scrollLeft : 0,
        sidebarTop: sb ? sb.scrollTop : 0,
      };
    }
    store.activeRepoId = repoId;
    if (queueIds && queueIds.length) store.repoQueueIds = queueIds;
    syncTopbarAndShell();
    await loadAndRenderRepo(repoId, actions, false);
  },
  exitRepo: () => {
    store.activeRepoId = null;
    store.repoDetail = null;
    unmountRepoWorkbench();
    syncTopbarAndShell();

    const restoreSavedScroll = () => {
      const wsBody = document.getElementById('workspaceBody');
      const sb = document.getElementById('sidebar');
      if (wsBody) {
        wsBody.scrollTop = store.savedWorkspaceScroll.bodyTop || 0;
        wsBody.scrollLeft = store.savedWorkspaceScroll.bodyLeft || 0;
      }
      if (sb) {
        sb.scrollTop = store.savedWorkspaceScroll.sidebarTop || 0;
      }
    };

    if (store.workspaceDirty) {
      store.workspaceDirty = false;
      renderSidebar(actions);
      renderWorkspace(actions, { preserveScroll: false });
      restoreSavedScroll();
      // 后台平滑对齐（若有外部变更），不打断返回瞬间
      fetchWorkspaceData().then(() => {
        if (!store.activeRepoId) {
          renderSidebar(actions);
          renderWorkspace(actions, { preserveScroll: true });
        }
      }).catch(() => {});
    } else if (!store.workspaceRendered) {
      renderSidebar(actions);
      renderWorkspace(actions, { preserveScroll: false });
      restoreSavedScroll();
    } else {
      // 未改动任何工作区状态：直接恢复展示，零 DOM 重建、零滚动跳动
      restoreSavedScroll();
    }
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
    if (store.activeRepoId) {
      store.activeRepoId = null;
      store.repoDetail = null;
      unmountRepoWorkbench();
    }
    store.nav = { type: 'quick', id: 'all' };
    if (!store.workspaceRendered || store.workspaceDirty) {
      store.workspaceDirty = false;
      renderAll(false);
    } else {
      actions.onNavChange();
    }
  };

  document.getElementById('mobileMenuBtn').onclick = () => {
    document.getElementById('sidebar').classList.toggle('open');
    document.getElementById('sidebarBackdrop').classList.toggle('hidden');
  };
  document.getElementById('sidebarBackdrop').onclick = closeMobileSidebar;

  const grepInput = document.getElementById('grepInput');
  grepInput.addEventListener('input', () => {
    store.grepQuery = grepInput.value;
    if (store.activeRepoId) {
      store.activeRepoId = null;
      store.repoDetail = null;
      unmountRepoWorkbench();
      syncTopbarAndShell();
      if (!store.workspaceRendered) {
        renderSidebar(actions);
      }
    }
    document.getElementById('grepClearBtn').classList.toggle('hidden', !store.grepQuery);
    clearTimeout(grepTimer);
    grepTimer = setTimeout(async () => {
      await runGrepSearch();
      renderWorkspaceFiltered(false);
    }, 120);
  });
  document.getElementById('grepClearBtn').onclick = actions.clearGrep;
  document.getElementById('grepRegexBtn').onclick = async () => {
    store.grepRegex = !store.grepRegex;
    document.getElementById('grepRegexBtn').classList.toggle('active', store.grepRegex);
    if (store.grepQuery.trim()) await runGrepSearch();
    renderWorkspaceFiltered(false);
  };

  document.getElementById('scanBtn').onclick = async () => {
    try {
      const roots = store.nav.type === 'dir' ? [store.nav.id] : [];
      await api.startScan({ roots });
    } catch (err) {
      showToast(err.message);
    }
  };
  document.getElementById('vaultBtn').onclick = () => openSettingsModal(actions, 'providers');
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
      await reloadWorkspace({ preserveScroll: true });
      showToast(`已创建 ${name}`);
    } catch (err) {
      showToast(err.message);
    }
  };
  document.getElementById('newGroupOk').onclick = submitGroup;
  document.getElementById('newGroupInput').onkeydown = (e) => { if (e.key === 'Enter') submitGroup(); };

  document.getElementById('rulesBtn').onclick = () => openRulesModal(actions);
  document.getElementById('manageTagsBtn').onclick = () => openManageTagsModal(actions);
  document.getElementById('clearTagsBtn').onclick = () => {
    store.tagFilters = [];
    renderWorkspaceFiltered(false);
  };

  document.querySelectorAll('#statusFilters .seg-btn').forEach(b => {
    b.onclick = () => {
      const k = b.dataset.sf;
      if (store.statusFilters.has(k)) store.statusFilters.delete(k);
      else store.statusFilters.add(k);
      renderWorkspaceFiltered(false);
    };
  });
  document.querySelectorAll('#viewSwitch .vs-btn').forEach(b => {
    b.onclick = () => {
      if (store.viewMode === b.dataset.view) return;
      store.viewMode = b.dataset.view;
      renderWorkspaceFiltered(false);
    };
  });

  document.getElementById('batchMoveBtn').onclick = () => {
    const target = document.getElementById('batchGroupSelect').value;
    handleMoveToGroup(Array.from(store.selectedIds), target);
  };
  document.getElementById('batchClearBtn').onclick = () => {
    store.selectedIds.clear();
    syncSelectionUI();
  };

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
      } else if (document.querySelector('#repoWorkbench .bar-popover:not(.hidden)')) {
        document.querySelectorAll('#repoWorkbench .bar-popover').forEach(el => el.classList.add('hidden'));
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

  onWritesIdle(() => {
    if (queuedStateEvents.length) scheduleSSEFlush();
  });

  connectEvents({
    connected: (p) => { if (p) { store.scanProgress = p; updateScanBanner(); } },
    state_changed: (ev) => {
      if (ev?.source === 'local' && !hasInFlightWrites() && isOwnedStateSeq(ev.seq)) {
        return;
      }
      queuedStateEvents.push(ev);
      scheduleSSEFlush();
    },
    scan_progress: (p) => { store.scanProgress = p; updateScanBanner(); },
    scan_done: (p) => {
      store.scanProgress = p;
      updateScanBanner();
      if (store.activeRepoId) {
        store.workspaceDirty = true;
        fetchWorkspaceData().catch(() => {});
      } else {
        reloadWorkspace({ preserveScroll: true }).catch(() => {});
      }
      showToast(`扫描完成 · ${p.repos_found || 0} 仓库`);
    },
    scan_error: (p) => {
      store.scanProgress = p;
      updateScanBanner();
      showToast(p?.error || '扫描失败');
    },
    vault_changed: (st) => {
      if (st) updateVaultButton(st);
    },
  });

  try {
    await fetchWorkspaceData();
    api.vaultStatus().then(updateVaultButton).catch(() => {});
    syncTopbarAndShell();
    if (store.activeRepoId) {
      await loadAndRenderRepo(store.activeRepoId, actions, false);
    } else {
      renderSidebar(actions);
      renderWorkspace(actions, { preserveScroll: false });
    }
  } catch (err) {
    showToast(err.message);
  }
}

boot();
