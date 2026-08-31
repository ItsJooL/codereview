import type { FileEntry } from './types';

export type FileTreeFilter = 'all' | 'files' | 'unreviewed' | 'updated' | 'submodules';

export interface FileTreeFolder {
  kind: 'folder';
  path: string;
  name: string;
  children: FileTreeNode[];
  fileCount: number;
}

export interface FileTreeEntry {
  kind: 'entry';
  path: string;
  name: string;
  entry: FileEntry;
}

export type FileTreeNode = FileTreeFolder | FileTreeEntry;

export interface VisibleFileTreeNode {
  node: FileTreeNode;
  depth: number;
}

function normalizedParts(path: string): string[] {
  return path.split('/').filter(Boolean);
}

function sortNodes(nodes: FileTreeNode[]): FileTreeNode[] {
  return [...nodes].sort((left, right) => {
    if (left.kind !== right.kind) return left.kind === 'folder' ? -1 : 1;
    return left.name < right.name ? -1 : left.name > right.name ? 1 : 0;
  });
}

function countEntries(node: FileTreeNode): number {
  if (node.kind === 'entry') return 1;
  node.children = sortNodes(node.children);
  let total = 0;
  for (const child of node.children) {
    const count = countEntries(child);
    if (child.kind === 'folder') child.fileCount = count;
    total += count;
  }
  return total;
}

export function buildFileTree(files: FileEntry[]): FileTreeNode[] {
  const roots: FileTreeNode[] = [];
  const folders = new Map<string, FileTreeFolder>();

  for (const entry of files) {
    const parts = normalizedParts(entry.path);
    if (parts.length === 0) continue;
    let children = roots;
    let parentPath = '';
    for (const part of parts.slice(0, -1)) {
      parentPath = parentPath ? `${parentPath}/${part}` : part;
      let folder = folders.get(parentPath);
      if (!folder) {
        folder = { kind: 'folder', path: parentPath, name: part, children: [], fileCount: 0 };
        folders.set(parentPath, folder);
        children.push(folder);
      }
      children = folder.children;
    }
    children.push({ kind: 'entry', path: entry.path, name: parts.at(-1) ?? entry.path, entry });
  }

  return sortNodes(roots).map(node => {
    if (node.kind === 'folder') node.fileCount = countEntries(node);
    return node;
  });
}

function isReviewed(entry: FileEntry, reviewedKeys: ReadonlySet<string>): boolean {
  return reviewedKeys.has(entry.fileKey ?? entry.path) || reviewedKeys.has(entry.path);
}

export function filterFileEntries(files: FileEntry[], filter: FileTreeFilter, reviewedKeys: ReadonlySet<string>): FileEntry[] {
  return files.filter(entry => {
    switch (filter) {
      case 'files':
        return !entry.isSubmodule && !entry.isDirectory;
      case 'unreviewed':
        return !entry.isSubmodule && !entry.isDirectory && !isReviewed(entry, reviewedKeys);
      case 'updated':
        return !entry.isSubmodule && !entry.isDirectory && entry.isUpdated;
      case 'submodules':
        return Boolean(entry.isSubmodule);
      case 'all':
      default:
        return true;
    }
  });
}

export function getFolderPaths(nodes: FileTreeNode[]): Set<string> {
  const paths = new Set<string>();
  for (const node of nodes) {
    if (node.kind !== 'folder') continue;
    paths.add(node.path);
    for (const descendant of getFolderPaths(node.children)) paths.add(descendant);
  }
  return paths;
}

export function flattenFileTree(nodes: FileTreeNode[], expandedFolders: ReadonlySet<string>): VisibleFileTreeNode[] {
  const visible: VisibleFileTreeNode[] = [];
  const visit = (current: FileTreeNode[], depth: number) => {
    for (const node of current) {
      visible.push({ node, depth });
      if (node.kind === 'folder' && expandedFolders.has(node.path)) visit(node.children, depth + 1);
    }
  };
  visit(nodes, 0);
  return visible;
}
