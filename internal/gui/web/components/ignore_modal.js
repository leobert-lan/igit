import { api } from '../api.js';
import { escapeHtml, showToast, openModal, closeModal } from './ui.js';

function buildIgnoreCandidates(relPath, isDir) {
  const clean = String(relPath || '').replace(/\\/g, '/').replace(/^\/+/, '');
  const list = [];
  const push = (pattern, label) => {
    if (pattern && !list.some(x => x.pattern === pattern)) {
      list.push({ pattern, label });
    }
  };

  if (isDir || clean.endsWith('/')) {
    const dirPat = clean.replace(/\/+$/, '') + '/';
    push(dirPat, '忽略目录');
  } else {
    push(clean, '精确路径');
  }

  const slashIdx = clean.lastIndexOf('/');
  if (slashIdx > 0) {
    const dir = clean.slice(0, slashIdx) + '/';
    push(dir, '所在目录');
  }

  const base = slashIdx >= 0 ? clean.slice(slashIdx + 1) : clean;
  const dotIdx = base.lastIndexOf('.');
  if (dotIdx > 0 && dotIdx < base.length - 1 && !base.endsWith('/')) {
    const ext = base.slice(dotIdx);
    push(`*${ext}`, `所有 ${ext}`);
  }
  return list;
}

/**
 * 针对单个改动文件打开快捷忽略弹窗：支持精确路径/目录/扩展名、.gitignore 与 info/exclude、以及已跟踪文件解除跟踪。
 */
