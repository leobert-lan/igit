import { api } from '../api.js';
import { escapeHtml, showToast } from './ui.js';
import { renderCodeViewHtml } from './syntax.js';
import { renderMarkdownHtml } from './markdown.js';

const MAX_CSV_ROWS = 500;
const MAX_CSV_COLS = 60;
const MAX_JSON_TREE_CHARS = 100000;
const MAX_JSON_TREE_NODES = 2500;
const ZOOM_STEPS = [25, 50, 75, 100, 125, 150, 200, 300, 400];

export function formatFileSize(bytes) {
  const n = Number(bytes);
  if (!Number.isFinite(n) || n < 0) return '';
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`;
  return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

function defaultModeFor(preview) {
  if (!preview) return 'source';
  switch (preview.kind) {
    case 'markdown': return 'preview';
    case 'svg': return preview.raw_supported ? 'preview' : 'source';
    case 'json': return tryParseJson(preview.content).ok ? 'structured' : 'source';
    case 'csv': return 'structured';
    default: return 'source';
  }
}

function tryParseJson(src) {
  if (typeof src !== 'string' || !src.trim()) return { ok: false, value: null };
  try {
    return { ok: true, value: JSON.parse(src) };
  } catch {
    return { ok: false, value: null };
  }
}

function parseDelimitedText(src, delimiter) {
  const text = String(src ?? '').replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  const rows = [];
  let row = [];
  let field = '';
  let inQuote = false;
  let totalRows = 0;

  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (inQuote) {
      if (ch === '"') {
        if (text[i + 1] === '"') {
          field += '"';
          i++;
        } else {
          inQuote = false;
        }
      } else {
        field += ch;
      }
      continue;
    }
    if (ch === '"' && field === '') {
      inQuote = true;
    } else if (ch === delimiter) {
      row.push(field);
      field = '';
    } else if (ch === '\n') {
      row.push(field);
      field = '';
      totalRows++;
      if (rows.length <= MAX_CSV_ROWS) rows.push(row);
      row = [];
    } else {
      field += ch;
    }
  }
  if (field !== '' || row.length > 0) {
    row.push(field);
    totalRows++;
    if (rows.length <= MAX_CSV_ROWS) rows.push(row);
  }
  // 去掉末尾纯空行
  while (rows.length > 0 && rows[rows.length - 1].length === 1 && rows[rows.length - 1][0] === '') {
    rows.pop();
    totalRows = Math.max(0, totalRows - 1);
  }
  return { rows, totalRows };
}

function renderCsvTableHtml(src, isTsv) {
  const { rows, totalRows } = parseDelimitedText(src, isTsv ? '\t' : ',');
  if (!rows.length) {
    return '<div class="code-view muted">空文件</div>';
  }
  const header = rows[0];
  const body = rows.slice(1, MAX_CSV_ROWS + 1);
  let maxCols = header.length;
  for (const r of body) {
    if (r.length > maxCols) maxCols = r.length;
  }
  const colTrunc = maxCols > MAX_CSV_COLS;
  const colCount = Math.min(maxCols, MAX_CSV_COLS);

  const ths = `<th class="csv-ln">#</th>` + Array.from({ length: colCount }, (_, c) =>
    `<th>${escapeHtml(header[c] ?? '')}</th>`
  ).join('');
  const trs = body.map((r, idx) => {
    const tds = `<td class="csv-ln">${idx + 1}</td>` + Array.from({ length: colCount }, (_, c) =>
      `<td>${escapeHtml(r[c] ?? '')}</td>`
    ).join('');
    return `<tr>${tds}</tr>`;
  }).join('');

  const dataRowTotal = Math.max(0, totalRows - 1);
  const footParts = [];
  if (dataRowTotal > body.length) footParts.push(`${body.length} / ${dataRowTotal} 行`);
  if (colTrunc) footParts.push(`${colCount} / ${maxCols} 列`);
  const foot = footParts.length ? `<div class="preview-foot muted mono">${footParts.join(' · ')}</div>` : '';

  return `
    <div class="csv-scroll">
      <table class="csv-table">
        <thead><tr>${ths}</tr></thead>
        <tbody>${trs}</tbody>
      </table>
    </div>
    ${foot}
  `;
}

function renderJsonPrimitive(val) {
  if (val === null) return '<span class="tok-type">null</span>';
  if (typeof val === 'boolean') return `<span class="tok-type">${val}</span>`;
  if (typeof val === 'number') return `<span class="tok-num">${val}</span>`;
  return `<span class="tok-str">${escapeHtml(JSON.stringify(val))}</span>`;
}

