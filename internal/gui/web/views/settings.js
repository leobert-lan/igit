import { api } from '../api.js';
import { escapeHtml, openModal, closeModal, showToast } from '../components/ui.js';
import { formatVaultStatusText, isVaultRequiredError, openVaultUnlockModal } from '../components/vault_modal.js';

let activeTab = 'roots';
let discovered = null;
let editingProvider = null; // null | { mode: 'new'|'edit', data: {...} }

export async function openSettingsModal(actions, initialTab) {
  if (initialTab) activeTab = initialTab;
  discovered = null;
  editingProvider = null;
  await renderSettings(actions);
}

async function renderSettings(actions) {
  let cfg;
  let provSnap = { vault: null, providers: [], guides: {} };
  try {
    [cfg, provSnap] = await Promise.all([api.getConfig(), api.listProviders()]);
  } catch (err) {
    showToast(err.message);
    return;
  }

  const tabs = [
    { id: 'roots', label: `根目录 ${cfg.roots.length}` },
    { id: 'excludes', label: `排除 ${cfg.exclude_names.length + cfg.exclude_paths.length}` },
    { id: 'params', label: '参数' },
    { id: 'providers', label: `平台与密钥 ${(provSnap.providers || []).length}` },
  ];

  openModal(`
    <div class="modal-head">
      <span>配置中心</span>
      <button id="sClose" class="mini-btn">✕</button>
    </div>
    <div class="tab-strip" style="background:var(--content)">
      ${tabs.map(t => `<button class="tab-btn ${activeTab === t.id ? 'active' : ''}" data-stab="${t.id}">${escapeHtml(t.label)}</button>`).join('')}
    </div>
    <div id="sBody" class="modal-body" style="max-height:68vh"></div>
  `);

  document.getElementById('modalCard').classList.add('modal-card-lg');
  const closeAndReset = () => {
    editingProvider = null;
    document.getElementById('modalCard').classList.remove('modal-card-lg');
    closeModal();
  };
  document.getElementById('sClose').onclick = closeAndReset;

  document.querySelectorAll('[data-stab]').forEach(btn => {
    btn.onclick = () => {
      activeTab = btn.getAttribute('data-stab');
      editingProvider = null;
      renderSettings(actions);
    };
  });

  const body = document.getElementById('sBody');
  if (activeTab === 'roots') renderRootsTab(body, cfg, actions, closeAndReset);
  else if (activeTab === 'excludes') renderExcludesTab(body, cfg, actions);
  else if (activeTab === 'providers') renderProvidersTab(body, provSnap, actions);
  else renderParamsTab(body, cfg, actions);
}

function renderRootsTab(body, cfg, actions, closeAndReset) {
  const rootsHtml = cfg.roots.length
    ? cfg.roots.map(rt => `
      <div class="modal-row">
        <div style="min-width:0;flex:1">
          <div class="mono truncate" title="${escapeHtml(rt.path)}">${escapeHtml(rt.path)}</div>
        </div>
        <div style="display:flex;align-items:center;gap:6px;flex-shrink:0">
          ${rt.exists ? `<span class="badge mono">${rt.repo_count}</span>` : '<span class="badge badge-error">无效</span>'}
          ${rt.exists ? `<button class="btn btn-xs s-scan-root" data-root="${escapeHtml(rt.path)}">扫描</button>` : ''}
          <button class="btn btn-xs btn-danger s-rm-root" data-root="${escapeHtml(rt.path)}">移除</button>
        </div>
      </div>`).join('')
    : '<div class="muted" style="padding:10px 0">暂无扫描根目录</div>';

  let discoverHtml = '';
  if (discovered !== null) {
    discoverHtml = `
      <div class="subpanel" style="margin-top:10px">
        <div class="subpanel-head"><span>探测结果</span><span class="mono muted">${discovered.length}</span></div>
        <div class="subpanel-list" style="max-height:180px">
          ${discovered.length ? discovered.map(c => `
            <div class="sub-row">
              <span class="mono truncate" title="${escapeHtml(c.path)}">${escapeHtml(c.path)}</span>
              <span style="display:flex;align-items:center;gap:6px;flex-shrink:0">
                <span class="badge mono">${c.count}</span>
                ${c.in_roots
                  ? '<span class="badge badge-success">已加入</span>'
                  : `<button class="btn btn-xs btn-primary s-add-cand" data-path="${escapeHtml(c.path)}">添加</button>`}
              </span>
            </div>`).join('') : '<div class="sub-row muted">未发现目录</div>'}
        </div>
      </div>`;
  }

  const outside = cfg.outside_root_repos || [];
  const cleanupRows = [];
  if (outside.length > 0) {
    cleanupRows.push(`
      <div class="modal-row">
        <span>根目录外记录 <span class="badge badge-warning mono">${outside.length}</span></span>
        <button id="sPruneOutsideBtn" class="btn btn-xs btn-danger">清理记录</button>
      </div>`);
  }
  if (cfg.missing_count > 0) {
    cleanupRows.push(`
      <div class="modal-row">
        <span>磁盘已丢失 <span class="badge badge-error mono">${cfg.missing_count}</span></span>
        <button id="sPruneMissingBtn" class="btn btn-xs btn-danger">清理丢失</button>
      </div>`);
  }

  body.innerHTML = `
    <div class="field-stack">
      <div style="display:flex;gap:6px">
        <input id="sAddRootInp" class="field-input mono" style="flex:1" placeholder="~/work 或绝对路径..." />
        <button id="sAddRootBtn" class="btn btn-primary">添加</button>
        <button id="sDiscoverBtn" class="btn">探测</button>
      </div>

      <div class="subpanel">
        <div class="subpanel-head"><span>已配置根目录</span><span class="mono muted">${cfg.roots.length}</span></div>
        <div style="padding:0 11px">${rootsHtml}</div>
      </div>

      ${discoverHtml}

      ${cleanupRows.length ? `
        <div class="subpanel">
          <div class="subpanel-head"><span>索引清理</span></div>
          <div style="padding:0 11px">${cleanupRows.join('')}</div>
        </div>` : ''}
    </div>
  `;

  const inp = body.querySelector('#sAddRootInp');
  const doAdd = async (p) => {
    const val = (p !== undefined ? p : inp.value).trim();
    if (!val) return;
    try {
      const res = await api.addScanRoot(val);
      if (res.added) showToast(`已添加 ${res.path}`);
      else showToast('目录已在列表中');
      await actions.reload();
      await renderSettings(actions);
    } catch (err) {
      showToast(err.message);
    }
  };
  body.querySelector('#sAddRootBtn').onclick = () => doAdd();
  inp.onkeydown = (e) => { if (e.key === 'Enter') doAdd(); };

  body.querySelector('#sDiscoverBtn').onclick = async () => {
    const btn = body.querySelector('#sDiscoverBtn');
    btn.disabled = true;
    btn.textContent = '探测中...';
    try {
      const res = await api.discoverRoots();
      discovered = res.candidates || [];
      await renderSettings(actions);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
      btn.textContent = '探测';
    }
  };

  body.querySelectorAll('.s-add-cand').forEach(btn => {
    btn.onclick = () => doAdd(btn.getAttribute('data-path'));
  });

  body.querySelectorAll('.s-rm-root').forEach(btn => {
    btn.onclick = async () => {
      const p = btn.getAttribute('data-root');
      try {
        await api.removeScanRoot(p);
        showToast(`已移除 ${p}`);
        await actions.reload();
        await renderSettings(actions);
      } catch (err) {
        showToast(err.message);
      }
    };
  });

  body.querySelectorAll('.s-scan-root').forEach(btn => {
    btn.onclick = async () => {
      const p = btn.getAttribute('data-root');
      try {
        await api.startScan({ roots: [p] });
        closeAndReset();
      } catch (err) {
        showToast(err.message);
      }
    };
  });

  const pruneOutBtn = body.querySelector('#sPruneOutsideBtn');
  if (pruneOutBtn) {
    pruneOutBtn.onclick = () => {
      openModal(`
        <div class="modal-head"><span>清理根目录外记录</span><button id="poX" class="mini-btn">✕</button></div>
        <div class="modal-body field-stack">
          <div>仅从索引移除以下 ${outside.length} 条记录，不动磁盘文件。</div>
          <div class="subpanel" style="max-height:220px;overflow:auto;padding:4px 10px">
            ${outside.map(p => `<div class="mono muted truncate" style="padding:3px 0;font-size:12px">${escapeHtml(p)}</div>`).join('')}
          </div>
        </div>
        <div class="modal-foot">
          <button id="poCancel" class="btn">取消</button>
          <button id="poOk" class="btn btn-danger">清理 ${outside.length}</button>
        </div>
      `);
      document.getElementById('poX').onclick = () => renderSettings(actions);
      document.getElementById('poCancel').onclick = () => renderSettings(actions);
      document.getElementById('poOk').onclick = async () => {
        try {
          const res = await api.pruneOutsideRoots();
          showToast(`已清理 ${res.removed} 条记录`);
          await actions.reload();
          await renderSettings(actions);
        } catch (err) {
          showToast(err.message);
        }
      };
    };
  }

  const pruneMissBtn = body.querySelector('#sPruneMissingBtn');
  if (pruneMissBtn) {
    pruneMissBtn.onclick = async () => {
      try {
        const res = await api.pruneMissing();
        showToast(`已清理 ${res.removed} 条丢失记录`);
        await actions.reload();
        await renderSettings(actions);
      } catch (err) {
        showToast(err.message);
      }
    };
  }
}

