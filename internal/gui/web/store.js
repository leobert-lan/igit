export const store = {
  repos: [],
  groups: [],
  tags: [],
  hiddenDirs: [],
  foldedDirs: [],
  roots: [],
  lastScan: null,
  scanProgress: { running: false },
  workspaceDirty: false,
  workspaceRendered: false,
  savedWorkspaceScroll: { bodyTop: 0, bodyLeft: 0, sidebarTop: 0 },

  // Navigation & filter state
  nav: { type: 'quick', id: 'all' }, // quick: all|ungrouped|dirty|unpushed|noremote|dupes, group: name, dir: path
  viewMode: 'list', // list | tree | kanban
  statusFilters: new Set(),
  tagFilters: [],
  grepQuery: '',
  grepRegex: false,
  grepHitsById: null, // Map<repoID, FieldMatch[]> | null when no grep active
  grepError: '',

  selectedIds: new Set(),
  expandedFolded: new Set(),
  collapsedTreeDirs: new Set(),
  undoStack: [],

  // Single repo state
  activeRepoId: null,
  repoQueueIds: [],
  repoDetail: null,
  repoTab: 'overview',
  selectedFile: null,
  selectedDiff: null,
  selectedCommitSha: null,
  selectedCommitFile: null,
  graphScope: 'all', // 'all' | 'head' | 'branch:<name>'
  graphQuery: '',
  graphAuthor: '',
  graphPath: '',
  commitFilesFlat: false,
  changesFlat: false,
  commitDraftByRepo: new Map(), // repoId -> { message, amend }

  draggingIds: [],
};

export function recomputeStoreTags() {
  const counts = new Map();
  const canon = new Map();
  for (const r of store.repos) {
    for (const t of (r.tags || [])) {
      const low = t.toLowerCase();
      if (!canon.has(low)) canon.set(low, t);
      counts.set(low, (counts.get(low) || 0) + 1);
    }
  }
  store.tags = Array.from(counts.entries())
    .map(([low, count]) => ({ name: canon.get(low), count }))
    .sort((a, b) => b.count - a.count || a.name.toLowerCase().localeCompare(b.name.toLowerCase()));
}

export function patchStoreRepo(updatedRepo) {
  if (!updatedRepo || !updatedRepo.id) return false;
  const idx = store.repos.findIndex(r => r.id === updatedRepo.id);
  if (idx < 0) return false;
  store.repos[idx] = { ...store.repos[idx], ...updatedRepo };
  recomputeStoreTags();
  return true;
}

export function normPath(p) {
  return (p || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase();
}

export function isUnderDir(repoPath, dirPath) {
  const rp = normPath(repoPath);
  const dp = normPath(dirPath);
  if (!dp) return false;
  return rp === dp || rp.startsWith(dp + '/');
}

export function pathSep(p) {
  return (p || '').includes('\\') ? '\\' : '/';
}

export function parentDir(p) {
  const s = (p || '').replace(/[\\/]+$/, '');
  const idx = Math.max(s.lastIndexOf('/'), s.lastIndexOf('\\'));
  return idx > 0 ? s.slice(0, idx) : s;
}

export function currentScopeLabel() {
  if (store.nav.type === 'quick') {
    const labels = {
      all: '全部',
      ungrouped: '未分组',
      dirty: '有改动',
      unpushed: '待推送',
      noremote: '无远端',
      dupes: '重复',
    };
    return labels[store.nav.id] || '全部';
  }
  if (store.nav.type === 'group') return store.nav.id;
  if (store.nav.type === 'dir') return store.nav.id;
  return '全部';
}

export function currentScopeExpr() {
  if (store.nav.type === 'group') return `group:${store.nav.id}`;
  if (store.nav.type === 'dir') return `file:${store.nav.id}`;
  return '';
}

export function getFilteredRepos() {
  let pool = store.repos;
  if (store.nav.type === 'quick') {
    switch (store.nav.id) {
      case 'ungrouped': pool = pool.filter(r => !r.group); break;
      case 'dirty': pool = pool.filter(r => r.dirty); break;
      case 'unpushed': pool = pool.filter(r => r.ahead > 0); break;
      case 'noremote': pool = pool.filter(r => !r.primary_url); break;
      case 'dupes': pool = pool.filter(r => r.is_dupe); break;
    }
  } else if (store.nav.type === 'group') {
    pool = pool.filter(r => (r.group || '').toLowerCase() === store.nav.id.toLowerCase());
  } else if (store.nav.type === 'dir') {
    pool = pool.filter(r => isUnderDir(r.path, store.nav.id));
  }

  if (store.statusFilters.has('dirty')) pool = pool.filter(r => r.dirty);
  if (store.statusFilters.has('unpushed')) pool = pool.filter(r => r.ahead > 0);
  if (store.statusFilters.has('noremote')) pool = pool.filter(r => !r.primary_url);

  if (store.tagFilters.length > 0) {
    pool = pool.filter(r => {
      const low = (r.tags || []).map(t => t.toLowerCase());
      return store.tagFilters.every(tf => low.includes(tf.toLowerCase()));
    });
  }

  if (store.grepQuery.trim() && store.grepHitsById instanceof Map) {
    pool = pool.filter(r => store.grepHitsById.has(r.id));
  }

  return pool;
}

export function applyInitialURLParams() {
  const q = new URLSearchParams(window.location.search);
  const scope = (q.get('scope') || '').trim();
  const grep = (q.get('q') || '').trim();
  const regex = q.get('regex') === '1';
  const repo = (q.get('repo') || '').trim();

  if (scope) {
    const low = scope.toLowerCase();
    if (low.startsWith('group:')) {
      store.nav = { type: 'group', id: scope.slice(6) };
    } else if (low.startsWith('file:')) {
      store.nav = { type: 'dir', id: scope.slice(5) };
    } else if (low.startsWith('tag:')) {
      store.tagFilters = [scope.slice(4)];
    }
  }
  if (grep) {
    store.grepQuery = grep;
    store.grepRegex = regex;
  }
  if (repo) {
    store.activeRepoId = repo;
  }
  // 清理地址栏，保持干净
  if (window.location.search) {
    window.history.replaceState({}, '', '/');
  }
}
