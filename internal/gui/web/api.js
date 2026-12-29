let inFlightWrites = 0;
const ownedSeqs = new Set();
const idleListeners = new Set();

function recordOwnedSeqRange(resp) {
  const start = parseInt(resp.headers.get('X-IGIT-Seq-Start') || '0', 10);
  const end = parseInt(resp.headers.get('X-IGIT-Seq-End') || '0', 10);
  if (end > start) {
    for (let q = start + 1; q <= end; q++) {
      ownedSeqs.add(q);
    }
    if (ownedSeqs.size > 240) {
      const sorted = Array.from(ownedSeqs).sort((a, b) => a - b);
      for (let i = 0; i < sorted.length - 120; i++) {
        ownedSeqs.delete(sorted[i]);
      }
    }
  }
}

export function hasInFlightWrites() {
  return inFlightWrites > 0;
}

export function isOwnedStateSeq(seq) {
  return !!seq && ownedSeqs.has(seq);
}

export function onWritesIdle(fn) {
  idleListeners.add(fn);
  return () => idleListeners.delete(fn);
}

function isStateTrackingWrite(method, path) {
  if (method === 'GET' || method === 'HEAD' || method === 'OPTIONS') return false;
  // /api/scan 是异步任务，状态变更在后台完成后通过 SSE 通知
  if (path === '/api/scan') return false;
  return true;
}

async function request(method, path, body) {
  const opts = {
    method,
    headers: { 'Accept': 'application/json' },
    credentials: 'same-origin',
  };
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  const trackWrite = isStateTrackingWrite(method, path);
  if (trackWrite) inFlightWrites++;
  try {
    const resp = await fetch(path, opts);
    if (trackWrite) recordOwnedSeqRange(resp);
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      const err = new Error(data.error || `HTTP ${resp.status}`);
      err.status = resp.status;
      err.code = data.code || '';
      err.data = data;
      throw err;
    }
    return data;
  } finally {
    if (trackWrite) {
      inFlightWrites = Math.max(0, inFlightWrites - 1);
      if (inFlightWrites === 0) {
        for (const fn of idleListeners) {
          try { fn(); } catch {}
        }
      }
    }
  }
}