function renderExcludesTab(body, cfg, actions) {
  body.innerHTML = `
    <div class="field-stack">
      <div class="subpanel">
        <div class="subpanel-head"><span>排除目录名</span><span class="mono muted">${cfg.exclude_names.length}</span></div>
        <div style="padding:10px 11px;display:flex;flex-direction:column;gap:8px">
          <div style="display:flex;gap:6px">
            <input id="exNameInp" class="field-input mono" style="flex:1" placeholder="目录名，如 .gemini" />
            <button id="exNameAdd" class="btn btn-primary btn-xs">添加</button>
          </div>
          <div class="chip-wrap" style="padding:0">
            ${cfg.exclude_names.map(n => `<button class="chip ex-rm-name" data-v="${escapeHtml(n)}">${escapeHtml(n)} ×</button>`).join('')}
          </div>
        </div>
      </div>

      <div class="subpanel">
        <div class="subpanel-head"><span>排除路径</span><span class="mono muted">${cfg.exclude_paths.length}</span></div>
        <div style="padding:10px 11px;display:flex;flex-direction:column;gap:8px">
          <div style="display:flex;gap:6px">
            <input id="exPathInp" class="field-input mono" style="flex:1" placeholder="路径前缀..." />
            <button id="exPathAdd" class="btn btn-primary btn-xs">添加</button>
          </div>
          <div>
            ${cfg.exclude_paths.length
              ? cfg.exclude_paths.map(p => `
                <div class="modal-row">
                  <span class="mono truncate">${escapeHtml(p)}</span>
                  <button class="btn btn-xs btn-danger ex-rm-path" data-v="${escapeHtml(p)}">移除</button>
                </div>`).join('')
              : '<div class="muted">无</div>'}
          </div>
        </div>
      </div>
    </div>
  `;

  const mutate = async (action, val) => {
    const v = (val || '').trim();
    if (!v) return;
    try {
      await api.mutateExclude(action, v);
      await renderSettings(actions);
    } catch (err) {
      showToast(err.message);
    }
  };

  const nameInp = body.querySelector('#exNameInp');
  body.querySelector('#exNameAdd').onclick = () => mutate('add_name', nameInp.value);
  nameInp.onkeydown = (e) => { if (e.key === 'Enter') mutate('add_name', nameInp.value); };
  body.querySelectorAll('.ex-rm-name').forEach(b => {
    b.onclick = () => mutate('rm_name', b.getAttribute('data-v'));
  });

  const pathInp = body.querySelector('#exPathInp');
  body.querySelector('#exPathAdd').onclick = () => mutate('add_path', pathInp.value);
  pathInp.onkeydown = (e) => { if (e.key === 'Enter') mutate('add_path', pathInp.value); };
  body.querySelectorAll('.ex-rm-path').forEach(b => {
    b.onclick = () => mutate('rm_path', b.getAttribute('data-v'));
  });
}

