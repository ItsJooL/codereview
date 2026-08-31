import type { FileEntry, Checkpoint, ReviewSession, ReviewDraft, FileDiff, LineComment, ReviewVerdict, RepositoryDiscoveryResponse, SubmoduleDiff } from './types';

const BASE = '/api';
export const API_REQUEST_TIMEOUT_MS = 5 * 60_000;
let configuredAPIRequestTimeoutMs = readEmbeddedRequestTimeout();

function readEmbeddedRequestTimeout(): number {
  if (typeof document === 'undefined') return API_REQUEST_TIMEOUT_MS;
  const raw = document.querySelector('meta[name="code-review-request-timeout-ms"]')?.getAttribute('content');
  const value = raw ? Number(raw) : NaN;
  return Number.isFinite(value) && value > 0 ? value : API_REQUEST_TIMEOUT_MS;
}

export function configureAPIRequestTimeout(timeoutMs?: number): void {
  if (timeoutMs === undefined || !Number.isFinite(timeoutMs) || timeoutMs <= 0) return;
  configuredAPIRequestTimeoutMs = timeoutMs;
}

export interface RequestOptions {
  signal?: AbortSignal;
  timeoutMs?: number;
}

export interface ComparisonSnapshot {
  version: number;
  id: string;
  baseRef: string;
  baseSha: string;
  headSha: string;
  indexTree: string;
  workingState: string;
  headRef?: string;
  comparisonMode?: string;
  includeWorkingTree?: boolean;
}

export interface FilesResponse {
  contextKey?: string;
  snapshot: ComparisonSnapshot;
  files: FileEntry[];
  untrackedDirectories?: string[];
  listingTruncated?: boolean;
  requestedPathspecs?: string[];
  pathFilterEmpty?: boolean;
}

export class APIError extends Error {
  readonly status: number;
  readonly code: string | null;
  readonly retryable: boolean;
  readonly operation: string;

  constructor(message: string, details: { status: number; code?: string; operation: string }) {
    super(message);
    this.name = 'APIError';
    this.status = details.status;
    this.code = details.code ?? null;
    this.retryable = details.status === 408 || details.status === 429 || details.status >= 500;
    this.operation = details.operation;
  }
}

async function extractAPIError(res: Response, operation: string): Promise<APIError> {
  const text = await res.text().catch(() => '');
  if (!text) return new APIError(`HTTP ${res.status}`, { status: res.status, operation });
  const json = (() => {
    try {
      return JSON.parse(text);
    } catch {
      return null;
    }
  })();
  if (json && typeof json.error === 'string') {
    return new APIError(json.error, {
      status: res.status,
      code: typeof json.code === 'string' ? json.code : undefined,
      operation,
    });
  }
  return new APIError(text.trim() || `HTTP ${res.status}`, { status: res.status, operation });
}

async function fetchWithDeadline(input: Parameters<typeof fetch>[0], init: Parameters<typeof fetch>[1], options?: RequestOptions): Promise<Response> {
  const controller = new AbortController();
  let timedOut = false;
  let callerAborted = false;
  const timeoutMs = options?.timeoutMs ?? configuredAPIRequestTimeoutMs;
  const onCallerAbort = () => {
    callerAborted = true;
    controller.abort(options?.signal?.reason);
  };
  if (options?.signal) {
    if (options.signal.aborted) onCallerAbort();
    else options.signal.addEventListener('abort', onCallerAbort, { once: true });
  }
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort(new Error('The request exceeded its deadline'));
  }, timeoutMs);
  try {
    return await fetch(input, { ...init, signal: controller.signal });
  } catch (error) {
    if (timedOut && !callerAborted) {
      throw new APIError('The local Git operation timed out; reload the review context and retry.', {
        status: 408,
        code: 'request_timeout',
        operation: String(input),
      });
    }
    throw error;
  } finally {
    clearTimeout(timer);
    options?.signal?.removeEventListener('abort', onCallerAbort);
  }
}

async function fetchJSON<T>(path: string, options?: RequestOptions): Promise<T> {
  const res = await fetchWithDeadline(`${BASE}${path}`, {}, options);
  if (!res.ok) {
    throw await extractAPIError(res, path);
  }
  return res.json();
}