function renderJsonNode(key, val, depth, counter) {
  counter.n++;
  const keyHtml = key !== null ? `<span class="tok-prop">${escapeHtml(JSON.stringify(key))}</span><span class="json-sep">: </span>` : '';
  if (val === null || typeof val !== 'object') {
    return `<div class="json-leaf">${keyHtml}${renderJsonPrimitive(val)}</div>`;
  }
  const isArr = Array.isArray(val);
  const entries = isArr ? val.map((v, i) => [null, v]) : Object.entries(val);
  if (entries.length === 0) {
    return `<div class="json-leaf">${keyHtml}<span class="muted">${isArr ? '[]' : '{}'}</span></div>`;
  }
  const openAttr = depth < 2 ? ' open' : '';
  const summaryMeta = isArr ? `[${entries.length}]` : `{${entries.length}}`;
  const children = entries.map(([k, v]) => renderJsonNode(k, v, depth + 1, counter)).join('');
  return `
    <details class="json-branch"${openAttr}>
      <summary>${keyHtml}<span class="muted">${summaryMeta}</span></summary>
      <div class="json-children">${children}</div>
    </details>
  `;
}

function countJsonNodes(val, limit, counter) {
  counter.n++;
  if (counter.n > limit || val === null || typeof val !== 'object') return;
  if (Array.isArray(val)) {
    for (const item of val) {
      countJsonNodes(item, limit, counter);
      if (counter.n > limit) return;
    }
  } else {
    for (const k of Object.keys(val)) {
      countJsonNodes(val[k], limit, counter);
      if (counter.n > limit) return;
    }
  }
}

function renderStructuredJsonHtml(src, wrap) {
  const parsed = tryParseJson(src);
  if (!parsed.ok) {
    return renderCodeViewHtml(src, 'json', { wrap });
  }
  const counter = { n: 0 };
  if (src.length <= MAX_JSON_TREE_CHARS) {
    countJsonNodes(parsed.value, MAX_JSON_TREE_NODES, counter);
  }
  if (src.length > MAX_JSON_TREE_CHARS || counter.n > MAX_JSON_TREE_NODES) {
    return renderCodeViewHtml(JSON.stringify(parsed.value, null, 2), 'json', { wrap });
  }
  const treeHtml = renderJsonNode(null, parsed.value, 0, { n: 0 });
  return `<div class="json-tree mono">${treeHtml}</div>`;
}

function renderFallbackCardHtml(preview, title, subtitle) {
  const extMatch = String(preview.path || '').match(/\.([^./\\]+)$/);
  const typeLabel = preview.mime || (extMatch ? `.${extMatch[1].toLowerCase()}` : '二进制');
  const sizeStr = formatFileSize(preview.size);
  return `
    <div class="preview-fallback">
      <div class="preview-fallback-title">${escapeHtml(title)}</div>
      <div class="preview-fallback-meta mono muted">
        <span>${escapeHtml(typeLabel)}</span>
        ${sizeStr ? `<span>·</span><span>${escapeHtml(sizeStr)}</span>` : ''}
        ${subtitle ? `<span>·</span><span>${escapeHtml(subtitle)}</span>` : ''}
      </div>
      <button id="rPreviewRevealBtn" class="btn">在资源管理器中定位</button>
    </div>
  `;
}

/**
 * 渲染统一文件预览面板（头部工具栏 + 内容渲染区 + 交互事件绑定）。
 * state 对象由调用方持有，用于在模式切换/缩放/换行时保留当前文件会话偏好。
 */