function renderParamsTab(body, cfg, actions) {
  body.innerHTML = `
    <div class="field-stack">
      <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
        <label class="field-label">并发数<input id="pJobs" type="number" min="1" max="64" class="field-input mono" value="${cfg.jobs}" /></label>
        <label class="field-label">最大深度<input id="pDepth" type="number" min="1" max="50" class="field-input mono" value="${cfg.max_depth}" /></label>
      </div>
      <div style="display:flex;gap:18px;padding:4px 0">
        <label style="display:inline-flex;align-items:center;gap:6px;cursor:pointer">
          <input id="pFast" type="checkbox" ${cfg.fast ? 'checked' : ''} /> Fast
        </label>
        <label style="display:inline-flex;align-items:center;gap:6px;cursor:pointer">
          <input id="pDeep" type="checkbox" ${cfg.deep ? 'checked' : ''} /> Deep
        </label>
        <label style="display:inline-flex;align-items:center;gap:6px;cursor:pointer">
          <input id="pAutoOpen" type="checkbox" ${cfg.auto_open_export ? 'checked' : ''} /> 导出后打开
        </label>
      </div>
      <label class="field-label">Git<input id="pGit" class="field-input mono" value="${escapeHtml(cfg.git_exe || '')}" placeholder="默认 PATH" /></label>
      <label class="field-label">Tig<input id="pTig" class="field-input mono" value="${escapeHtml(cfg.tig_exe || '')}" placeholder="默认 PATH" /></label>
      <label class="field-label">终端模板<input id="pTerm" class="field-input mono" value="${escapeHtml(cfg.term_cmd || '')}" placeholder="默认系统终端" /></label>
      <label class="field-label">导出目录<input id="pExport" class="field-input mono" value="${escapeHtml(cfg.export_dir || '')}" placeholder="~/.igit/exports" /></label>
      <div class="mono muted truncate" style="font-size:11.5px;padding-top:4px">${escapeHtml(cfg.config_path)}</div>
      <div style="display:flex;justify-content:flex-end;padding-top:6px">
        <button id="pSaveBtn" class="btn btn-primary">保存</button>
      </div>
    </div>
  `;

  body.querySelector('#pSaveBtn').onclick = async () => {
    try {
      await api.updateSettings({
        jobs: parseInt(body.querySelector('#pJobs').value, 10),
        max_depth: parseInt(body.querySelector('#pDepth').value, 10),
        fast: body.querySelector('#pFast').checked,
        deep: body.querySelector('#pDeep').checked,
        auto_open_export: body.querySelector('#pAutoOpen').checked,
        git_exe: body.querySelector('#pGit').value.trim(),
        tig_exe: body.querySelector('#pTig').value.trim(),
        term_cmd: body.querySelector('#pTerm').value.trim(),
        export_dir: body.querySelector('#pExport').value.trim(),
      });
      showToast('配置已保存');
      await actions.reload();
      await renderSettings(actions);
    } catch (err) {
      showToast(err.message);
    }
  };
}

function zoneTag(zone) {
  if (zone === 'public_cloud') return '<span class="badge badge-warning">公网</span>';
  if (zone === 'relay') return '<span class="badge badge-primary">摆渡</span>';
  return '<span class="badge badge-success">私有</span>';
}

function defaultPreset(type) {
  switch (type) {
    case 'github':
      return { id: 'github', name: 'GitHub', type: 'github', base_url: 'https://github.com', default_remote_name: 'github', protocol: 'https', git_auth_mode: 'auto', default_private: true, syncer_meta_enabled: false };
    case 'gitee':
      return { id: 'gitee', name: 'Gitee', type: 'gitee', base_url: 'https://gitee.com', default_remote_name: 'gitee', protocol: 'https', git_auth_mode: 'auto', default_private: true, syncer_meta_enabled: false };
    case 'gitea':
      return { id: 'gitea', name: '自托管 Gitea', type: 'gitea', base_url: '', default_remote_name: 'gitea', protocol: 'https', git_auth_mode: 'auto', default_private: true, auto_create_org: true, bypass_proxy: true, allow_insecure_ssl: false, syncer_meta_enabled: false };
    case 'androidgit':
      return { id: 'android', name: 'AndroidGit', type: 'androidgit', base_url: '', username: 'admin', default_remote_name: 'android', protocol: 'https', git_auth_mode: 'auto', default_private: true, bypass_proxy: true, allow_insecure_ssl: false, syncer_meta_enabled: true };
    default:
      return { id: type, name: type, type, base_url: '', protocol: 'https', git_auth_mode: 'auto', default_private: true };
  }
}

function gitAuthModeBadge(mode) {
  if (mode === 'pat') return '<span class="badge badge-primary">优先 PAT</span>';
  if (mode === 'ssh') return '<span class="badge badge-primary">优先 SSH</span>';
  return '';
}

