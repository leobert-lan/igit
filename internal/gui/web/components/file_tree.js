import { escapeHtml } from './ui.js';

/**
 * 将相对路径列表构造成可折叠目录树，并自动压平单子目录链（类似 JetBrains Compact Middle Packages）。
 */
export function buildFileTree(items, getPath = (x) => x.path) {
  const root = { name: '', fullPath: '', dirs: new Map(), files: [] };

  for (const item of items) {
    const rawPath = String(getPath(item) || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
    const parts = rawPath.split('/').filter(Boolean);
    if (!parts.length) continue;

    let cur = root;
    for (let i = 0; i < parts.length - 1; i++) {
      const seg = parts[i];
      if (!cur.dirs.has(seg)) {
        cur.dirs.set(seg, {
          name: seg,
          fullPath: cur.fullPath ? `${cur.fullPath}/${seg}` : seg,
          dirs: new Map(),
          files: [],
        });
      }
      cur = cur.dirs.get(seg);
    }
    cur.files.push({
      name: parts[parts.length - 1],
      item,
    });
  }

  function compact(node) {
    const dirs = Array.from(node.dirs.values())
      .map(compact)
      .sort((a, b) => a.name.localeCompare(b.name));
    const files = node.files.slice().sort((a, b) => a.name.localeCompare(b.name));

    if (node.name && dirs.length === 1 && files.length === 0) {
      const child = dirs[0];
      return {
        name: `${node.name}/${child.name}`,
        fullPath: child.fullPath,
        dirs: child.dirs,
        files: child.files,
      };
    }
    return { name: node.name, fullPath: node.fullPath, dirs, files };
  }

  return compact(root);
}

/**
 * 将构造好的树渲染为 DOM 列表追加到 container。
 */
export function appendFileTreeDom(container, tree, opts) {
  const { collapsedSet, renderFileRow, onToggleDir, baseDepth = 0 } = opts;

  function walk(node, depth) {
    for (const dir of node.dirs) {
      const collapsed = collapsedSet.has(dir.fullPath);
      const dirRow = document.createElement('button');
      dirRow.type = 'button';
      dirRow.className = 'sub-row tree-dir-row mono';
      dirRow.style.paddingLeft = `${10 + depth * 14}px`;
      dirRow.innerHTML = `<span class="truncate"><span class="tree-caret">${collapsed ? '▸' : '▾'}</span> ${escapeHtml(dir.name)}</span>`;
      dirRow.onclick = () => {
        if (collapsedSet.has(dir.fullPath)) collapsedSet.delete(dir.fullPath);
        else collapsedSet.add(dir.fullPath);
        onToggleDir();
      };
      container.appendChild(dirRow);
      if (!collapsed) {
        walk(dir, depth + 1);
      }
    }
    for (const f of node.files) {
      const el = renderFileRow(f.item, f.name, depth);
      if (el) container.appendChild(el);
    }
  }

  walk(tree, baseDepth);
}