export function renderUnifiedFilePreview(panel, { repoId, filePath, preview, loading, state, onNavigateFile, onRerender }) {
  if (!panel) return;
  if (!filePath) {
    panel.innerHTML = `
      <div class="subpanel-head"><span class="mono muted">-</span></div>
      <div class="code-view muted">选择文件预览</div>
    `;
    return;
  }
  if (loading || !preview) {
    panel.innerHTML = `
      <div class="subpanel-head"><span class="mono truncate" title="${escapeHtml(filePath)}">${escapeHtml(filePath)}</span></div>
      <div class="code-view muted">加载中...</div>
    `;
    return;
  }

  const kind = preview.kind || (preview.is_markdown ? 'markdown' : preview.is_binary ? 'binary' : 'code');
  const mode = state.mode || defaultModeFor(preview);
  const rawUrl = api.repoRawUrl(repoId, preview.path || filePath);
  const sizeStr = formatFileSize(preview.size);
  const isImageLike = (kind === 'image' && preview.raw_supported) || (kind === 'svg' && preview.raw_supported && mode === 'preview');
  const isJsonValid = kind === 'json' && tryParseJson(preview.content).ok;

  // 头部模式切换与动作控件
  const actParts = [];
  if (kind === 'markdown') {
    actParts.push(`
      <div class="view-switch">
        <button class="vs-btn ${mode === 'preview' ? 'active' : ''}" data-pmode="preview">预览</button>
        <button class="vs-btn ${mode === 'source' ? 'active' : ''}" data-pmode="source">源码</button>
      </div>
    `);
  } else if (kind === 'svg' && preview.raw_supported) {
    actParts.push(`
      <div class="view-switch">
        <button class="vs-btn ${mode === 'preview' ? 'active' : ''}" data-pmode="preview">预览</button>
        <button class="vs-btn ${mode === 'source' ? 'active' : ''}" data-pmode="source">源码</button>
      </div>
    `);
  } else if (isJsonValid) {
    actParts.push(`
      <div class="view-switch">
        <button class="vs-btn ${mode === 'structured' ? 'active' : ''}" data-pmode="structured">树形</button>
        <button class="vs-btn ${mode === 'source' ? 'active' : ''}" data-pmode="source">源码</button>
      </div>
    `);
  } else if (kind === 'csv') {
    actParts.push(`
      <div class="view-switch">
        <button class="vs-btn ${mode === 'structured' ? 'active' : ''}" data-pmode="structured">表格</button>
        <button class="vs-btn ${mode === 'source' ? 'active' : ''}" data-pmode="source">源码</button>
      </div>
    `);
  }

  if (isImageLike) {
    const zoomLabel = state.zoom === 'fit' ? '适应' : `${state.zoom}%`;
    actParts.push(`
      <div class="img-zoom-bar">
        <button class="mini-btn mono" id="rImgZoomOut" title="缩小">−</button>
        <button class="mini-btn mono" id="rImgZoomReset" title="切换适应/100%">${escapeHtml(zoomLabel)}</button>
        <button class="mini-btn mono" id="rImgZoomIn" title="放大">+</button>
        <button class="mini-btn ${state.checker ? 'active' : ''}" id="rImgCheckerBtn" title="透明底纹">底纹</button>
      </div>
    `);
  }

  if (isJsonValid && mode === 'structured') {
    actParts.push(`<button class="mini-btn" id="rJsonExpandBtn">展开</button>`);
    actParts.push(`<button class="mini-btn" id="rJsonCollapseBtn">折叠</button>`);
  }

  const showingSource = !preview.is_binary && (
    kind === 'code' ||
    mode === 'source' ||
    (kind === 'json' && !isJsonValid)
  );
  if (showingSource) {
    actParts.push(`<button class="mini-btn ${state.wrap ? 'active' : ''}" id="rPreviewWrapBtn">换行</button>`);
  }
  if (!preview.is_binary && typeof preview.content === 'string') {
    actParts.push(`<button class="mini-btn" id="rPreviewCopyBtn">复制</button>`);
  }
  if (kind === 'pdf' && preview.raw_supported) {
    actParts.push(`<a class="mini-btn preview-link-btn" href="${escapeHtml(rawUrl)}" target="_blank" rel="noopener noreferrer">新标签</a>`);
  }
  if (kind !== 'binary' && !preview.raw_too_large) {
    actParts.push(`<button class="mini-btn" id="rPreviewRevealTopBtn" title="在资源管理器中定位">定位</button>`);
  }

  // 主体内容
  let bodyHtml = '';
  if (preview.raw_too_large) {
    const limitLabel = preview.max_raw_bytes ? `上限 ${formatFileSize(preview.max_raw_bytes)}` : '';
    bodyHtml = renderFallbackCardHtml(preview, '超出预览上限', limitLabel);
  } else if (kind === 'image' || (kind === 'svg' && mode === 'preview')) {
    if (!preview.raw_supported) {
      bodyHtml = renderFallbackCardHtml(preview, '暂不支持预览', '');
    } else {
      const checkerCls = state.checker ? ' media-checker' : '';
      let imgStyle = '';
      if (state.zoom !== 'fit') {
        if (state.naturalWidth > 0) {
          const w = Math.max(16, Math.round((state.naturalWidth * state.zoom) / 100));
          imgStyle = ` style="width:${w}px;height:auto;max-width:none;max-height:none;"`;
        } else {
          imgStyle = ` style="width:${state.zoom}%;height:auto;max-width:none;max-height:none;"`;
        }
      }
      const stageCls = state.zoom === 'fit' ? 'media-stage media-stage-fit' : 'media-stage media-stage-zoom';
      bodyHtml = `
        <div class="${stageCls}${checkerCls}" id="rImgStage">
          <img id="rPreviewImg" class="preview-img" src="${escapeHtml(rawUrl)}" alt="${escapeHtml(preview.path || filePath)}"${imgStyle} />
        </div>
      `;
    }
  } else if (kind === 'pdf') {
    bodyHtml = `
      <div class="preview-pdf-wrap">
        <iframe class="preview-pdf-frame" src="${escapeHtml(rawUrl)}" title="${escapeHtml(preview.path || filePath)}"></iframe>
      </div>
    `;
  } else if (kind === 'video') {
    bodyHtml = `
      <div class="media-stage media-stage-dark">
        <video class="preview-video" controls preload="metadata" src="${escapeHtml(rawUrl)}"></video>
      </div>
    `;
  } else if (kind === 'audio') {
    bodyHtml = `
      <div class="media-stage media-stage-audio">
        <audio class="preview-audio" controls preload="metadata" src="${escapeHtml(rawUrl)}"></audio>
      </div>
    `;
  } else if (kind === 'binary' || preview.is_binary) {
    bodyHtml = renderFallbackCardHtml(preview, '暂不支持预览', '');
  } else if (kind === 'markdown' && mode === 'preview') {
    bodyHtml = renderMarkdownHtml(preview.content, { repoId, filePath: preview.path || filePath });
  } else if (kind === 'json' && mode === 'structured') {
    bodyHtml = renderStructuredJsonHtml(preview.content, state.wrap);
  } else if (kind === 'csv' && mode === 'structured') {
    bodyHtml = renderCsvTableHtml(preview.content, preview.language === 'tsv');
  } else {
    const lang = kind === 'svg' ? 'xml' : (preview.language || 'text');
    bodyHtml = renderCodeViewHtml(preview.content, lang, { wrap: state.wrap });
  }

  panel.innerHTML = `
    <div class="subpanel-head preview-head">
      <div class="preview-head-main">
        <span class="mono truncate" title="${escapeHtml(preview.path || filePath)}">${escapeHtml(preview.path || filePath)}</span>
        ${sizeStr ? `<span class="badge mono">${escapeHtml(sizeStr)}</span>` : ''}
        <span id="rPreviewDimBadge" class="badge mono hidden"></span>
        ${preview.encoding ? `<span class="badge mono">${escapeHtml(preview.encoding)}</span>` : ''}
        ${preview.truncated ? '<span class="badge">已截断</span>' : ''}
      </div>
      <div class="preview-head-acts">${actParts.join('')}</div>
    </div>
    <div class="preview-body">${bodyHtml}</div>
  `;

  // 绑定交互事件
  panel.querySelectorAll('[data-pmode]').forEach((btn) => {
    btn.onclick = () => {
      const next = btn.getAttribute('data-pmode');
      if (state.mode !== next) {
        state.mode = next;
        onRerender();
      }
    };
  });

  const wrapBtn = panel.querySelector('#rPreviewWrapBtn');
  if (wrapBtn) {
    wrapBtn.onclick = () => {
      state.wrap = !state.wrap;
      onRerender();
    };
  }

  const copyBtn = panel.querySelector('#rPreviewCopyBtn');
  if (copyBtn) {
    copyBtn.onclick = async () => {
      try {
        await navigator.clipboard.writeText(preview.content || '');
        showToast('已复制');
      } catch {
        showToast('复制失败');
      }
    };
  }

  const doReveal = async () => {
    try {
      await api.revealFile(repoId, preview.path || filePath);
    } catch (err) {
      showToast(err.message);
    }
  };
  const revealBtn = panel.querySelector('#rPreviewRevealBtn');
  if (revealBtn) revealBtn.onclick = doReveal;
  const revealTopBtn = panel.querySelector('#rPreviewRevealTopBtn');
  if (revealTopBtn) revealTopBtn.onclick = doReveal;

  const jsonExpand = panel.querySelector('#rJsonExpandBtn');
  if (jsonExpand) {
    jsonExpand.onclick = () => panel.querySelectorAll('.json-branch').forEach(d => { d.open = true; });
  }
  const jsonCollapse = panel.querySelector('#rJsonCollapseBtn');
  if (jsonCollapse) {
    jsonCollapse.onclick = () => {
      panel.querySelectorAll('.json-branch').forEach((d, idx) => { d.open = idx === 0; });
    };
  }

  // 图片缩放与尺寸回显
  const imgEl = panel.querySelector('#rPreviewImg');
  if (imgEl) {
    const dimBadge = panel.querySelector('#rPreviewDimBadge');
    const applyDim = () => {
      if (imgEl.naturalWidth > 0 && imgEl.naturalHeight > 0) {
        const hadDim = state.naturalWidth > 0;
        state.naturalWidth = imgEl.naturalWidth;
        state.naturalHeight = imgEl.naturalHeight;
        if (dimBadge) {
          dimBadge.textContent = `${imgEl.naturalWidth}×${imgEl.naturalHeight}`;
          dimBadge.classList.remove('hidden');
        }
        if (!hadDim && state.zoom !== 'fit') {
          const w = Math.max(16, Math.round((imgEl.naturalWidth * state.zoom) / 100));
          imgEl.style.width = `${w}px`;
        }
      }
    };
    if (imgEl.complete && imgEl.naturalWidth > 0) applyDim();
    imgEl.onload = applyDim;
    imgEl.onerror = () => {
      const stage = panel.querySelector('#rImgStage');
      if (stage) {
        stage.outerHTML = renderFallbackCardHtml(preview, '图片加载失败', '');
        const fbBtn = panel.querySelector('#rPreviewRevealBtn');
        if (fbBtn) fbBtn.onclick = doReveal;
      }
    };
  }

  const stepZoom = (delta) => {
    const cur = state.zoom === 'fit' ? 100 : state.zoom;
    let idx = ZOOM_STEPS.findIndex(z => z >= cur);
    if (idx < 0) idx = ZOOM_STEPS.length - 1;
    if (delta > 0) {
      const next = ZOOM_STEPS.find(z => z > cur);
      state.zoom = next ?? ZOOM_STEPS[ZOOM_STEPS.length - 1];
    } else {
      const prev = [...ZOOM_STEPS].reverse().find(z => z < cur);
      state.zoom = prev ?? ZOOM_STEPS[0];
    }
    onRerender();
  };
  const zoomIn = panel.querySelector('#rImgZoomIn');
  if (zoomIn) zoomIn.onclick = () => stepZoom(1);
  const zoomOut = panel.querySelector('#rImgZoomOut');
  if (zoomOut) zoomOut.onclick = () => stepZoom(-1);
  const zoomReset = panel.querySelector('#rImgZoomReset');
  if (zoomReset) {
    zoomReset.onclick = () => {
      state.zoom = state.zoom === 'fit' ? 100 : 'fit';
      onRerender();
    };
  }
  const checkerBtn = panel.querySelector('#rImgCheckerBtn');
  if (checkerBtn) {
    checkerBtn.onclick = () => {
      state.checker = !state.checker;
      onRerender();
    };
  }

  // Markdown 仓内相对链接、锚点与图片点击导航
  const mdRoot = panel.querySelector('.md-view');
  if (mdRoot) {
    mdRoot.querySelectorAll('[data-md-repo-path]').forEach((a) => {
      a.onclick = (e) => {
        e.preventDefault();
        const target = a.getAttribute('data-md-repo-path');
        const anchor = a.getAttribute('data-md-anchor') || '';
        if (target && typeof onNavigateFile === 'function') {
          onNavigateFile(target, anchor);
        }
      };
    });
    mdRoot.querySelectorAll('[data-md-anchor]:not([data-md-repo-path])').forEach((a) => {
      a.onclick = (e) => {
        e.preventDefault();
        const id = a.getAttribute('data-md-anchor');
        if (!id) return;
        const targetEl = mdRoot.querySelector(`[id="${CSS.escape(id)}"]`);
        if (targetEl) targetEl.scrollIntoView({ behavior: 'smooth', block: 'start' });
      };
    });
    mdRoot.querySelectorAll('[data-md-img-path]').forEach((img) => {
      img.onclick = () => {
        const target = img.getAttribute('data-md-img-path');
        if (target && typeof onNavigateFile === 'function') {
          onNavigateFile(target, '');
        }
      };
    });
  }
}