function renderProvidersTab(body, provSnap, actions) {
  const vault = provSnap.vault || { initialized: false, protected: true, unlocked: false, auto_lock_minutes: 15 };
  const providers = provSnap.providers || [];
  const guides = provSnap.guides || {};
  const sshKeys = provSnap.ssh_keys || [];
  const sshAgentAvail = !!provSnap.ssh_agent_available;

  if (editingProvider) {
    renderProviderEditor(body, editingProvider, guides, actions);
    return;
  }

  let vaultBadge = '<span class="badge badge-warning">未初始化</span>';
  if (vault.initialized) {
    if (!vault.protected) vaultBadge = '<span class="badge badge-primary">免密</span>';
    else if (vault.unlocked) vaultBadge = `<span class="badge badge-success">${escapeHtml(formatVaultStatusText(vault))}</span>`;
    else vaultBadge = '<span class="badge badge-warning">已锁定</span>';
  }

  const vaultActions = !vault.initialized
    ? '<button id="vInitBtn" class="btn btn-xs btn-primary">初始化</button>'
    : vault.protected
      ? `
        ${vault.unlocked
          ? '<button id="vLockBtn" class="btn btn-xs">锁定</button>'
          : '<button id="vUnlockBtn" class="btn btn-xs btn-primary">解锁</button>'}
        <button id="vChgPwBtn" class="btn btn-xs">改密码</button>
        <button id="vToggleProtBtn" class="btn btn-xs">关闭保护</button>
      `
      : '<button id="vToggleProtBtn" class="btn btn-xs btn-primary">开启主密码</button>';

  const listHtml = providers.length
    ? providers.map(p => `
      <div class="modal-row" style="align-items:flex-start;gap:10px;padding:9px 0">
        <div style="min-width:0;flex:1">
          <div style="display:flex;align-items:center;gap:6px;flex-wrap:wrap">
            <strong>${escapeHtml(p.name)}</strong>
            ${zoneTag(p.zone)}
            ${p.has_token
              ? '<span class="badge badge-success">PAT</span>'
              : '<span class="badge badge-warning">无令牌</span>'}
            ${gitAuthModeBadge(p.git_auth_mode)}
          </div>
          <div class="mono muted truncate" style="font-size:12px;margin-top:3px" title="${escapeHtml(p.base_url)}">
            ${escapeHtml(p.base_url)}${p.username ? ` · ${escapeHtml(p.username)}` : ''}${p.default_owner && p.default_owner !== p.username ? ` · ${escapeHtml(p.default_owner)}` : ''}
          </div>
        </div>
        <div style="display:flex;align-items:center;gap:5px;flex-shrink:0;flex-wrap:wrap">
          <button class="btn btn-xs p-test" data-pid="${escapeHtml(p.id)}">测试</button>
          ${p.type === 'androidgit' ? `<button class="btn btn-xs p-endpoint" data-pid="${escapeHtml(p.id)}">改IP</button>` : ''}
          <button class="btn btn-xs p-edit" data-pid="${escapeHtml(p.id)}">编辑</button>
          <button class="btn btn-xs btn-danger p-del" data-pid="${escapeHtml(p.id)}">删</button>
        </div>
      </div>`).join('')
    : '<div class="muted" style="padding:12px 0">暂无平台配置</div>';

  const hasSessionSSH = sshKeys.some(k => k.in_session);
  const sshListHtml = sshKeys.length
    ? sshKeys.map(k => `
      <div class="modal-row" style="gap:10px;padding:8px 0">
        <div style="min-width:0;flex:1">
          <div style="display:flex;align-items:center;gap:6px;flex-wrap:wrap">
            <span class="mono truncate" title="${escapeHtml(k.key_id)}">${escapeHtml(k.display_path || k.key_id)}</span>
            ${k.in_session ? '<span class="badge badge-success">会话</span>' : ''}
            ${k.in_vault ? '<span class="badge badge-primary">保险库</span>' : ''}
          </div>
          ${k.hosts?.length ? `<div class="mono muted truncate" style="font-size:11.5px;margin-top:2px">${escapeHtml(k.hosts.join(', '))}</div>` : ''}
        </div>
        <div class="row-btn-group">
          ${k.in_session && k.in_vault ? `<button class="btn btn-xs s-ssh-del" data-kid="${escapeHtml(k.key_id)}" data-scope="session">清会话</button>` : ''}
          <button class="btn btn-xs btn-danger s-ssh-del" data-kid="${escapeHtml(k.key_id)}" data-scope="all">删</button>
        </div>
      </div>`).join('')
    : '<div class="muted" style="padding:10px 0">暂无已记住的 SSH 口令</div>';

  body.innerHTML = `
    <div class="field-stack">
      <div class="subpanel">
        <div class="subpanel-head">
          <span>密钥保险库</span>
          ${vaultBadge}
        </div>
        <div style="padding:9px 11px;display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap">
          <div style="display:flex;gap:6px;flex-wrap:wrap">${vaultActions}</div>
          ${vault.initialized && vault.protected ? `
            <div style="display:inline-flex;align-items:center;gap:6px;font-size:12px">
              <span class="muted">超时(分)</span>
              <input id="vAutoLockInp" type="number" min="0" max="1440" class="field-input mono" style="width:64px;padding:3px 6px" value="${vault.auto_lock_minutes}" />
              <button id="vAutoLockSave" class="btn btn-xs">应用</button>
            </div>
          ` : ''}
        </div>
      </div>

      <div class="subpanel">
        <div class="subpanel-head">
          <span>平台与令牌 <span class="mono muted">${providers.length}</span></span>
          <div style="display:flex;gap:5px;flex-wrap:wrap">
            <button class="btn btn-xs p-add" data-ptype="github">+ GitHub</button>
            <button class="btn btn-xs p-add" data-ptype="gitee">+ Gitee</button>
            <button class="btn btn-xs p-add" data-ptype="gitea">+ Gitea</button>
            <button class="btn btn-xs p-add" data-ptype="androidgit">+ AndroidGit</button>
          </div>
        </div>
        <div style="padding:0 11px">${listHtml}</div>
      </div>

      <div class="subpanel">
        <div class="subpanel-head">
          <span>SSH 密钥口令 <span class="mono muted">${sshKeys.length}</span>${sshAgentAvail ? ' <span class="badge">ssh-agent</span>' : ''}</span>
          <div style="display:flex;gap:5px">
            ${hasSessionSSH ? '<button id="sSSHClearSess" class="btn btn-xs">清空会话</button>' : ''}
            <button id="sSSHAddBtn" class="btn btn-xs">+ 添加</button>
          </div>
        </div>
        <div style="padding:0 11px">${sshListHtml}</div>
      </div>
    </div>
  `;

  // Vault actions
  const initBtn = body.querySelector('#vInitBtn');
  if (initBtn) {
    initBtn.onclick = async () => {
      const res = await openVaultUnlockModal({ code: 'vault_uninitialized' });
      if (res.ok && actions.onVaultChanged) actions.onVaultChanged(res.status);
      await renderSettings(actions);
    };
  }
  const unlockBtn = body.querySelector('#vUnlockBtn');
  if (unlockBtn) {
    unlockBtn.onclick = async () => {
      const res = await openVaultUnlockModal({ code: 'vault_locked' });
      if (res.ok && actions.onVaultChanged) actions.onVaultChanged(res.status);
      await renderSettings(actions);
    };
  }
  const lockBtn = body.querySelector('#vLockBtn');
  if (lockBtn) {
    lockBtn.onclick = async () => {
      const st = await api.vaultLock();
      if (actions.onVaultChanged) actions.onVaultChanged(st);
      showToast('已锁定');
      await renderSettings(actions);
    };
  }
  const autoLockBtn = body.querySelector('#vAutoLockSave');
  if (autoLockBtn) {
    autoLockBtn.onclick = async () => {
      const mins = parseInt(body.querySelector('#vAutoLockInp').value, 10);
      if (Number.isNaN(mins) || mins < 0) {
        showToast('请输入有效分钟数');
        return;
      }
      try {
        const st = await api.vaultSetAutoLock(mins);
        if (actions.onVaultChanged) actions.onVaultChanged(st);
        showToast(mins === 0 ? '已设为不自动超时' : `已设为 ${mins} 分钟`);
        await renderSettings(actions);
      } catch (err) {
        showToast(err.message);
      }
    };
  }
  const chgPwBtn = body.querySelector('#vChgPwBtn');
  if (chgPwBtn) {
    chgPwBtn.onclick = () => openVaultPasswordDialog(actions);
  }
  const toggleProtBtn = body.querySelector('#vToggleProtBtn');
  if (toggleProtBtn) {
    toggleProtBtn.onclick = () => openVaultProtectionDialog(vault, actions);
  }

  // SSH key actions
  const addSSHBtn = body.querySelector('#sSSHAddBtn');
  if (addSSHBtn) {
    addSSHBtn.onclick = () => openAddSSHKeyDialog(sshAgentAvail, actions);
  }
  const clearSSHSessBtn = body.querySelector('#sSSHClearSess');
  if (clearSSHSessBtn) {
    clearSSHSessBtn.onclick = async () => {
      try {
        await api.clearSSHSession();
        showToast('已清空会话 SSH 缓存');
        await renderSettings(actions);
      } catch (err) {
        showToast(err.message);
      }
    };
  }
  body.querySelectorAll('.s-ssh-del').forEach(btn => {
    btn.onclick = async () => {
      const kid = btn.getAttribute('data-kid');
      const scope = btn.getAttribute('data-scope') || 'all';
      try {
        await api.deleteSSHKey(kid, scope);
        showToast(scope === 'session' ? '已清除会话缓存' : '已删除 SSH 口令');
        await renderSettings(actions);
      } catch (err) {
        showToast(err.message);
      }
    };
  });

  // Provider actions
  body.querySelectorAll('.p-add').forEach(btn => {
    btn.onclick = () => {
      const t = btn.getAttribute('data-ptype');
      editingProvider = { mode: 'new', data: defaultPreset(t) };
      renderSettings(actions);
    };
  });
  body.querySelectorAll('.p-edit').forEach(btn => {
    btn.onclick = () => {
      const pid = btn.getAttribute('data-pid');
      const found = providers.find(p => p.id === pid);
      if (!found) return;
      editingProvider = { mode: 'edit', data: { ...found } };
      renderSettings(actions);
    };
  });
  body.querySelectorAll('.p-test').forEach(btn => {
    btn.onclick = async () => {
      const pid = btn.getAttribute('data-pid');
      btn.disabled = true;
      btn.textContent = '...';
      try {
        const vr = await api.testProvider({ id: pid });
        showToast(vr.message || '连接成功');
        await renderSettings(actions);
      } catch (err) {
        if (isVaultRequiredError(err)) {
          const outcome = await openVaultUnlockModal({ code: err.code, resume: true });
          if (outcome.ok) {
            if (actions.onVaultChanged) actions.onVaultChanged(outcome.status);
            try {
              const vr2 = await api.testProvider({ id: pid });
              showToast(vr2.message || '连接成功');
            } catch (err2) {
              showToast(err2.message);
            }
          }
          await renderSettings(actions);
          return;
        }
        showToast(err.message);
        if (btn.isConnected) {
          btn.disabled = false;
          btn.textContent = '测试';
        }
      }
    };
  });
  body.querySelectorAll('.p-endpoint').forEach(btn => {
    btn.onclick = () => {
      const pid = btn.getAttribute('data-pid');
      const found = providers.find(p => p.id === pid);
      if (found) openAndroidEndpointDialog(found, actions);
    };
  });
  body.querySelectorAll('.p-del').forEach(btn => {
    btn.onclick = async () => {
      const pid = btn.getAttribute('data-pid');
      try {
        await api.deleteProvider(pid);
        showToast(`已删除 ${pid}`);
        await renderSettings(actions);
      } catch (err) {
        showToast(err.message);
      }
    };
  });
}