export const api = {
  workspace: () => request('GET', '/api/workspace'),
  search: (params) => {
    const q = new URLSearchParams();
    if (params.scope) q.set('scope', params.scope);
    if (params.q) q.set('q', params.q);
    if (params.regex) q.set('regex', '1');
    return request('GET', `/api/search?${q.toString()}`);
  },
  createGroup: (name) => request('POST', '/api/groups', { name }),
  renameGroup: (old_name, new_name) => request('PATCH', '/api/groups', { old_name, new_name }),
  deleteGroup: (name) => request('DELETE', '/api/groups', { name }),
  moveReposToGroup: (repo_ids, target_group) => request('POST', '/api/groups/move', { repo_ids, target_group }),
  undoGroupChanges: (changes) => request('POST', '/api/groups/undo', { changes }),
  renameGlobalTag: (old_tag, new_tag) => request('PATCH', '/api/tags', { old_tag, new_tag }),
  deleteGlobalTag: (tag) => request('DELETE', '/api/tags', { tag }),
  hideDir: (path) => request('POST', '/api/dirs/hide', { path }),
  unhideDir: (path) => request('POST', '/api/dirs/unhide', { path }),
  foldDir: (path) => request('POST', '/api/dirs/fold', { path }),
  unfoldDir: (path) => request('POST', '/api/dirs/unfold', { path }),
  startScan: (opts = {}) => request('POST', '/api/scan', opts),
  getConfig: () => request('GET', '/api/config'),
  addScanRoot: (path) => request('POST', '/api/config/roots/add', { path }),
  removeScanRoot: (path) => request('POST', '/api/config/roots/remove', { path }),
  mutateExclude: (action, value) => request('POST', '/api/config/excludes', { action, value }),
  updateSettings: (patch) => request('PATCH', '/api/config/settings', patch),
  discoverRoots: () => request('POST', '/api/config/discover', {}),
  pruneMissing: () => request('POST', '/api/state/prune', {}),
  pruneOutsideRoots: () => request('POST', '/api/state/prune-outside', {}),
  removeRepoRecord: (repo_id) => request('POST', '/api/repo/remove', { repo_id }),

  // Phase 3 & 4 Repo & GitOps APIs
  repoDetail: (id) => request('GET', `/api/repo/detail?id=${encodeURIComponent(id)}`),
  repoFile: (id, file) => request('GET', `/api/repo/file?id=${encodeURIComponent(id)}&path=${encodeURIComponent(file)}`),
  repoRawUrl: (id, file) => `/api/repo/raw?id=${encodeURIComponent(id)}&path=${encodeURIComponent(file)}`,
  repoTree: (id, dir = '') => request('GET', `/api/repo/tree?id=${encodeURIComponent(id)}&dir=${encodeURIComponent(dir)}`),
  revealFile: (repo_id, path) => request('POST', '/api/repo/reveal', { repo_id, path }),
  repoDiff: (id, file, section) => request('GET', `/api/repo/diff?id=${encodeURIComponent(id)}&path=${encodeURIComponent(file)}&section=${encodeURIComponent(section)}`),
  repoLog: (params) => {
    const q = new URLSearchParams();
    q.set('id', params.id);
    if (params.scope) q.set('scope', params.scope);
    if (params.q) q.set('q', params.q);
    if (params.author) q.set('author', params.author);
    if (params.path) q.set('path', params.path);
    if (params.skip) q.set('skip', String(params.skip));
    if (params.limit) q.set('limit', String(params.limit));
    return request('GET', `/api/repo/log?${q.toString()}`);
  },
  repoCommitDetail: (id, sha) => request('GET', `/api/repo/commit?id=${encodeURIComponent(id)}&sha=${encodeURIComponent(sha)}`),
  repoCommitFileDiff: (id, sha, file, oldPath = '') => {
    const q = new URLSearchParams({ id, sha, path: file });
    if (oldPath) q.set('old_path', oldPath);
    return request('GET', `/api/repo/commit/diff?${q.toString()}`);
  },
  repoHeadMessage: (id) => request('GET', `/api/repo/head-message?id=${encodeURIComponent(id)}`),
  toggleTag: (repo_id, tag) => request('POST', '/api/repo/tag', { repo_id, tag }),
  setNote: (repo_id, note) => request('POST', '/api/repo/note', { repo_id, note }),
  openDir: (repo_id) => request('POST', '/api/repo/open', { repo_id }),
  launchTig: (repo_id, view = 'auto') => request('POST', '/api/repo/tig', { repo_id, view }),
  refreshRepo: (repo_id) => request('POST', '/api/repo/refresh', { repo_id }),
  stageFiles: (repo_id, paths = [], all = false) => request('POST', '/api/gitops/stage', { repo_id, paths, all }),
  unstageFiles: (repo_id, paths = [], all = false) => request('POST', '/api/gitops/unstage', { repo_id, paths, all }),
  discardFiles: (repo_id, paths = [], untracked_paths = []) => request('POST', '/api/gitops/discard', { repo_id, paths, untracked_paths }),
  ignoreRead: (id, target = 'gitignore') => request('GET', `/api/gitops/ignore/read?id=${encodeURIComponent(id)}&target=${encodeURIComponent(target)}`),
  ignoreSave: (repo_id, target, content) => request('POST', '/api/gitops/ignore/save', { repo_id, target, content }),
  ignoreCheck: (id, path) => request('GET', `/api/gitops/ignore/check?id=${encodeURIComponent(id)}&path=${encodeURIComponent(path)}`),
  ignoreAdd: (repo_id, patterns, opts = {}) => request('POST', '/api/gitops/ignore', { repo_id, patterns, ...opts }),
  commitAll: (repo_id, message) => request('POST', '/api/gitops/commit', { repo_id, message }),
  commitFlexible: (repo_id, payload) => request('POST', '/api/gitops/commit', { repo_id, ...payload }),
  fetchRemotes: (repo_id, remote = '', prune = false, auth = null) =>
    request('POST', '/api/gitops/fetch', auth ? { repo_id, remote, prune, auth } : { repo_id, remote, prune }),
  pullFFOnly: (repo_id, remote = '', auth = null) =>
    request('POST', '/api/gitops/pull', auth ? { repo_id, remote, auth } : { repo_id, remote }),
  updateRepo: (repo_id, opts = {}) =>
    request('POST', '/api/gitops/update', { repo_id, ...opts }),
  pushRemotes: (repo_id, remotes, with_tags = false, auth = null) =>
    request('POST', '/api/gitops/push', auth ? { repo_id, remotes, with_tags, auth } : { repo_id, remotes, with_tags }),
  checkoutBranch: (repo_id, payload) => request('POST', '/api/gitops/checkout', { repo_id, ...payload }),
  branchCreate: (repo_id, payload) => request('POST', '/api/gitops/branch/create', { repo_id, ...payload }),
  branchRename: (repo_id, old_name, new_name) => request('POST', '/api/gitops/branch/rename', { repo_id, old_name, new_name }),
  branchDelete: (repo_id, name, force = false) => request('POST', '/api/gitops/branch/delete', { repo_id, name, force }),
  mergeRef: (repo_id, ref, mode = 'default') => request('POST', '/api/gitops/merge', { repo_id, ref, mode }),
  cherryPick: (repo_id, sha) => request('POST', '/api/gitops/cherry-pick', { repo_id, sha }),
  resolveConflict: (repo_id, path, strategy) => request('POST', '/api/gitops/conflict/resolve', { repo_id, path, strategy }),
  opContinue: (repo_id, message = '') => request('POST', '/api/gitops/op/continue', { repo_id, message }),
  opAbort: (repo_id) => request('POST', '/api/gitops/op/abort', { repo_id }),
  remoteAdd: (repo_id, name, url) => request('POST', '/api/gitops/remote/add', { repo_id, name, url }),
  remoteRemove: (repo_id, name) => request('POST', '/api/gitops/remote/remove', { repo_id, name }),
  remoteConfig: (repo_id, payload) => request('POST', '/api/gitops/remote/config', { repo_id, ...payload }),
  remoteAuthMode: (repo_id, remote, mode) => request('POST', '/api/gitops/remote/auth-mode', { repo_id, remote, mode }),
  remoteSwitchProtocol: (repo_id, remote, protocol) => request('POST', '/api/gitops/remote/switch-protocol', { repo_id, remote, protocol }),
  remoteSetUrl: (repo_id, name, url) => request('POST', '/api/gitops/remote/set-url', { repo_id, name, url }),
  remoteRename: (repo_id, old_name, new_name) => request('POST', '/api/gitops/remote/rename', { repo_id, old_name, new_name }),
  stashDiff: (id, ref) => request('GET', `/api/repo/stash/diff?id=${encodeURIComponent(id)}&ref=${encodeURIComponent(ref)}`),
  stashPush: (repo_id, message = '', include_untracked = true) => request('POST', '/api/gitops/stash/push', { repo_id, message, include_untracked }),
  stashApply: (repo_id, ref, pop = false) => request('POST', '/api/gitops/stash/apply', { repo_id, ref, pop }),
  stashDrop: (repo_id, ref) => request('POST', '/api/gitops/stash/drop', { repo_id, ref }),
  tagCreate: (repo_id, payload) => request('POST', '/api/gitops/tag/create', { repo_id, ...payload }),
  tagDelete: (repo_id, name) => request('POST', '/api/gitops/tag/delete', { repo_id, name }),
  tagPush: (repo_id, remote, name, auth = null) =>
    request('POST', '/api/gitops/tag/push', auth ? { repo_id, remote, name, auth } : { repo_id, remote, name }),

  // Vault, Providers & Share APIs
  vaultStatus: () => request('GET', '/api/vault/status'),
  vaultInit: (payload) => request('POST', '/api/vault/init', payload),
  vaultUnlock: (password) => request('POST', '/api/vault/unlock', { password }),
  vaultLock: () => request('POST', '/api/vault/lock', {}),
  vaultChangePassword: (old_password, new_password) => request('POST', '/api/vault/password', { old_password, new_password }),
  vaultSetProtection: (payload) => request('POST', '/api/vault/protection', payload),
  vaultSetAutoLock: (auto_lock_minutes) => request('POST', '/api/vault/autolock', { auto_lock_minutes }),
  listProviders: () => request('GET', '/api/providers'),
  saveProvider: (payload) => request('POST', '/api/providers/save', payload),
  deleteProvider: (id) => request('POST', '/api/providers/delete', { id }),
  testProvider: (payload) => request('POST', '/api/providers/test', payload),
  updateAndroidEndpoint: (id, base_url, sync_remotes) => request('POST', '/api/providers/android-endpoint', { id, base_url, sync_remotes }),
  mintGiteaToken: (payload) => request('POST', '/api/providers/gitea/mint-token', payload),
  listSSHKeys: () => request('GET', '/api/ssh-keys'),
  saveSSHKey: (payload) => request('POST', '/api/ssh-keys/save', payload),
  deleteSSHKey: (key_id, scope = 'all') => request('POST', '/api/ssh-keys/delete', { key_id, scope }),
  clearSSHSession: () => request('POST', '/api/ssh-keys/clear-session', {}),
  sharePrepare: (repo_id, profile_id) => request('POST', '/api/share/prepare', { repo_id, profile_id }),
  shareExecute: (payload) => request('POST', '/api/share/execute', payload),
};

export function connectEvents(handlers) {
  const es = new EventSource('/api/events');
  for (const [ev, fn] of Object.entries(handlers)) {
    es.addEventListener(ev, (e) => {
      let data = null;
      try { data = JSON.parse(e.data); } catch {}
      fn(data);
    });
  }
  return es;
}
