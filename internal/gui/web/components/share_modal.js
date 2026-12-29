import { api } from '../api.js';
import { escapeHtml, openModal, closeModal, showToast } from './ui.js';
import { isVaultRequiredError, openVaultUnlockModal } from './vault_modal.js';

function zoneBadgeHtml(zone) {
  if (zone === 'public_cloud') return '<span class="badge badge-warning">公网</span>';
  if (zone === 'relay') return '<span class="badge badge-primary">摆渡</span>';
  return '<span class="badge badge-success">私有</span>';
}

/**
 * 单仓一键分享弹窗：支持 GitHub / Gitee / Gitea / AndroidGit。
 */
export async function openShareModal(repo, opts = {}) {
  const { onShared, onOpenSettings } = opts;

  let provData;
  try {
    provData = await api.listProviders();
  } catch (err) {
    showToast(err.message);
    return;
  }

  const providers = provData.providers || [];
  if (!providers.length) {
    openModal(`
      <div class="modal-head">
        <span>分享 · ${escapeHtml(repo.name)}</span>
        <button id="shClose" class="mini-btn">✕</button>
      </div>
      <div class="modal-body">
        <div class="muted">尚未配置发布目标。</div>
      </div>
      <div class="modal-foot">
        <button id="shCancel" class="btn">关闭</button>
        <button id="shGoCfg" class="btn btn-primary">去配置</button>
      </div>
    `);
    document.getElementById('shClose').onclick = closeModal;
    document.getElementById('shCancel').onclick = closeModal;
    document.getElementById('shGoCfg').onclick = () => {
      closeModal();
      if (onOpenSettings) onOpenSettings();
    };
    return;
  }

  let activeProfileId = providers[0].id;
  let plan = null;
  let loadingPlan = false;
  let submitting = false;
  let planError = '';
  let shareResult = null;
  let draft = {};

  const resetDraftFromPlan = (p) => {
    draft = {
      owner: p.suggested_owner || '',
      repo_name: p.suggested_name || repo.name,
      description: p.suggested_description || '',
      private: p.suggested_private !== false,
      protocol: p.suggested_protocol || 'https',
      remote_name: p.suggested_remote_name || 'origin',
      overwrite_local_remote: false,
      on_remote_repo_exists: 'abort',
      push_mode: p.has_commits ? 'current' : 'none',
      push_tags: false,
      allow_public_confirmed: false,
      namespace: p.suggested_namespace || '',
      group: p.suggested_group || '',
      target_org: p.suggested_target_org || p.suggested_owner || '',
      display_name: p.suggested_display_name || repo.name,
      include_syncer_meta: !!p.suggested_syncer_meta,
    };
  };

  const loadPlan = async (profileId) => {
    activeProfileId = profileId;
    loadingPlan = true;
    planError = '';
    shareResult = null;
    render();
    try {
      plan = await api.sharePrepare(repo.id, profileId);
      resetDraftFromPlan(plan);
    } catch (err) {
      plan = null;
      planError = err.message || '预检失败';
    } finally {
      loadingPlan = false;
      render();
    }
  };

  const closeAndReset = () => {
    if (submitting) return;
    document.getElementById('modalCard').classList.remove('modal-card-lg');
    closeModal();
  };

  const render = () => {
    const profileTabs = providers.map(p => `
      <button class="tab-btn ${p.id === activeProfileId ? 'active' : ''}" data-spid="${escapeHtml(p.id)}" ${submitting ? 'disabled' : ''}>
        ${escapeHtml(p.name)}
      </button>
    `).join('');

    let bodyHtml = '';
    if (shareResult) {
      const r = shareResult;
      bodyHtml = `
        <div class="field-stack">
          <div class="info-box">已分享至 <strong>${escapeHtml(r.profile_name)}</strong></div>
          <div class="subpanel" style="padding:10px 12px;display:flex;flex-direction:column;gap:6px;font-size:12.5px">
            <div><span class="muted">Remote：</span><span class="mono">${escapeHtml(r.remote_name)} → ${escapeHtml(r.remote_url)}</span></div>
            ${r.remote_path ? `<div><span class="muted">路径：</span><span class="mono">${escapeHtml(r.remote_path)}</span></div>` : ''}
            ${r.web_url && /^https?:\/\//i.test(r.web_url) ? `<div><span class="muted">页面：</span><a href="${escapeHtml(r.web_url)}" target="_blank" rel="noopener noreferrer" class="mono">${escapeHtml(r.web_url)}</a></div>` : ''}
            <div><span class="muted">状态：</span>${r.pushed ? '<span class="badge badge-success">已推送</span>' : '<span class="badge">仅建仓</span>'}${r.syncer_meta_pushed ? ` <span class="badge badge-primary mono">syncer-meta ${(escapeHtml((r.syncer_meta_commit || '').slice(0, 8)))}</span>` : ''}</div>
          </div>
          ${(r.warnings || []).map(w => `<div class="warn-box">${escapeHtml(w)}</div>`).join('')}
        </div>
      `;
    } else if (loadingPlan) {
      bodyHtml = '<div class="muted" style="padding:24px 0;text-align:center">预检中...</div>';
    } else if (planError) {
      bodyHtml = `<div class="warn-box">${escapeHtml(planError)}</div>`;
    } else if (plan) {
      const isAndroid = plan.profile.type === 'androidgit';
      const localCollision = (plan.existing_remotes || []).find(rd => rd.name.toLowerCase() === (draft.remote_name || '').trim().toLowerCase());
      const owners = plan.owners || [];

      bodyHtml = `
        <div class="field-stack">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap">
            <div style="display:flex;align-items:center;gap:6px;min-width:0">
              ${zoneBadgeHtml(plan.profile.zone)}
              <strong>${escapeHtml(plan.profile.name)}</strong>
              <span class="mono muted truncate" style="font-size:12px">${escapeHtml(plan.profile.base_url)}</span>
            </div>
            <button id="shManageCfg" class="text-btn">管理平台</button>
          </div>

          ${plan.vault_locked ? `
            <div class="warn-box" style="display:flex;align-items:center;justify-content:space-between;gap:8px">
              <span>保险库已锁定</span>
              <button id="shUnlockBtn" class="btn btn-xs btn-primary">解锁</button>
            </div>
          ` : ''}

          ${!plan.has_commits ? '<div class="warn-box">暂无提交，仅建仓并绑定远端</div>' : ''}

          ${plan.public_zone_warning ? `
            <div class="warn-box field-stack" style="gap:6px">
              <div>${escapeHtml(plan.public_zone_warning)}</div>
              <label class="chk-row" style="color:inherit">
                <input type="checkbox" id="shAllowPublic" ${draft.allow_public_confirmed ? 'checked' : ''} />
                <span>确认发布到公网</span>
              </label>
            </div>
          ` : ''}

          ${plan.remote_check?.exists ? `
            <div class="warn-box field-stack" style="gap:6px">
              <div>${escapeHtml(plan.remote_check.message || '远端已存在同名仓库')}</div>
              <label class="chk-row" style="color:inherit">
                <input type="checkbox" id="shAttachExisting" ${draft.on_remote_repo_exists === 'attach' ? 'checked' : ''} />
                <span>直接关联已有远端仓库</span>
              </label>
            </div>
          ` : ''}

          <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
            <label class="field-label">
              <span>${isAndroid ? '目标组织 (TargetOrg)' : '归属空间'}</span>
              <div style="display:flex;gap:6px">
                <input id="shOwner" class="field-input mono" style="flex:1" value="${escapeHtml(isAndroid ? draft.target_org : draft.owner)}" placeholder="${isAndroid ? 'software / algorithm' : '账号或组织'}" list="shOwnerList" />
                <datalist id="shOwnerList">
                  ${owners.map(o => `<option value="${escapeHtml(o.name)}">${escapeHtml(o.label)}</option>`).join('')}
                </datalist>
              </div>
            </label>
            <label class="field-label">
              <span>仓库名</span>
              <input id="shRepoName" class="field-input mono" value="${escapeHtml(draft.repo_name)}" />
            </label>
          </div>

          <label class="field-label">
            <span>描述</span>
            <input id="shDesc" class="field-input" value="${escapeHtml(draft.description)}" placeholder="可选" />
          </label>

          ${isAndroid ? `
            <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
              <label class="field-label">
                <span>业务分组 (Group)</span>
                <input id="shGroup" class="field-input mono" value="${escapeHtml(draft.group)}" placeholder="software / algorithm / firmware" />
              </label>
              <label class="field-label">
                <span>命名空间 (Namespace)</span>
                <input id="shNamespace" class="field-input mono" value="${escapeHtml(draft.namespace)}" placeholder="可选，如 team/sub" />
              </label>
            </div>
            <label class="chk-row">
              <input type="checkbox" id="shSyncerMeta" ${draft.include_syncer_meta ? 'checked' : ''} />
              <span>写入 <span class="mono">syncer-meta</span> 分支</span>
            </label>
          ` : `
            <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
              <label class="field-label">
                <span>可见性</span>
                <select id="shVisibility" class="select">
                  <option value="private" ${draft.private ? 'selected' : ''}>私有</option>
                  <option value="public" ${!draft.private ? 'selected' : ''}>公开</option>
                </select>
              </label>
              <label class="field-label">
                <span>远端协议</span>
                <select id="shProtocol" class="select">
                  <option value="https" ${draft.protocol === 'https' ? 'selected' : ''}>HTTPS</option>
                  <option value="ssh" ${draft.protocol === 'ssh' ? 'selected' : ''}>SSH</option>
                </select>
              </label>
            </div>
            <label class="chk-row">
              <input type="checkbox" id="shSyncerMeta" ${draft.include_syncer_meta ? 'checked' : ''} />
              <span>写入 <span class="mono">syncer-meta</span> 分支</span>
            </label>
          `}

          <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px">
            <label class="field-label">
              <span>本地 Remote</span>
              <input id="shRemoteName" class="field-input mono" value="${escapeHtml(draft.remote_name)}" />
            </label>
            <label class="field-label">
              <span>推送</span>
              <select id="shPushMode" class="select" ${!plan.has_commits ? 'disabled' : ''}>
                <option value="current" ${draft.push_mode === 'current' ? 'selected' : ''}>当前分支 (${escapeHtml(plan.current_branch || 'HEAD')})</option>
                <option value="all" ${draft.push_mode === 'all' ? 'selected' : ''}>全部分支 (${(plan.local_branches || []).length})</option>
                <option value="none" ${draft.push_mode === 'none' ? 'selected' : ''}>仅建仓</option>
              </select>
            </label>
          </div>

          ${localCollision ? `
            <label class="chk-row" style="color:var(--warning)">
              <input type="checkbox" id="shOverwriteRemote" ${draft.overwrite_local_remote ? 'checked' : ''} />
              <span>覆盖已有远端 <strong class="mono">${escapeHtml(localCollision.name)}</strong></span>
            </label>
          ` : ''}

          ${plan.has_commits && draft.push_mode !== 'none' ? `
            <label class="chk-row">
              <input type="checkbox" id="shPushTags" ${draft.push_tags ? 'checked' : ''} />
              <span>推送标签 (--tags)</span>
            </label>
          ` : ''}
        </div>
      `;
    }

    openModal(`
      <div class="modal-head">
        <span>分享 · ${escapeHtml(repo.name)}</span>
        <button id="shClose" class="mini-btn" ${submitting ? 'disabled' : ''}>✕</button>
      </div>
      <div class="tab-strip" style="background:var(--content)">${profileTabs}</div>
      <div class="modal-body" style="max-height:66vh">${bodyHtml}</div>
      <div class="modal-foot">
        ${shareResult
          ? '<button id="shDone" class="btn btn-primary">完成</button>'
          : `
            <button id="shCancel" class="btn" ${submitting ? 'disabled' : ''}>取消</button>
            <button id="shExec" class="btn btn-primary" ${submitting || loadingPlan || !plan ? 'disabled' : ''}>${submitting ? '分享中...' : `分享到 ${escapeHtml(plan?.profile?.name || '')}`}</button>
          `}
      </div>
    `, { onClose: closeAndReset });

    document.getElementById('modalCard').classList.add('modal-card-lg');
    document.getElementById('shClose').onclick = closeAndReset;
    const cancelBtn = document.getElementById('shCancel');
    if (cancelBtn) cancelBtn.onclick = closeAndReset;
    const doneBtn = document.getElementById('shDone');
    if (doneBtn) doneBtn.onclick = closeAndReset;

    document.querySelectorAll('[data-spid]').forEach(btn => {
      btn.onclick = () => {
        const pid = btn.getAttribute('data-spid');
        if (pid !== activeProfileId) loadPlan(pid);
      };
    });

    const manageBtn = document.getElementById('shManageCfg');
    if (manageBtn) {
      manageBtn.onclick = () => {
        closeAndReset();
        if (onOpenSettings) onOpenSettings();
      };
    }

    const unlockBtn = document.getElementById('shUnlockBtn');
    if (unlockBtn) {
      unlockBtn.onclick = async () => {
        const code = plan.vault_initialized ? 'vault_locked' : 'vault_uninitialized';
        const outcome = await openVaultUnlockModal({ code });
        if (outcome.ok) await loadPlan(activeProfileId);
        else render();
      };
    }

    const bindVal = (id, key, transform = (v) => v) => {
      const el = document.getElementById(id);
      if (el) el.oninput = () => { draft[key] = transform(el.value); };
    };
    const isAndroid = plan?.profile?.type === 'androidgit';
    if (isAndroid) {
      bindVal('shOwner', 'target_org', (v) => { draft.owner = v.trim(); return v.trim(); });
      bindVal('shGroup', 'group', (v) => v.trim());
      bindVal('shNamespace', 'namespace', (v) => v.trim());
    } else {
      bindVal('shOwner', 'owner', (v) => v.trim());
    }
    bindVal('shRepoName', 'repo_name', (v) => { draft.display_name = v.trim(); return v.trim(); });
    bindVal('shDesc', 'description');

    const remoteEl = document.getElementById('shRemoteName');
    if (remoteEl) {
      remoteEl.onchange = () => { draft.remote_name = remoteEl.value.trim(); render(); };
      remoteEl.oninput = () => { draft.remote_name = remoteEl.value.trim(); };
    }
    const visEl = document.getElementById('shVisibility');
    if (visEl) visEl.onchange = () => { draft.private = visEl.value !== 'public'; };
    const protoEl = document.getElementById('shProtocol');
    if (protoEl) protoEl.onchange = () => { draft.protocol = protoEl.value; };
    const pmEl = document.getElementById('shPushMode');
    if (pmEl) pmEl.onchange = () => { draft.push_mode = pmEl.value; render(); };

    const bindChk = (id, key, rerender = false) => {
      const el = document.getElementById(id);
      if (el) el.onchange = () => { draft[key] = el.checked; if (rerender) render(); };
    };
    bindChk('shSyncerMeta', 'include_syncer_meta');
    bindChk('shPushTags', 'push_tags');
    bindChk('shAllowPublic', 'allow_public_confirmed');
    bindChk('shOverwriteRemote', 'overwrite_local_remote');
    const attachEl = document.getElementById('shAttachExisting');
    if (attachEl) attachEl.onchange = () => { draft.on_remote_repo_exists = attachEl.checked ? 'attach' : 'abort'; };

    const execBtn = document.getElementById('shExec');
    if (execBtn) {
      execBtn.onclick = async () => {
        if (submitting || !plan) return;
        if (plan.public_zone_warning && !draft.allow_public_confirmed) {
          showToast('请先勾选确认发布到公网');
          return;
        }
        submitting = true;
        render();

        const payload = {
          repo_id: repo.id,
          profile_id: plan.profile.id,
          owner: isAndroid ? draft.target_org : draft.owner,
          repo_name: draft.repo_name,
          description: draft.description,
          private: draft.private,
          remote_name: draft.remote_name,
          protocol: draft.protocol,
          on_remote_repo_exists: draft.on_remote_repo_exists,
          overwrite_local_remote: draft.overwrite_local_remote,
          push_mode: draft.push_mode,
          push_tags: draft.push_tags,
          allow_public_confirmed: draft.allow_public_confirmed,
          namespace: draft.namespace,
          group: draft.group,
          target_org: draft.target_org,
          display_name: draft.display_name || draft.repo_name,
          include_syncer_meta: draft.include_syncer_meta,
        };

        const runExec = async () => {
          try {
            const res = await api.shareExecute(payload);
            submitting = false;
            shareResult = res;
            showToast(`已分享到 ${res.profile_name}`);
            if (onShared) await onShared(res);
            render();
          } catch (err) {
            if (isVaultRequiredError(err)) {
              submitting = false;
              const outcome = await openVaultUnlockModal({ code: err.code, message: err.message, resume: true });
              if (outcome.ok) {
                submitting = true;
                render();
                await runExec();
              } else {
                render();
              }
              return;
            }
            submitting = false;
            showToast(err.message);
            render();
          }
        };
        await runExec();
      };
    }
  };

  await loadPlan(activeProfileId);
}