function renderProviderEditor(body, editState, guides, actions) {
  const d = editState.data;
  const isAndroid = d.type === 'androidgit';
  const isGitea = d.type === 'gitea';
  const giteaAuthMode = editState.giteaAuthMode || 'pat';
  const guide = d.token_guide || guides[d.type] || {};
  const createUrl = isGitea && d.base_url
    ? `${d.base_url.replace(/\/+$/, '').replace(/\/api\/v1$/i, '')}/user/settings/applications`
    : (guide.create_url || '');

  const tokenLinksHtml = !isAndroid && createUrl ? `
    <span class="field-label-links">
      <a href="${escapeHtml(createUrl)}" target="_blank" rel="noopener noreferrer">创建令牌 ↗</a>
      ${guide.fine_grained_url ? `<a href="${escapeHtml(guide.fine_grained_url)}" target="_blank" rel="noopener noreferrer">Fine-grained ↗</a>` : ''}
    </span>
  ` : '';

  body.innerHTML = `
    <div class="field-stack">
      <div style="display:flex;align-items:center;justify-content:space-between">
        <strong>${editState.mode === 'new' ? '新增平台' : '编辑平台'} · ${escapeHtml(d.type)}</strong>
        <button id="peBack" class="btn btn-xs">← 返回</button>
      </div>

      <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
        <label class="field-label">
          <span>ID</span>
          <input id="peId" class="field-input mono" value="${escapeHtml(d.id || '')}" ${editState.mode === 'edit' ? 'disabled' : ''} />
        </label>
        <label class="field-label">
          <span>名称</span>
          <input id="peName" class="field-input" value="${escapeHtml(d.name || '')}" />
        </label>
      </div>

      <label class="field-label">
        <span>服务地址</span>
        <input id="peUrl" class="field-input mono" value="${escapeHtml(d.base_url || '')}" placeholder="${isAndroid ? 'http://192.0.2.20:8080' : isGitea ? 'http://192.0.2.10/gitea' : 'https://github.com'}" />
      </label>

      ${isGitea ? `
        <div class="tab-strip" style="border-radius:7px;border:1px solid var(--border);background:var(--content)">
          <button class="tab-btn ${giteaAuthMode === 'pat' ? 'active' : ''}" data-gam="pat">Access Token</button>
          <button class="tab-btn ${giteaAuthMode === 'password' ? 'active' : ''}" data-gam="password">账号密码签发</button>
        </div>
      ` : ''}

      ${isGitea && giteaAuthMode === 'password' ? `
        <div class="field-stack" style="padding:10px 11px;border:1px solid var(--border);border-radius:7px">
          <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
            <label class="field-label">
              <span>用户名</span>
              <input id="peUser" class="field-input mono" value="${escapeHtml(d.username || '')}" autocomplete="username" />
            </label>
            <label class="field-label">
              <span>密码</span>
              <input id="peGiteaPwd" type="password" class="field-input mono" autocomplete="current-password" />
            </label>
          </div>
          <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
            <label class="field-label">
              <span>2FA OTP（可选）</span>
              <input id="peGiteaOtp" class="field-input mono" placeholder="6 位验证码" autocomplete="one-time-code" />
            </label>
            <label class="field-label">
              <span>令牌名（可选）</span>
              <input id="peGiteaTokName" class="field-input mono" placeholder="自动生成" />
            </label>
          </div>
          <label class="field-label">
            <span>默认归属空间</span>
            <input id="peOwner" class="field-input mono" value="${escapeHtml(d.default_owner || '')}" placeholder="留空默认个人账号" />
          </label>
        </div>
      ` : `
        <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
          <label class="field-label">
            <span>用户名</span>
            <input id="peUser" class="field-input mono" value="${escapeHtml(d.username || '')}" placeholder="${isAndroid ? 'admin' : '留空自动获取'}" />
          </label>
          <label class="field-label">
            <span>${isAndroid ? '默认 TargetOrg' : '默认归属空间'}</span>
            <input id="peOwner" class="field-input mono" value="${escapeHtml(d.default_owner || '')}" placeholder="${isAndroid ? 'software / algorithm' : '个人或组织'}" />
          </label>
        </div>

        <label class="field-label">
          <span class="field-label-head">
            <span>${isAndroid ? '密码 / Token' : '访问令牌 (PAT)'}${d.has_token ? ' · 已配置' : ''}</span>
            ${tokenLinksHtml}
          </span>
          <input id="peToken" type="password" class="field-input mono" placeholder="${d.has_token ? '留空保持不变' : escapeHtml(guide.scopes_hint || '粘贴令牌')}" autocomplete="new-password" />
        </label>
      `}

      <div style="display:grid;grid-template-columns:${isAndroid ? '1fr' : '1fr 1fr 1fr'};gap:10px">
        <label class="field-label">
          <span>默认 Remote</span>
          <input id="peRemote" class="field-input mono" value="${escapeHtml(d.default_remote_name || '')}" placeholder="origin" />
        </label>
        ${!isAndroid ? `
          <label class="field-label">
            <span>建仓协议</span>
            <select id="peProto" class="select">
              <option value="https" ${(d.protocol || 'https') === 'https' ? 'selected' : ''}>HTTPS</option>
              <option value="ssh" ${d.protocol === 'ssh' ? 'selected' : ''}>SSH</option>
            </select>
          </label>
          <label class="field-label">
            <span>Git 推拉方式</span>
            <select id="peGitAuthMode" class="select" title="SSH 与 PAT 并存时的默认选用策略">
              <option value="auto" ${(d.git_auth_mode || 'auto') === 'auto' ? 'selected' : ''}>跟随远端 URL</option>
              <option value="pat" ${d.git_auth_mode === 'pat' ? 'selected' : ''}>优先 PAT</option>
              <option value="ssh" ${d.git_auth_mode === 'ssh' ? 'selected' : ''}>优先 SSH</option>
            </select>
          </label>
        ` : ''}
      </div>

      <div style="display:flex;gap:14px;flex-wrap:wrap;padding:2px 0">
        ${!isAndroid ? `
          <label class="chk-row">
            <input id="pePrivate" type="checkbox" ${d.default_private !== false ? 'checked' : ''} />
            <span>默认私有</span>
          </label>
        ` : ''}
        ${isGitea ? `
          <label class="chk-row">
            <input id="peAutoOrg" type="checkbox" ${d.auto_create_org !== false ? 'checked' : ''} />
            <span>自动建私有组织</span>
          </label>
        ` : ''}
        ${(isGitea || isAndroid) ? `
          <label class="chk-row">
            <input id="peBypassProxy" type="checkbox" ${d.bypass_proxy !== false ? 'checked' : ''} />
            <span>绕过代理</span>
          </label>
          <label class="chk-row">
            <input id="peInsecureSsl" type="checkbox" ${d.allow_insecure_ssl ? 'checked' : ''} />
            <span>允许自签名证书</span>
          </label>
        ` : ''}
        <label class="chk-row">
          <input id="peSyncerMeta" type="checkbox" ${d.syncer_meta_enabled ? 'checked' : ''} />
          <span>默认写 syncer-meta</span>
        </label>
      </div>

      ${isAndroid ? `
        <label class="field-label">
          <span>syncer-meta 口令（可选）</span>
          <input id="peMetaKey" type="password" class="field-input mono" placeholder="${d.has_custom_meta_key ? '留空保持不变' : '留空使用默认'}" autocomplete="new-password" />
        </label>
      ` : ''}

      <div id="peStatus" class="muted" style="font-size:12px"></div>

      <div style="display:flex;justify-content:flex-end;gap:8px;padding-top:4px;flex-wrap:wrap">
        ${isGitea && giteaAuthMode === 'password'
          ? '<button id="peMintBtn" class="btn btn-primary">签发并保存</button>'
          : `
            <button id="peTestBtn" class="btn">测试</button>
            <button id="peSaveOfflineBtn" class="btn">仅保存</button>
            <button id="peSaveBtn" class="btn btn-primary">验证并保存</button>
          `}
      </div>
    </div>
  `;

  body.querySelector('#peBack').onclick = () => {
    editingProvider = null;
    renderSettings(actions);
  };

  body.querySelectorAll('[data-gam]').forEach(btn => {
    btn.onclick = () => {
      d.id = body.querySelector('#peId').value.trim();
      d.name = body.querySelector('#peName').value.trim();
      d.base_url = body.querySelector('#peUrl').value.trim();
      const uEl = body.querySelector('#peUser');
      if (uEl) d.username = uEl.value.trim();
      const oEl = body.querySelector('#peOwner');
      if (oEl) d.default_owner = oEl.value.trim();
      const bpEl = body.querySelector('#peBypassProxy');
      if (bpEl) d.bypass_proxy = bpEl.checked;
      const sslEl = body.querySelector('#peInsecureSsl');
      if (sslEl) d.allow_insecure_ssl = sslEl.checked;
      const gamEl = body.querySelector('#peGitAuthMode');
      if (gamEl) d.git_auth_mode = gamEl.value;
      editState.giteaAuthMode = btn.getAttribute('data-gam');
      renderSettings(actions);
    };
  });

  const collectPayload = (autoVerify) => {
    const tokEl = body.querySelector('#peToken');
    const p = {
      id: body.querySelector('#peId').value.trim(),
      name: body.querySelector('#peName').value.trim(),
      type: d.type,
      base_url: body.querySelector('#peUrl').value.trim(),
      username: body.querySelector('#peUser') ? body.querySelector('#peUser').value.trim() : '',
      default_owner: body.querySelector('#peOwner') ? body.querySelector('#peOwner').value.trim() : '',
      default_remote_name: body.querySelector('#peRemote').value.trim(),
      protocol: body.querySelector('#peProto') ? body.querySelector('#peProto').value : 'https',
      git_auth_mode: body.querySelector('#peGitAuthMode') ? body.querySelector('#peGitAuthMode').value : 'auto',
      token: tokEl ? tokEl.value.trim() : '',
      syncer_meta_enabled: body.querySelector('#peSyncerMeta').checked,
      auto_verify: autoVerify,
    };
    const privEl = body.querySelector('#pePrivate');
    if (privEl) p.default_private = privEl.checked;
    const orgEl = body.querySelector('#peAutoOrg');
    if (orgEl) p.auto_create_org = orgEl.checked;
    const bpEl = body.querySelector('#peBypassProxy');
    if (bpEl) p.bypass_proxy = bpEl.checked;
    const sslEl = body.querySelector('#peInsecureSsl');
    if (sslEl) p.allow_insecure_ssl = sslEl.checked;
    const mkEl = body.querySelector('#peMetaKey');
    if (mkEl && mkEl.value.trim()) p.meta_key = mkEl.value.trim();
    return p;
  };

  const statusEl = body.querySelector('#peStatus');

  const mintBtn = body.querySelector('#peMintBtn');
  if (mintBtn) {
    mintBtn.onclick = async () => {
      const basePayload = collectPayload(false);
      const pwd = body.querySelector('#peGiteaPwd').value;
      const otp = body.querySelector('#peGiteaOtp').value.trim();
      const tokenName = body.querySelector('#peGiteaTokName').value.trim();
      if (!basePayload.base_url || !basePayload.username || !pwd) {
        statusEl.textContent = '请填写地址、用户名与密码';
        return;
      }
      const mintPayload = {
        id: basePayload.id,
        name: basePayload.name,
        base_url: basePayload.base_url,
        username: basePayload.username,
        password: pwd,
        otp,
        token_name: tokenName,
        default_owner: basePayload.default_owner,
        default_remote_name: basePayload.default_remote_name,
        protocol: basePayload.protocol,
        git_auth_mode: basePayload.git_auth_mode,
        default_private: basePayload.default_private,
        auto_create_org: basePayload.auto_create_org,
        syncer_meta_enabled: basePayload.syncer_meta_enabled,
        bypass_proxy: basePayload.bypass_proxy,
        allow_insecure_ssl: basePayload.allow_insecure_ssl,
      };
      mintBtn.disabled = true;
      statusEl.textContent = '签发中...';
      try {
        const res = await api.mintGiteaToken(mintPayload);
        showToast(res.minted?.message || `已保存 ${res.provider.name}`);
        editingProvider = null;
        await renderSettings(actions);
      } catch (err) {
        if (isVaultRequiredError(err)) {
          const outcome = await openVaultUnlockModal({ code: err.code, resume: true });
          if (outcome.ok) {
            if (actions.onVaultChanged) actions.onVaultChanged(outcome.status);
            try {
              const res2 = await api.mintGiteaToken(mintPayload);
              showToast(res2.minted?.message || `已保存 ${res2.provider.name}`);
              editingProvider = null;
            } catch (err2) {
              showToast(err2.message);
            }
          }
          await renderSettings(actions);
          return;
        }
        statusEl.textContent = err.message;
        showToast(err.message);
        if (err.code === 'gitea_otp_required') {
          const otpEl = body.querySelector('#peGiteaOtp');
          if (otpEl) otpEl.focus();
        }
        if (mintBtn.isConnected) mintBtn.disabled = false;
      }
    };
    return;
  }

  body.querySelector('#peTestBtn').onclick = async () => {
    const payload = collectPayload(false);
    statusEl.textContent = '测试中...';
    try {
      const vr = await api.testProvider({ draft: true, ...payload });
      statusEl.textContent = vr.message || '连接成功';
      if (vr.username && !body.querySelector('#peUser').value.trim()) {
        body.querySelector('#peUser').value = vr.username;
      }
    } catch (err) {
      if (isVaultRequiredError(err)) {
        const outcome = await openVaultUnlockModal({ code: err.code, resume: true });
        if (outcome.ok) {
          if (actions.onVaultChanged) actions.onVaultChanged(outcome.status);
          editingProvider.data = { ...editingProvider.data, ...payload };
          try {
            const vr2 = await api.testProvider({ draft: true, ...payload });
            showToast(vr2.message || '连接成功');
            if (vr2.username && !editingProvider.data.username) {
              editingProvider.data.username = vr2.username;
            }
          } catch (err2) {
            showToast(err2.message);
          }
        }
        await renderSettings(actions);
        return;
      }
      statusEl.textContent = err.message;
    }
  };

  const doSave = async (autoVerify) => {
    const payload = collectPayload(autoVerify);
    statusEl.textContent = autoVerify ? '校验并保存中...' : '保存中...';
    try {
      const res = await api.saveProvider(payload);
      showToast(res.verify?.message || `已保存 ${res.provider.name}`);
      editingProvider = null;
      await renderSettings(actions);
    } catch (err) {
      if (isVaultRequiredError(err)) {
        const outcome = await openVaultUnlockModal({ code: err.code, resume: true });
        if (outcome.ok) {
          if (actions.onVaultChanged) actions.onVaultChanged(outcome.status);
          try {
            const res2 = await api.saveProvider(payload);
            showToast(res2.verify?.message || `已保存 ${res2.provider.name}`);
            editingProvider = null;
          } catch (err2) {
            showToast(err2.message);
          }
        }
        await renderSettings(actions);
        return;
      }
      statusEl.textContent = err.message;
      showToast(err.message);
    }
  };

  body.querySelector('#peSaveBtn').onclick = () => doSave(true);
  body.querySelector('#peSaveOfflineBtn').onclick = () => doSave(false);
}

