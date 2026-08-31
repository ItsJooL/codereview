// @ts-expect-error
import { appState } from './state.ts';
// @ts-expect-error
import * as api from './api.ts';
// @ts-expect-error
import { restoreCheckpointRange } from './draftState.ts';

export interface ReviewContextData {
  files: api.FilesResponse;
  checkpoints: api.CheckpointsResponse;
  session: api.ReviewSessionResponse;
  info: api.ReviewInfo;
  staleDraft?: 'context' | 'snapshot';
}

export interface InitialReviewContextData {
  files: api.FilesResponse;
  session: api.ReviewSessionResponse;
  info: api.ReviewInfo;
  staleDraft?: 'context' | 'snapshot';
}

export function normalizeReviewContext(
  files: api.FilesResponse,
  checkpoints: api.CheckpointsResponse,
  session: api.ReviewSessionResponse,
  info: api.ReviewInfo,
): ReviewContextData {
	const initial = normalizeInitialReviewContext(files, session, info);
	if (checkpoints.snapshot?.id && files.snapshot?.id && checkpoints.snapshot.id !== files.snapshot.id) {
		throw new Error('Review timeline changed while loading; reload to continue');
	}
	return { ...initial, checkpoints };
}

export function normalizeInitialReviewContext(
	files: api.FilesResponse,
	session: api.ReviewSessionResponse,
	info: api.ReviewInfo,
): InitialReviewContextData {
  if (files.contextKey && info.contextKey && files.contextKey !== info.contextKey) {
    throw new Error('Review context changed while loading; reload to continue');
  }
  if (files.snapshot?.id && info.snapshot?.id && files.snapshot.id !== info.snapshot.id) {
    throw new Error('Review snapshot changed while loading; reload to continue');
  }
  if (session.activeContextKey && info.contextKey && session.activeContextKey !== info.contextKey) {
    throw new Error('Review context changed while loading; reload to continue');
  }
  const snapshotId = files.snapshot?.id ?? info.snapshot?.id ?? '';
  const draft = session.draft;
  let staleDraft: ReviewContextData['staleDraft'];
  if (draft?.contextKey && info.contextKey && draft.contextKey !== info.contextKey) {
    staleDraft = 'context';
  } else if (draft?.snapshotId && snapshotId && draft.snapshotId !== snapshotId) {
    staleDraft = 'snapshot';
  }
  return {
    files,
    session: staleDraft ? { ...session, draft: undefined } : session,
    info,
    ...(staleDraft ? { staleDraft } : {}),
  };
}

export async function fetchInitialReviewContext(options?: api.RequestOptions): Promise<InitialReviewContextData> {
  const [files, session, info] = await Promise.all([
    api.fetchFiles(options),
    api.fetchSession(options),
    api.fetchInfo(options),
  ]);
  api.configureAPIRequestTimeout(info.requestTimeoutMs);
  return normalizeInitialReviewContext(files, session, info);
}

export async function fetchReviewTimeline(options?: api.RequestOptions): Promise<api.CheckpointsResponse> {
  return api.fetchCheckpoints(options);
}

export async function fetchReviewContext(options?: api.RequestOptions): Promise<ReviewContextData> {
  const [files, checkpoints, session, info] = await Promise.all([
    api.fetchFiles(options),
    api.fetchCheckpoints(options),
    api.fetchSession(options),
    api.fetchInfo(options),
  ]);
  api.configureAPIRequestTimeout(info.requestTimeoutMs);
  return normalizeReviewContext(files, checkpoints, session, info);
}

export function applyReviewContext(data: InitialReviewContextData | ReviewContextData): void {
  const { files, session, info } = data;
  api.configureAPIRequestTimeout(info.requestTimeoutMs);
  const snapshotId = files.snapshot?.id ?? info.snapshot?.id ?? '';
  const draft = session.draft;
  const checkpoints = 'checkpoints' in data ? data.checkpoints : undefined;
  const restored = checkpoints
    ? restoreCheckpointRange(checkpoints.checkpoints ?? [], draft?.checkpointA, draft?.checkpointB)
    : { a: null, b: null };
  appState.update(state => ({
    ...state,
    files: files.files ?? [],
	    untrackedDirectories: files.untrackedDirectories ?? [],
	    listingTruncated: files.listingTruncated ?? false,
    comparisonSnapshotId: snapshotId || null,
    checkpoints: checkpoints?.checkpoints ?? [],
    fileTouchMap: checkpoints?.fileTouchMap ?? {},
    csrfToken: info.csrfToken ?? '',
    info,
    activeRepositoryKey: info.repoKey ?? null,
    activeContextKey: info.contextKey ?? null,
    agentMessage: info.agentMessage ?? '',
    comments: draft?.comments ?? session.comments ?? [],
    deletedCommentIds: new Set(),
    verdict: draft?.verdict ?? session.verdict ?? null,
    summary: draft?.summary ?? session.summary ?? '',
    disableAutoResolve: draft?.disableAutoResolve ?? false,
    viewedFileKeys: new Set(Object.keys(draft?.reviewed ?? {})),
    checkpointA: restored.a,
    checkpointB: restored.b,
  }));
}

export function applyReviewTimeline(checkpoints: api.CheckpointsResponse, draft?: api.ReviewSessionResponse['draft']): void {
  const restored = restoreCheckpointRange(checkpoints.checkpoints ?? [], draft?.checkpointA, draft?.checkpointB);
  appState.update(state => ({
    ...state,
    checkpoints: checkpoints.checkpoints ?? [],
    fileTouchMap: checkpoints.fileTouchMap ?? {},
    checkpointA: restored.a,
    checkpointB: restored.b,
  }));
}