async function postJSON<T>(path: string, body: unknown, csrfToken: string, options?: RequestOptions): Promise<T> {
  const res = await fetchWithDeadline(`${BASE}${path}`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-CSRF-Token': csrfToken,
    },
    body: JSON.stringify(body),
  }, options);
  if (!res.ok) {
    throw await extractAPIError(res, path);
  }
  return res.json();
}

export interface CheckpointsResponse {
  checkpoints: Checkpoint[];
  fileTouchMap: Record<string, Record<string, boolean>>;
  snapshot?: ComparisonSnapshot;
}

export interface ReviewInfo {
  csrfToken: string;
  repoKey: string;
  contextKey: string;
  agentMessage?: string;
  branch?: string;
  effectiveBase?: string;
  root?: string;
  worktree?: boolean;
  submoduleCount?: number;
  worktreeCount?: number;
  snapshot?: ComparisonSnapshot;
  requestTimeoutMs?: number;
}

export type ReviewSessionResponse = ReviewSession & {
  activeContextKey?: string;
};

export async function fetchInfo(options?: RequestOptions): Promise<ReviewInfo> { return fetchJSON('/info', options); }

export async function fetchFiles(options?: RequestOptions): Promise<FilesResponse> {
  return fetchJSON<FilesResponse>('/files', options);
}

export async function fetchUntrackedDirectory(path: string, snapshotID: string, options?: RequestOptions): Promise<{ path: string; files: FileEntry[]; listingTruncated?: boolean }> {
  if (!snapshotID) throw new Error('No comparison snapshot is loaded; reload files before expanding a directory');
  return fetchJSON(`/untracked/${encodeURIComponent(path)}?snapshot=${encodeURIComponent(snapshotID)}`, options);
}

export async function fetchDiff(fileKey: string, a: string, b: string, snapshotID: string, context?: number, options?: RequestOptions): Promise<FileDiff> {
  let url = `/diff/${encodeURIComponent(fileKey)}?a=${encodeURIComponent(a)}&b=${encodeURIComponent(b)}`;
	if (!snapshotID) throw new Error('No comparison snapshot is loaded; reload files before requesting a diff');
	url += `&snapshot=${encodeURIComponent(snapshotID)}`;
  if (context !== undefined) {
    url += `&context=${context}`;
  }
  const response = await fetchJSON<{ diff: FileDiff }>(url, options);
  return response.diff;
}

export interface BinaryPreview {
  path: string;
  mime: string;
  data: string;
  size: number;
}

export async function fetchBinaryPreview(path: string, snapshotID: string, options?: RequestOptions): Promise<BinaryPreview> {
  if (!snapshotID) throw new Error('No comparison snapshot is loaded; reload files before requesting a preview');
  return fetchJSON(`/preview/${encodeURIComponent(path)}?snapshot=${encodeURIComponent(snapshotID)}`, options);
}

export async function fetchCheckpoints(options?: RequestOptions): Promise<CheckpointsResponse> {
  return fetchJSON('/checkpoints', options);
}

export async function fetchSession(options?: RequestOptions): Promise<ReviewSessionResponse> {
  return fetchJSON('/session', options);
}

export async function saveDraft(draft: ReviewDraft, csrfToken: string): Promise<void> {
  await postJSON('/draft', draft, csrfToken);
}

export async function fetchBranches(options?: RequestOptions): Promise<string[]> {
  return fetchJSON('/branches', options);
}

export interface SubmoduleInfo {
  path: string;
  sha: string;
  branch: string;
  initialized: boolean;
  isDirty?: boolean;
}

export interface WorktreeInfo {
  path: string;
  headSha: string;
  branch: string;
  isBare: boolean;
  isDetached: boolean;
	locked: boolean;
	prunable: boolean;
	dirty: boolean;
	stagedCount: number;
	unstagedCount: number;
	untrackedCount: number;
}

export async function fetchRepositories(options?: RequestOptions & { refresh?: boolean }): Promise<RepositoryDiscoveryResponse> {
	const query = options?.refresh ? '?refresh=1' : '';
	return fetchJSON(`/repositories${query}`, options);
}

export async function fetchRepositoryTree(options?: RequestOptions & { refresh?: boolean }): Promise<RepositoryDiscoveryResponse> {
	return fetchRepositories(options);
}