function openAddSSHKeyDialog(agentAvail, actions) {
  openModal(`
    <div class="modal-head"><span>添加 SSH 密钥口令</span><button id="skX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <label class="field-label">私钥路径<input id="skPath" class="field-input mono" placeholder="~/.ssh/id_ed25519" /></label>
      <label class="field-label">关联域名（可选）<input id="skHost" class="field-input mono" placeholder="github.com" /></label>
      <label class="field-label">私钥口令<input id="skPass" type="password" class="field-input mono" autocomplete="off" /></label>
      <label class="field-label">记住方式
        <select id="skPersist" class="select">
          <option value="session">本次会话</option>
          <option value="vault">存入保险库</option>
        </select>
      </label>
      ${agentAvail ? '<label class="chk-row"><input id="skAgent" type="checkbox" checked /><span>同步加载到 ssh-agent</span></label>' : ''}
    </div>
    <div class="modal-foot">
      <button id="skCancel" class="btn">取消</button>
      <button id="skOk" class="btn btn-primary">保存</button>
    </div>
  `);
  const back = () => renderSettings(actions);
  document.getElementById('skX').onclick = back;
  document.getElementById('skCancel').onclick = back;
  document.getElementById('skOk').onclick = async () => {
    const key_id = document.getElementById('skPath').value.trim();
    const host = document.getElementById('skHost').value.trim();
    const passphrase = document.getElementById('skPass').value;
    const persist = document.getElementById('skPersist').value;
    const add_to_agent = !!document.getElementById('skAgent')?.checked;
    if (!key_id && !host) { showToast('请填写私钥路径或域名'); return; }
    if (!passphrase) { showToast('请输入口令'); return; }
    const payload = { key_id, host, passphrase, persist, add_to_agent };
    try {
      const res = await api.saveSSHKey(payload);
      showToast(res.agent_added ? '已保存并加载到 ssh-agent' : '已保存');
      await renderSettings(actions);
    } catch (err) {
      if (isVaultRequiredError(err)) {
        const outcome = await openVaultUnlockModal({ code: err.code, resume: true });
        if (outcome.ok) {
          if (actions.onVaultChanged) actions.onVaultChanged(outcome.status);
          try {
            const res2 = await api.saveSSHKey(payload);
            showToast(res2.agent_added ? '已保存并加载到 ssh-agent' : '已保存');
          } catch (err2) {
            showToast(err2.message);
          }
        }
        await renderSettings(actions);
        return;
      }
      showToast(err.message);
    }
  };
  document.getElementById('skPath').focus();
}

