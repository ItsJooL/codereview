import type { WorktreeInfo } from './api';
import type { DiscoveryReport, RepositoryDiscoveryResponse, RepositoryInfo } from './types';

export type WorkspaceTab = 'repositories' | 'worktrees' | 'submodules';
export const WORKSPACE_CACHE_TTL_MS = 30_000;

export interface WorkspaceCacheEntry<T> {
  value: T;
  loadedAt: number;
}

export interface WorkspaceCache {
  contextKey: string | null;
  repositories: WorkspaceCacheEntry<RepositoryDiscoveryResponse> | null;
  worktrees: WorkspaceCacheEntry<WorktreeInfo[]> | null;
  submodules: WorkspaceCacheEntry<import('./api').SubmoduleInfo[]> | null;
}

export function createWorkspaceCache(contextKey: string | null = null): WorkspaceCache {
  return { contextKey, repositories: null, worktrees: null, submodules: null };
}

export function workspaceCacheKeys(tab: WorkspaceTab): Array<keyof Omit<WorkspaceCache, 'contextKey'>> {
  return tab === 'repositories' ? ['repositories'] : ['repositories', tab];
}

export function hasWorkspaceCache(cache: WorkspaceCache, tab: WorkspaceTab): boolean {
  return workspaceCacheKeys(tab).every(key => cache[key] !== null);
}

export function isWorkspaceCacheFresh<T>(entry: WorkspaceCacheEntry<T> | null, now = Date.now(), ttl = WORKSPACE_CACHE_TTL_MS): boolean {
  return entry !== null && now - entry.loadedAt < ttl;
}

export function isWorkspaceCacheFreshForTab(cache: WorkspaceCache, tab: WorkspaceTab, now = Date.now(), ttl = WORKSPACE_CACHE_TTL_MS): boolean {
  return workspaceCacheKeys(tab).every(key => isWorkspaceCacheFresh(cache[key] as WorkspaceCacheEntry<unknown> | null, now, ttl));
}

export function workspaceCacheUpdatedAt(cache: WorkspaceCache, tab: WorkspaceTab): number | null {
  const timestamps = workspaceCacheKeys(tab)
    .map(key => cache[key]?.loadedAt ?? null)
    .filter((value): value is number => value !== null);
  return timestamps.length === workspaceCacheKeys(tab).length ? Math.min(...timestamps) : null;
}

export type WorkspaceRepositoryCache = WorkspaceCacheEntry<RepositoryDiscoveryResponse>;
export type WorkspaceSubmoduleCache = WorkspaceCacheEntry<import('./api').SubmoduleInfo[]>;
export type WorkspaceWorktreeCache = WorkspaceCacheEntry<WorktreeInfo[]>;

export type { DiscoveryReport, RepositoryInfo };