export async function fetchSubmodules(options?: RequestOptions): Promise<SubmoduleInfo[]> {
  return fetchJSON('/submodules', options);
}

export async function fetchSubmoduleDiff(path: string, snapshotID: string, options?: RequestOptions): Promise<SubmoduleDiff> {
  if (!snapshotID) throw new Error('No comparison snapshot is loaded; reload files before requesting a submodule diff');
  return fetchJSON(`/submodule-diff/${encodeURIComponent(path)}?snapshot=${encodeURIComponent(snapshotID)}`, options);
}

export async function fetchWorktrees(options?: RequestOptions): Promise<WorktreeInfo[]> {
  return fetchJSON('/worktrees', options);
}

export async function reloadBase(base: string, csrfToken: string, options?: RequestOptions): Promise<void> {
  await postJSON('/reload', { base }, csrfToken, options);
}

export async function submitReview(
  verdict: ReviewVerdict,
  summary: string,
  comments: LineComment[],
  csrfToken: string,
  options?: {
    contextKey?: string;
    snapshotId?: string;
    reviewedFiles?: Record<string, { lastReviewedSha: string; lastReviewedBlobHash: string; lastReviewedTimestamp: number; status: string }>;
    checkpointA?: string;
    checkpointB?: string;
    headCommitSha?: string;
    treeHash?: string;
    deletedCommentIds?: string[];
    disableAutoResolve?: boolean;
  }
): Promise<{ submissionId: string; submissionDigest: string }> {
  const payload: Record<string, unknown> = {
    verdict,
    summary,
    comments,
  };
  for (const [key, value] of Object.entries(options ?? {})) {
    if (value !== undefined && value !== false && !(Array.isArray(value) && value.length === 0) && !(typeof value === 'object' && value !== null && Object.keys(value).length === 0)) payload[key] = value;
  }
  const canonical = canonicalJSON(payload);
  const identity = pendingSubmission?.canonical === canonical ? pendingSubmission.identity : await createSubmissionIdentity(payload);
  pendingSubmission = { canonical, identity };
  return postJSON<{ submissionId: string; submissionDigest: string }>('/submit-review', { ...payload, submissionId: identity.id, submissionDigest: identity.digest }, csrfToken).then(result => {
    pendingSubmission = null;
    return result;
  });
}

let pendingSubmission: { canonical: string; identity: { id: string; digest: string } } | null = null;

export function canonicalJSON(value: unknown): string {

  if (Array.isArray(value)) return `[${value.map(item => item === undefined ? 'null' : canonicalJSON(item)).join(',')}]`;
  if (value && typeof value === 'object') {
    const record = value as Record<string, unknown>;
    return `{${Object.keys(record).filter(key => record[key] !== undefined).sort().map(key => `${JSON.stringify(key)}:${canonicalJSON(record[key])}`).join(',')}}`;
  }
  return JSON.stringify(value) ?? 'null';
}

export async function createSubmissionIdentity(payload: Record<string, unknown>): Promise<{ id: string; digest: string }> {
  const id = globalThis.crypto.randomUUID();
  const text = new globalThis.TextEncoder().encode(canonicalJSON({ ...payload, submissionId: id }));
  const digest = await globalThis.crypto.subtle.digest('SHA-256', text);
  return { id, digest: Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, '0')).join('') };
}

export function connectKeepalive(): EventSource {
  return new EventSource(`${BASE}/keepalive`);
}

export async function createWorktree(branch: string, path: string, csrfToken: string): Promise<WorktreeInfo[]> {
  return postJSON('/worktrees/create', { branch, path }, csrfToken);
}

export async function switchWorktree(path: string, csrfToken: string): Promise<{ status: string; key: string; root: string; branch: string; head: string; effectiveBase?: string }> {
  return postJSON('/worktrees/switch', { path }, csrfToken);
}

export async function switchRepository(path: string, csrfToken: string, key?: string): Promise<{ status: string; key: string; root: string; branch: string; head: string; effectiveBase?: string }> {
  return postJSON('/repositories/switch', { path, key }, csrfToken);
}

export async function removeWorktree(path: string, csrfToken: string): Promise<WorktreeInfo[]> {
  return postJSON('/worktrees/remove', { path }, csrfToken);
}