function openVaultPasswordDialog(actions) {
  openModal(`
    <div class="modal-head"><span>修改主密码</span><button id="vpX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <label class="field-label">当前主密码<input id="vpOld" type="password" class="field-input mono" autocomplete="current-password" /></label>
      <label class="field-label">新主密码<input id="vpNew1" type="password" class="field-input mono" placeholder="至少 4 位" autocomplete="new-password" /></label>
      <label class="field-label">确认新密码<input id="vpNew2" type="password" class="field-input mono" autocomplete="new-password" /></label>
    </div>
    <div class="modal-foot">
      <button id="vpCancel" class="btn">取消</button>
      <button id="vpOk" class="btn btn-primary">确认</button>
    </div>
  `);
  const back = () => renderSettings(actions);
  document.getElementById('vpX').onclick = back;
  document.getElementById('vpCancel').onclick = back;
  document.getElementById('vpOk').onclick = async () => {
    const oldPw = document.getElementById('vpOld').value;
    const n1 = document.getElementById('vpNew1').value;
    const n2 = document.getElementById('vpNew2').value;
    if (n1.length < 4) { showToast('新主密码至少 4 位'); return; }
    if (n1 !== n2) { showToast('两次输入的密码不一致'); return; }
    try {
      const st = await api.vaultChangePassword(oldPw, n1);
      if (actions.onVaultChanged) actions.onVaultChanged(st);
      showToast('主密码已更新');
      await renderSettings(actions);
    } catch (err) {
      showToast(err.message);
    }
  };
  document.getElementById('vpOld').focus();
}