export function openQuickIgnoreModal(repoId, item, ctx) {
  const isTracked = item.section !== 'untracked';
  const cands = buildIgnoreCandidates(item.path, item.is_dir);

  openModal(`
    <div class="modal-head"><span>添加忽略规则</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div class="mono muted truncate" title="${escapeHtml(item.path)}">${escapeHtml(item.path)}</div>

      <div class="field-label">
        <span>匹配规则</span>
        <div class="ign-cand-list">
          ${cands.map((c, i) => `
            <label class="ign-cand-row">
              <input type="radio" name="ignPat" value="${escapeHtml(c.pattern)}" ${i === 0 ? 'checked' : ''} />
              <span class="mono" style="flex:1">${escapeHtml(c.pattern)}</span>
              <span class="badge">${escapeHtml(c.label)}</span>
            </label>
          `).join('')}
        </div>
        <input id="ignCustomInp" class="field-input mono" value="${escapeHtml(cands[0]?.pattern || item.path)}" placeholder="自定义规则..." />
      </div>

      <label class="field-label">写入位置
        <select id="ignTargetSel" class="select">
          <option value="gitignore">.gitignore（仓库共享）</option>
          <option value="exclude">.git/info/exclude（仅本机私有）</option>
        </select>
      </label>

      ${isTracked ? `
        <label class="chk-row">
          <input type="checkbox" id="ignUntrackChk" checked />
          <span>同时停止 Git 跟踪（<span class="mono">git rm --cached</span>，保留本地文件）</span>
        </label>
      ` : ''}
    </div>
    <div class="modal-foot">
      <button id="mManage" class="btn" style="margin-right:auto">编辑全部规则</button>
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">应用</button>
    </div>
  `);

  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mManage').onclick = () => openIgnoreManagerModal(repoId, ctx);

  const customInp = document.getElementById('ignCustomInp');
  document.querySelectorAll('input[name="ignPat"]').forEach(radio => {
    radio.onchange = () => {
      if (radio.checked) customInp.value = radio.value;
    };
  });

  document.getElementById('mO').onclick = async () => {
    const pattern = customInp.value.trim();
    if (!pattern) { showToast('规则不能为空'); return; }
    const target = document.getElementById('ignTargetSel').value;
    const untrack = document.getElementById('ignUntrackChk')?.checked ? [item.path] : [];
    const btn = document.getElementById('mO');
    btn.disabled = true;
    try {
      await api.ignoreAdd(repoId, [pattern], { target, untrack_paths: untrack });
      closeModal();
      showToast(`已忽略 ${pattern}`);
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
}

/**
 * 打开完整忽略规则管理弹窗（支持 .gitignore / .git/info/exclude 编辑与 check-ignore 路径诊断）。
 */
export async function openIgnoreManagerModal(repoId, ctx, initialTarget = 'gitignore') {
  let activeTarget = initialTarget;
  let loaded = { content: '', exists: false, label: '.gitignore' };
  let checkRes = null;

  const render = () => {
    openModal(`
      <div class="modal-head"><span>管理 Ignore 规则</span><button id="mX" class="mini-btn">✕</button></div>
      <div class="modal-body field-stack">
        <div class="ign-tab-bar">
          <button class="seg-btn ${activeTarget === 'gitignore' ? 'active' : ''}" data-ignt="gitignore">.gitignore</button>
          <button class="seg-btn ${activeTarget === 'exclude' ? 'active' : ''}" data-ignt="exclude">.git/info/exclude</button>
          <span class="mono muted" style="margin-left:auto;font-size:11.5px">${loaded.exists ? '已存在' : '尚未创建'}</span>
        </div>

        <textarea id="ignEditor" class="field-input mono ign-textarea" rows="12" placeholder="# 每行一条忽略规则，如 *.log 或 dist/">${escapeHtml(loaded.content)}</textarea>

        <div class="ign-check-box">
          <div class="ign-check-row">
            <input id="ignCheckPath" class="field-input mono" style="flex:1" placeholder="输入相对路径诊断命中规则..." value="${escapeHtml(checkRes?.path || '')}" />
            <button id="ignCheckBtn" class="btn btn-xs">诊断</button>
          </div>
          ${checkRes ? (checkRes.ignored
            ? `<div class="info-box mono" style="margin-top:6px">已忽略 · ${escapeHtml(checkRes.source || '')}${checkRes.line ? `:${checkRes.line}` : ''} → ${escapeHtml(checkRes.pattern || '')}</div>`
            : `<div class="muted" style="margin-top:6px;font-size:12px">未被任何规则忽略</div>`
          ) : ''}
        </div>
      </div>
      <div class="modal-foot">
        <button id="mC" class="btn">关闭</button>
        <button id="mSave" class="btn btn-primary">保存 ${escapeHtml(loaded.label)}</button>
      </div>
    `);
    document.getElementById('modalCard').classList.add('modal-card-lg');
    document.getElementById('mX').onclick = closeModal;
    document.getElementById('mC').onclick = closeModal;

    document.querySelectorAll('[data-ignt]').forEach(btn => {
      btn.onclick = async () => {
        const next = btn.getAttribute('data-ignt');
        if (next === activeTarget) return;
        activeTarget = next;
        await loadTarget();
      };
    });

    const runCheck = async () => {
      const p = document.getElementById('ignCheckPath').value.trim();
      if (!p) return;
      try {
        checkRes = await api.ignoreCheck(repoId, p);
        loaded.content = document.getElementById('ignEditor').value;
        render();
      } catch (err) {
        showToast(err.message);
      }
    };
    document.getElementById('ignCheckBtn').onclick = runCheck;
    document.getElementById('ignCheckPath').onkeydown = (e) => { if (e.key === 'Enter') runCheck(); };

    document.getElementById('mSave').onclick = async () => {
      const text = document.getElementById('ignEditor').value;
      const btn = document.getElementById('mSave');
      btn.disabled = true;
      try {
        await api.ignoreSave(repoId, activeTarget, text);
        loaded.content = text;
        loaded.exists = true;
        showToast(`已保存 ${loaded.label}`);
        await ctx.reloadRepo(true);
        btn.disabled = false;
      } catch (err) {
        showToast(err.message);
        btn.disabled = false;
      }
    };
  };

  const loadTarget = async () => {
    try {
      loaded = await api.ignoreRead(repoId, activeTarget);
      render();
    } catch (err) {
      showToast(err.message);
    }
  };

  await loadTarget();
}
