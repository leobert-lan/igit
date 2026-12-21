import { api } from '../api.js';
import { escapeHtml, openModal, closeModal, showToast } from '../components/ui.js';

let activeTab = 'roots';
let discovered = null;

export async function openSettingsModal(actions, initialTab) {
  if (initialTab) activeTab = initialTab;
  discovered = null;
  await renderSettings(actions);
}

async function renderSettings(actions) {
  let cfg;
  try {
    cfg = await api.getConfig();
  } catch (err) {
    showToast(err.message);
    return;
  }

  const tabs = [
    { id: 'roots', label: `根目录 ${cfg.roots.length}` },
    { id: 'excludes', label: `排除 ${cfg.exclude_names.length + cfg.exclude_paths.length}` },
    { id: 'params', label: '参数' },
  ];

  openModal(`
    <div class="modal-head">
      <span>扫描配置</span>
      <button id="sClose" class="mini-btn">✕</button>
    </div>
    <div class="tab-strip" style="background:var(--content)">
      ${tabs.map(t => `<button class="tab-btn ${activeTab === t.id ? 'active' : ''}" data-stab="${t.id}">${escapeHtml(t.label)}</button>`).join('')}
    </div>
    <div id="sBody" class="modal-body" style="max-height:68vh"></div>
  `);

  document.getElementById('modalCard').classList.add('modal-card-lg');
  const closeAndReset = () => {
    document.getElementById('modalCard').classList.remove('modal-card-lg');
    closeModal();
  };
  document.getElementById('sClose').onclick = closeAndReset;

  document.querySelectorAll('[data-stab]').forEach(btn => {
    btn.onclick = () => {
      activeTab = btn.getAttribute('data-stab');
      renderSettings(actions);
    };
  });

  const body = document.getElementById('sBody');
  if (activeTab === 'roots') renderRootsTab(body, cfg, actions, closeAndReset);
  else if (activeTab === 'excludes') renderExcludesTab(body, cfg, actions);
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
