export type ReviewVerdict = 'APPROVED' | 'NEEDS_CHANGES' | 'COMMENTS_ONLY' | 'CANCELLED';

export interface CommentAnchor {
  version: number;
  snapshotId: string;
  fileKey: string;
  side: 'old' | 'new' | 'block';
  lineNumber: number;
  hunkId?: string;
  surroundingHash?: string;
  blobHash?: string;
  markdownBlockId?: string;
  reassociation?: 'exact' | 'relocated' | 'stale' | 'ambiguous';
}

export interface LineComment {
  id: string;
  fileKey: string;
  filePath: string;
  repo?: string;
  lineNumber: number;
  lineType: 'old' | 'new' | 'block';
  content: string;
  codeSnippet: string;
  checkpointSha: string;
  resolved: boolean;
  resolvedBy?: 'auto' | 'manual';
  sessionId: string;
  commentedBlobHash?: string;
  anchor?: CommentAnchor;
}

export interface FileReviewState {
  lastReviewedSha: string;
  lastReviewedBlobHash: string;
  lastReviewedTimestamp: number;
  status: string;
}

export interface ReviewSession {
  id: string;
  timestamp: number;
  branch: string;
  baseRef: string;
  contextKey?: string;
  snapshotId?: string;
  headCommitSha: string;
  treeHash: string;
  verdict?: ReviewVerdict;
  summary?: string;
  files: Record<string, FileReviewState>;
  comments: LineComment[];
  iteration?: number;
  draft?: ReviewDraft;
}

export interface ReviewDraft {
	contextKey?: string;
	snapshotId?: string;
	revision?: number;
  verdict?: ReviewVerdict;
  summary?: string;
  checkpointA?: string;
  checkpointB?: string;
  reviewed?: Record<string, FileReviewState>;
	comments?: LineComment[];
	disableAutoResolve?: boolean;
}

export interface FileEntry {
  path: string;
  fileKey?: string;
  repo?: string;
  status: number;
  diffStat: { added: number; removed: number };
  isUpdated: boolean;
  lastReviewedSha?: string;
  isBinary?: boolean;
  binarySize?: number;
  isSubmodule?: boolean;
  isDirectory?: boolean;
}

export interface Checkpoint {
  sha: string;
  shortSha: string;
  message: string;
  author: string;
  date: string;
  isLatest: boolean;
}

export interface DiffLine {
  type: 'context' | 'added' | 'removed';
  oldNum?: number;
  newNum?: number;
  content: string;
}

export interface Hunk {
	 id: string;
  oldStart: number;
  oldCount: number;
  newStart: number;
  newCount: number;
  lines: DiffLine[];
  header: string;
}

export interface FileDiff {
	 snapshotId?: string;
	 contextLines?: number;
	 fullFile?: boolean;
	 truncated?: boolean;
  path: string;
  repo?: string;
  oldPath: string;
  status: number;
  isBinary: boolean;
  binarySize?: number;
  hunks: Hunk[];
}

export interface RepositoryInfo {
  key: string;
  root: string;
	 type: 'repository' | 'worktree' | 'submodule';
	parentKey?: string;
	relativePath: string;
	repositoryPath?: string;
  depth: number;
  isSubmodule: boolean;
  initialized: boolean;
  branch: string;
  headSha: string;
  isActive: boolean;
  isWorktree: boolean;
	 detached?: boolean;
	 dirty?: boolean;
	 stagedCount?: number;
	 unstagedCount?: number;
	 untrackedCount?: number;
	 unavailableReason?: string;
}

export interface DiscoveryReport {
  repoDepth: number;
  submoduleDepth: number;
  maxContexts: number;
  discoveredContexts: number;
  truncated: boolean;
  truncationReason?: string;
}

export interface RepositoryDiscoveryResponse {
  contexts: RepositoryInfo[];
  discovery: DiscoveryReport;
}

export interface SubmoduleDiff {
  path: string;
  repoKey: string;
  baseRecordedSha?: string;
  recordedSha: string;
  headSha?: string;
  snapshotId?: string;
  childSnapshotId?: string;
  initialized: boolean;
  dirty: boolean;
  unavailableReason?: string;
  files: FileEntry[];
  diffs: Record<string, FileDiff>;
  rawDiff?: string;
  untrackedDirectories?: string[];
  listingTruncated?: boolean;
  diffsDeferred?: boolean;
}
