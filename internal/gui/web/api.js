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
  const resp = await fetch(path, opts);
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    throw new Error(data.error || `HTTP ${resp.status}`);
  }
  return data;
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
  fetchRemotes: (repo_id, remote = '', prune = false) => request('POST', '/api/gitops/fetch', { repo_id, remote, prune }),
  pullFFOnly: (repo_id, remote = '') => request('POST', '/api/gitops/pull', { repo_id, remote }),
  pushRemotes: (repo_id, remotes, with_tags = false) => request('POST', '/api/gitops/push', { repo_id, remotes, with_tags }),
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
  remoteSetUrl: (repo_id, name, url) => request('POST', '/api/gitops/remote/set-url', { repo_id, name, url }),
  remoteRename: (repo_id, old_name, new_name) => request('POST', '/api/gitops/remote/rename', { repo_id, old_name, new_name }),
  stashDiff: (id, ref) => request('GET', `/api/repo/stash/diff?id=${encodeURIComponent(id)}&ref=${encodeURIComponent(ref)}`),
  stashPush: (repo_id, message = '', include_untracked = true) => request('POST', '/api/gitops/stash/push', { repo_id, message, include_untracked }),
  stashApply: (repo_id, ref, pop = false) => request('POST', '/api/gitops/stash/apply', { repo_id, ref, pop }),
  stashDrop: (repo_id, ref) => request('POST', '/api/gitops/stash/drop', { repo_id, ref }),
  tagCreate: (repo_id, payload) => request('POST', '/api/gitops/tag/create', { repo_id, ...payload }),
  tagDelete: (repo_id, name) => request('POST', '/api/gitops/tag/delete', { repo_id, name }),
  tagPush: (repo_id, remote, name) => request('POST', '/api/gitops/tag/push', { repo_id, remote, name }),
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
