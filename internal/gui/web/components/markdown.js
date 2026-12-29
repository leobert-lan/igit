import { escapeHtml } from './ui.js';
import { highlightCode, normalizeLang } from './syntax.js';

const SAFE_IMAGE_EXTS = new Set([
  '.png', '.jpg', '.jpeg', '.gif', '.webp', '.bmp', '.ico', '.avif', '.svg',
]);

const SAFE_DATA_IMAGE_RE = /^data:image\/(?:png|jpe?g|gif|webp|avif);base64,[A-Za-z0-9+/=]+$/i;

/**
 * 将 Markdown 内的相对路径解析为规范化的仓库内正斜杠相对路径。
 * 越过仓库根（.. 逃逸）时返回 null。
 */
export function resolveRepoRelPath(baseFilePath, rawTarget) {
  let clean = String(rawTarget || '').trim();
  if (!clean) return null;
  // 去除可选 <...> 包裹
  if (clean.startsWith('<') && clean.endsWith('>')) {
    clean = clean.slice(1, -1).trim();
  }
  // 剔除 query 与 fragment
  const hashIdx = clean.indexOf('#');
  if (hashIdx >= 0) clean = clean.slice(0, hashIdx);
  const qIdx = clean.indexOf('?');
  if (qIdx >= 0) clean = clean.slice(0, qIdx);
  if (!clean) return null;

  try {
    clean = decodeURIComponent(clean);
  } catch {
    // 保留原串
  }
  clean = clean.replace(/\\/g, '/');

  let baseParts = [];
  if (clean.startsWith('/')) {
    clean = clean.slice(1);
  } else {
    const baseNorm = String(baseFilePath || '').replace(/\\/g, '/');
    const slash = baseNorm.lastIndexOf('/');
    if (slash > 0) {
      baseParts = baseNorm.slice(0, slash).split('/').filter(Boolean);
    }
  }

  const stack = [...baseParts];
  for (const seg of clean.split('/')) {
    if (!seg || seg === '.') continue;
    if (seg === '..') {
      if (stack.length === 0) return null;
      stack.pop();
    } else {
      stack.push(seg);
    }
  }
  if (stack.length === 0) return null;
  if (stack.some(s => s.toLowerCase() === '.git')) return null;
  return stack.join('/');
}

