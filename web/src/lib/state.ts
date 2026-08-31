import { writable } from 'svelte/store';
import type { FileEntry, Checkpoint, LineComment, ReviewVerdict, FileDiff } from './types';
import type { ReviewInfo } from './api';

interface AppState {
  files: FileEntry[];
	untrackedDirectories: string[];
	listingTruncated: boolean;
	activeRepositoryKey: string | null;
	activeContextKey: string | null;
  agentMessage: string;
  selectedFile: string | null;
  viewedFileKeys: Set<string>;
  currentDiff: FileDiff | null;
  comparisonSnapshotId: string | null;
  checkpoints: Checkpoint[];
  fileTouchMap: Record<string, Record<string, boolean>>;
  checkpointA: string | null;
  checkpointB: string | null;
  comments: LineComment[];
  deletedCommentIds: Set<string>;
  verdict: ReviewVerdict | null;
  disableAutoResolve: boolean;
  summary: string;
  viewMode: 'split' | 'unified';
  sidebarOpen: boolean;
  drawerOpen: boolean;
  ready: boolean;
  loading: boolean;
  timelineLoading: boolean;
  csrfToken: string;
  info: ReviewInfo | null;
  activeCommentLine: { lineNum: number; lineType: 'old' | 'new'; content: string } | null;
}

export const appState = writable<AppState>({
  files: [],
	untrackedDirectories: [],
	listingTruncated: false,
	activeRepositoryKey: null,
	activeContextKey: null,
  agentMessage: '',
  selectedFile: null,
  viewedFileKeys: new Set(),
  currentDiff: null,
  comparisonSnapshotId: null,
  checkpoints: [],
  fileTouchMap: {},
  checkpointA: null,
  checkpointB: null,
  comments: [],
  deletedCommentIds: new Set(),
  verdict: null,
  disableAutoResolve: false,
  summary: '',
  viewMode: 'split',

  sidebarOpen: false,
  drawerOpen: false,
  ready: false,
  loading: false,
  timelineLoading: false,
  csrfToken: '',
  info: null,
  activeCommentLine: null,
});

export function resetReviewContext(repositoryKey?: string): void {
  appState.update(s => ({
    ...s,
    activeRepositoryKey: repositoryKey ?? s.activeRepositoryKey,
    selectedFile: null,
    viewedFileKeys: new Set(),
    currentDiff: null,
    comparisonSnapshotId: null,
    checkpointA: null,
    checkpointB: null,
    comments: [],
    deletedCommentIds: new Set(),
    verdict: null,
    disableAutoResolve: false,
    summary: '',
    drawerOpen: false,
    ready: false,
    loading: false,
    timelineLoading: false,
    activeCommentLine: null,
    untrackedDirectories: [],
    listingTruncated: false,
  }));
}

export function markFileViewed(fileKey: string): void {
  if (!fileKey) return;
  appState.update(s => {
    const viewedFileKeys = new Set(s.viewedFileKeys);
    viewedFileKeys.add(fileKey);
    return { ...s, viewedFileKeys };
  });
}

export function unmarkFileViewed(fileKey: string): void {
  if (!fileKey) return;
  appState.update(s => {
    const viewedFileKeys = new Set(s.viewedFileKeys);
    viewedFileKeys.delete(fileKey);
    return { ...s, viewedFileKeys };
  });
}