function openVaultProtectionDialog(vault, actions) {
  const turningOff = !!vault.protected;
  openModal(`
    <div class="modal-head">
      <span>${turningOff ? '关闭主密码保护' : '开启主密码保护'}</span>
      <button id="vptX" class="mini-btn">✕</button>
    </div>
    <div class="modal-body field-stack">
      ${turningOff
        ? `<div class="muted" style="font-size:12px">关闭后将使用本机密钥自动解锁。</div>
           <label class="field-label">当前主密码<input id="vptPw" type="password" class="field-input mono" autocomplete="current-password" /></label>`
        : `<label class="field-label">主密码<input id="vptPw" type="password" class="field-input mono" placeholder="至少 4 位" autocomplete="new-password" /></label>
           <label class="field-label">确认主密码<input id="vptPw2" type="password" class="field-input mono" autocomplete="new-password" /></label>`}
    </div>
    <div class="modal-foot">
      <button id="vptCancel" class="btn">取消</button>
      <button id="vptOk" class="btn btn-primary">确认</button>
    </div>
  `);
  const back = () => renderSettings(actions);
  document.getElementById('vptX').onclick = back;
  document.getElementById('vptCancel').onclick = back;
  document.getElementById('vptOk').onclick = async () => {
    const pw = document.getElementById('vptPw').value;
    if (!turningOff) {
      const pw2 = document.getElementById('vptPw2').value;
      if (pw.length < 4) { showToast('主密码至少 4 位'); return; }
      if (pw !== pw2) { showToast('两次输入的密码不一致'); return; }
    } else if (!pw) {
      showToast('请输入当前主密码');
      return;
    }
    try {
      const st = await api.vaultSetProtection({
        protected: !turningOff,
        password: pw,
        auto_lock_minutes: vault.auto_lock_minutes || 15,
      });
      if (actions.onVaultChanged) actions.onVaultChanged(st);
      showToast(turningOff ? '已切换为免密模式' : '已开启主密码保护');
      await renderSettings(actions);
    } catch (err) {
      showToast(err.message);
    }
  };
  document.getElementById('vptPw').focus();
}

function openAndroidEndpointDialog(prof, actions) {
  openModal(`
    <div class="modal-head"><span>更新 AndroidGit 地址</span><button id="aeX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <label class="field-label">服务地址<input id="aeUrl" class="field-input mono" value="${escapeHtml(prof.base_url || '')}" placeholder="http://192.168.x.x:8080" /></label>
      <label class="chk-row">
        <input id="aeSync" type="checkbox" checked />
        <span>同步更新已有仓库的 Remote URL</span>
      </label>
    </div>
    <div class="modal-foot">
      <button id="aeCancel" class="btn">取消</button>
      <button id="aeOk" class="btn btn-primary">更新</button>
    </div>
  `);
  const back = () => renderSettings(actions);
  document.getElementById('aeX').onclick = back;
  document.getElementById('aeCancel').onclick = back;
  document.getElementById('aeOk').onclick = async () => {
    const u = document.getElementById('aeUrl').value.trim();
    const sync = document.getElementById('aeSync').checked;
    if (!u) { showToast('地址不能为空'); return; }
    try {
      const res = await api.updateAndroidEndpoint(prof.id, u, sync);
      showToast(`已更新为 ${res.provider.base_url}` + (res.updated_repos ? `（同步 ${res.updated_repos} 仓）` : ''));
      await actions.reload();
      await renderSettings(actions);
    } catch (err) {
      showToast(err.message);
    }
  };
  document.getElementById('aeUrl').focus();
}