function makeHeadingSlug(text, counts) {
  const base = String(text || '')
    .toLowerCase()
    .replace(/`[^`]*`/g, s => s.slice(1, -1))
    .replace(/[^\p{L}\p{N}\s-]/gu, '')
    .trim()
    .replace(/\s+/g, '-') || 'section';
  const prev = counts.get(base) || 0;
  counts.set(base, prev + 1);
  return prev === 0 ? `md-h-${base}` : `md-h-${base}-${prev}`;
}

function hasSafeImageExt(relPath) {
  const dot = relPath.lastIndexOf('.');
  if (dot < 0) return false;
  return SAFE_IMAGE_EXTS.has(relPath.slice(dot).toLowerCase());
}

function extractUrlAndTitle(raw) {
  const s = String(raw || '').trim();
  if (!s) return { url: '', title: '' };
  if (s.startsWith('<')) {
    const end = s.indexOf('>');
    if (end > 0) {
      return { url: s.slice(1, end).trim(), title: s.slice(end + 1).trim().replace(/^["']|["']$/g, '') };
    }
  }
  const m = s.match(/^(\S+)(?:\s+(?:"([^"]*)"|'([^']*)'))?$/);
  if (!m) return { url: s, title: '' };
  return { url: m[1], title: m[2] || m[3] || '' };
}

function isExternalHttpUrl(u) {
  return /^https?:\/\//i.test(u);
}

function hasUnsafeScheme(u) {
  const m = u.match(/^([a-zA-Z][a-zA-Z0-9+.-]*):/);
  if (!m) return false;
  const scheme = m[1].toLowerCase();
  return scheme !== 'http' && scheme !== 'https' && scheme !== 'mailto';
}

function renderMarkdownImage(alt, rawTarget, opts) {
  const { url, title } = extractUrlAndTitle(rawTarget);
  const altText = alt || '';
  const titleAttr = title ? ` title="${escapeHtml(title)}"` : '';
  if (!url) return escapeHtml(altText);

  // 仅允许安全位图 data URI，拒绝 data:image/svg+xml 或 data:text/html
  if (SAFE_DATA_IMAGE_RE.test(url)) {
    return `<img class="md-img" src="${escapeHtml(url)}" alt="${escapeHtml(altText)}"${titleAttr} loading="lazy" />`;
  }

  // 外链图片在离线/严格 CSP 下降级为可点击链接，避免裂图与外发探测请求
  if (isExternalHttpUrl(url)) {
    let label = altText;
    if (!label) {
      try { label = new URL(url).hostname; } catch { label = url; }
    }
    return `<a class="md-ext-img" href="${escapeHtml(url)}" target="_blank" rel="noopener noreferrer"${titleAttr}>↗ ${escapeHtml(label)}</a>`;
  }

  if (hasUnsafeScheme(url) || !opts.repoId) {
    return escapeHtml(altText || url);
  }

  const resolved = resolveRepoRelPath(opts.filePath || '', url);
  if (!resolved || !hasSafeImageExt(resolved)) {
    return escapeHtml(altText || url);
  }
  const src = `/api/repo/raw?id=${encodeURIComponent(opts.repoId)}&path=${encodeURIComponent(resolved)}`;
  return `<img class="md-img md-repo-img" src="${escapeHtml(src)}" data-md-img-path="${escapeHtml(resolved)}" alt="${escapeHtml(altText)}"${titleAttr} loading="lazy" />`;
}

function renderMarkdownLink(labelHtml, rawTarget, opts) {
  const { url, title } = extractUrlAndTitle(rawTarget);
  const titleAttr = title ? ` title="${escapeHtml(title)}"` : '';
  if (!url) return labelHtml;

  if (url.startsWith('#')) {
    const slug = url.slice(1).trim().toLowerCase();
    return `<a class="md-link" href="#md-h-${escapeHtml(slug)}" data-md-anchor="md-h-${escapeHtml(slug)}"${titleAttr}>${labelHtml}</a>`;
  }
  if (isExternalHttpUrl(url) || /^mailto:/i.test(url)) {
    return `<a class="md-link" href="${escapeHtml(url)}" target="_blank" rel="noopener noreferrer"${titleAttr}>${labelHtml}</a>`;
  }
  if (hasUnsafeScheme(url)) {
    return labelHtml;
  }
  if (!opts.repoId) {
    return labelHtml;
  }
  const hashIdx = url.indexOf('#');
  const anchor = hashIdx >= 0 ? url.slice(hashIdx + 1).trim().toLowerCase() : '';
  const resolved = resolveRepoRelPath(opts.filePath || '', url);
  if (!resolved) return labelHtml;
  const anchorAttr = anchor ? ` data-md-anchor="md-h-${escapeHtml(anchor)}"` : '';
  return `<a class="md-link md-repo-link" href="#" data-md-repo-path="${escapeHtml(resolved)}"${anchorAttr}${titleAttr}>${labelHtml}</a>`;
}

function parseInline(raw, opts) {
  const placeholders = [];
  const stash = (html) => {
    const token = `\x00MD${placeholders.length}\x00`;
    placeholders.push(html);
    return token;
  };

  let text = String(raw || '');

  // 1. 先提取行内代码，保护其中的语法符号不被二次解析
  text = text.replace(/(`+)([\s\S]*?)\1/g, (_, _ticks, body) => {
    const trimmed = body.length > 1 && body.startsWith(' ') && body.endsWith(' ') ? body.slice(1, -1) : body;
    return stash(`<code>${escapeHtml(trimmed)}</code>`);
  });

  // 2. 提取带图链接 [![alt](img)](href)
  text = text.replace(/\[!\[([^\]]*)\]\(([^)\n]+)\)\]\(([^)\n]+)\)/g, (_, alt, imgUrl, linkUrl) => {
    const imgHtml = renderMarkdownImage(alt, imgUrl, opts);
    return stash(renderMarkdownLink(imgHtml, linkUrl, opts));
  });

  // 3. 提取图片 ![alt](url)
  text = text.replace(/!\[([^\]]*)\]\(([^)\n]+)\)/g, (_, alt, imgUrl) => {
    return stash(renderMarkdownImage(alt, imgUrl, opts));
  });

  // 4. 提取链接 [label](url)
  text = text.replace(/\[([^\]]+)\]\(([^)\n]+)\)/g, (_, label, linkUrl) => {
    const labelHtml = formatInlineEmphasis(label, placeholders);
    return stash(renderMarkdownLink(labelHtml, linkUrl, opts));
  });

  // 5. 提取尖括号自动链接 <https://...>
  text = text.replace(/<(https?:\/\/[^\s<>]+)>/gi, (_, url) => {
    return stash(`<a class="md-link" href="${escapeHtml(url)}" target="_blank" rel="noopener noreferrer">${escapeHtml(url)}</a>`);
  });

  let html = formatInlineEmphasis(text, placeholders);

  // 6. 裸 URL 自动链接
  html = html.replace(/(^|[\s(])(https?:\/\/[^\s<>"'\x00)]+)/g, (_, lead, url) => {
    const cleanUrl = url.replace(/[.,;:!?]+$/, '');
    const trail = url.slice(cleanUrl.length);
    return `${lead}<a class="md-link" href="${cleanUrl}" target="_blank" rel="noopener noreferrer">${cleanUrl}</a>${trail}`;
  });

  // 还原占位符（支持嵌套占位符，最多展开两层）
  for (let pass = 0; pass < 2; pass++) {
    html = html.replace(/\x00MD(\d+)\x00/g, (_, idx) => placeholders[Number(idx)] ?? '');
  }
  return html;
}

function formatInlineEmphasis(raw, placeholders) {
  let s = escapeHtml(raw);
  // 保护占位符中的 \x00 已经在 escapeHtml 中原样保留
  s = s.replace(/\*\*\*([^*\n]+)\*\*\*/g, '<strong><em>$1</em></strong>');
  s = s.replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>');
  s = s.replace(/(^|[^\w])__([^_\n]+)__(?=$|[^\w])/g, '$1<strong>$2</strong>');
  s = s.replace(/~~([^~\n]+)~~/g, '<del>$1</del>');
  s = s.replace(/\*([^*\n]+)\*/g, '<em>$1</em>');
  s = s.replace(/(^|[^\w])_([^_\n]+)_(?=$|[^\w])/g, '$1<em>$2</em>');
  return s;
}

function splitTableRow(line) {
  let trimmed = line.trim();
  if (trimmed.startsWith('|')) trimmed = trimmed.slice(1);
  if (trimmed.endsWith('|') && !trimmed.endsWith('\\|')) trimmed = trimmed.slice(0, -1);
  const cells = [];
  let cur = '';
  for (let i = 0; i < trimmed.length; i++) {
    const ch = trimmed[i];
    if (ch === '\\' && i + 1 < trimmed.length && trimmed[i + 1] === '|') {
      cur += '|';
      i++;
    } else if (ch === '|') {
      cells.push(cur.trim());
      cur = '';
    } else {
      cur += ch;
    }
  }
  cells.push(cur.trim());
  return cells;
}

function parseTableAlignRow(line) {
  if (!line || !line.includes('|') && !/^\s*:?-{3,}:?\s*$/.test(line)) return null;
  const cells = splitTableRow(line);
  if (!cells.length) return null;
  const aligns = [];
  for (const c of cells) {
    if (!/^:?-{3,}:?$/.test(c)) return null;
    if (c.startsWith(':') && c.endsWith(':')) aligns.push('center');
    else if (c.endsWith(':')) aligns.push('right');
    else if (c.startsWith(':')) aligns.push('left');
    else aligns.push('');
  }
  return aligns;
}

function isHorizontalRule(line) {
  return /^\s*(?:[-]{3,}|[*]{3,}|[_]{3,})\s*$/.test(line);
}

function matchListLine(line) {
  const m = line.match(/^(\s*)([-*+]|\d+\.)\s+(.*)$/);
  if (!m) return null;
  const indent = m[1].replace(/\t/g, '  ').length;
  const ordered = /^\d+\.$/.test(m[2]);
  return { indent, ordered, content: m[3] };
}

function renderListBlock(lines, startIdx, opts) {
  const first = matchListLine(lines[startIdx]);
  const rootOrdered = first.ordered;
  const baseIndent = first.indent;
  const items = [];
  let i = startIdx;

  while (i < lines.length) {
    const cur = matchListLine(lines[i]);
    if (!cur || cur.indent < baseIndent) break;
    if (cur.indent === baseIndent && cur.ordered !== rootOrdered) break;

    if (cur.indent === baseIndent) {
      let body = cur.content;
      let taskHtml = '';
      const task = body.match(/^\[([ xX])\]\s+(.*)$/);
      if (task) {
        const checked = task[1].toLowerCase() === 'x';
        taskHtml = `<input class="md-task-chk" type="checkbox" disabled ${checked ? 'checked' : ''} />`;
        body = task[2];
      }
      const subLines = [];
      i++;
      while (i < lines.length) {
        if (lines[i].trim() === '') {
          // 仅当下一非空行是更深缩进时继续归入当前列表项
          const next = lines[i + 1];
          const nextLi = next ? matchListLine(next) : null;
          if (nextLi && nextLi.indent > baseIndent) {
            i++;
            continue;
          }
          break;
        }
        const nextLi = matchListLine(lines[i]);
        if (nextLi && nextLi.indent <= baseIndent) break;
        if (nextLi && nextLi.indent > baseIndent) {
          subLines.push(lines[i]);
          i++;
          continue;
        }
        if (/^\s{2,}/.test(lines[i])) {
          subLines.push(lines[i]);
          i++;
          continue;
        }
        break;
      }

      let childHtml = '';
      if (subLines.length) {
        if (matchListLine(subLines[0])) {
          childHtml = renderListBlock(subLines, 0, opts).html;
        } else {
          childHtml = `<div class="md-li-cont">${parseInline(subLines.map(s => s.trim()).join(' '), opts)}</div>`;
        }
      }
      const cls = taskHtml ? ' class="md-task-item"' : '';
      items.push(`<li${cls}>${taskHtml}<span>${parseInline(body, opts)}</span>${childHtml}</li>`);
    } else {
      // 意外起始缩进，回退结束
      break;
    }
  }

  const tag = rootOrdered ? 'ol' : 'ul';
  return { html: `<${tag}>${items.join('')}</${tag}>`, nextIdx: i };
}

function renderBlocks(lines, opts, headingCounts) {
  const out = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];

    // 空行
    if (line.trim() === '') {
      i++;
      continue;
    }

    // 围栏代码块（``` 或 ~~~）
    const fence = line.match(/^\s*(`{3,}|~{3,})\s*([^\s`]*).*$/);
    if (fence) {
      const markerChar = fence[1][0];
      const markerLen = fence[1].length;
      const rawLang = fence[2] || '';
      const lang = normalizeLang(rawLang);
      const codeLines = [];
      i++;
      const closeRe = new RegExp(`^\\s*${markerChar}{${markerLen},}\\s*$`);
      while (i < lines.length && !closeRe.test(lines[i])) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      const codeHtml = highlightCode(codeLines.join('\n'), lang);
      const langBadge = rawLang ? `<div class="md-code-lang mono">${escapeHtml(rawLang)}</div>` : '';
      out.push(`<div class="md-code-block">${langBadge}<pre><code>${codeHtml}</code></pre></div>`);
      continue;
    }

    // ATX 标题 H1-H6
    const h = line.match(/^\s*(#{1,6})\s+(.+?)\s*#*\s*$/);
    if (h) {
      const lvl = h[1].length;
      const slug = makeHeadingSlug(h[2], headingCounts);
      out.push(`<h${lvl} id="${escapeHtml(slug)}">${parseInline(h[2], opts)}</h${lvl}>`);
      i++;
      continue;
    }

    // 分隔线
    if (isHorizontalRule(line)) {
      out.push('<hr />');
      i++;
      continue;
    }

    // 引用块（递归支持内部段落/列表/代码）
    if (/^\s*>\s?/.test(line)) {
      const qLines = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        qLines.push(lines[i].replace(/^\s*>\s?/, ''));
        i++;
      }
      out.push(`<blockquote>${renderBlocks(qLines, opts, headingCounts)}</blockquote>`);
      continue;
    }

    // GFM 表格（当前行含 | 且下一行为对齐分隔行）
    if (line.includes('|') && i + 1 < lines.length) {
      const aligns = parseTableAlignRow(lines[i + 1]);
      if (aligns) {
        const headers = splitTableRow(line);
        i += 2;
        const bodyRows = [];
        while (i < lines.length && lines[i].trim() !== '' && lines[i].includes('|')) {
          bodyRows.push(splitTableRow(lines[i]));
          i++;
        }
        const colCount = Math.max(headers.length, aligns.length);
        const ths = Array.from({ length: colCount }, (_, c) => {
          const al = aligns[c] ? ` style="text-align:${aligns[c]}"` : '';
          return `<th${al}>${parseInline(headers[c] || '', opts)}</th>`;
        }).join('');
        const trs = bodyRows.map((row) => {
          const tds = Array.from({ length: colCount }, (_, c) => {
            const al = aligns[c] ? ` style="text-align:${aligns[c]}"` : '';
            return `<td${al}>${parseInline(row[c] || '', opts)}</td>`;
          }).join('');
          return `<tr>${tds}</tr>`;
        }).join('');
        out.push(`<div class="md-table-wrap"><table class="md-table"><thead><tr>${ths}</tr></thead><tbody>${trs}</tbody></table></div>`);
        continue;
      }
    }

    // 有序/无序/任务列表
    if (matchListLine(line)) {
      const res = renderListBlock(lines, i, opts);
      out.push(res.html);
      i = res.nextIdx;
      continue;
    }

    // 普通段落
    const pLines = [];
    while (i < lines.length) {
      const cur = lines[i];
      if (
        cur.trim() === '' ||
        /^\s*(`{3,}|~{3,})/.test(cur) ||
        /^\s*#{1,6}\s+/.test(cur) ||
        isHorizontalRule(cur) ||
        /^\s*>\s?/.test(cur) ||
        matchListLine(cur) ||
        (cur.includes('|') && i + 1 < lines.length && parseTableAlignRow(lines[i + 1]))
      ) {
        break;
      }
      pLines.push(cur);
      i++;
    }
    const pHtml = pLines.map((pl, idx) => {
      const hardBreak = /(?:  |\\)$/.test(pl);
      const cleaned = pl.replace(/(?:  |\\)$/, '');
      const sep = idx < pLines.length - 1 ? (hardBreak ? '<br />' : '\n') : '';
      return parseInline(cleaned, opts) + sep;
    }).join('');
    out.push(`<p>${pHtml}</p>`);
  }

  return out.join('');
}

/**
 * 渲染安全 GFM Markdown（纯转义，零原始 HTML 执行）。
 * 支持标题锚点、表格、任务列表、嵌套列表、引用、代码高亮与仓库内相对路径图片/链接解析。
 */
export function renderMarkdownHtml(src, opts = {}) {
  const lines = String(src || '').replace(/\r\n/g, '\n').split('\n');
  const headingCounts = new Map();
  const bodyHtml = renderBlocks(lines, opts, headingCounts);
  return `<div class="md-view">${bodyHtml || '<div class="muted">空文件</div>'}</div>`;
}
