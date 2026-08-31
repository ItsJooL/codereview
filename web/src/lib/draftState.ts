import type { FileEntry, FileReviewState } from './types';

export function reviewedFilesForViewedKeys(
  files: FileEntry[],
  viewedKeys: Set<string>,
  checkpointB: string | null,
  timestamp = Date.now(),
): Record<string, FileReviewState> {
  const reviewed: Record<string, FileReviewState> = {};
  for (const file of files) {
    const key = file.fileKey ?? file.path;
    if (!viewedKeys.has(key)) continue;
    reviewed[key] = {
      lastReviewedSha: checkpointB ?? '',
      lastReviewedBlobHash: '',
      lastReviewedTimestamp: timestamp,
      status: 'reviewed',
    };
  }
  return reviewed;
}

export function restoreCheckpointRange(
  checkpoints: { sha: string }[],
  draftA?: string,
  draftB?: string,
): { a: string | null; b: string | null } {
  if (!checkpoints || checkpoints.length === 0) {
    return { a: null, b: null };
  }
  if (checkpoints.length === 1) {
    return { a: checkpoints[0].sha, b: checkpoints[0].sha };
  }
  const valid = new Set(checkpoints.map(c => c.sha));
  const defaultA = checkpoints[0].sha;
  const defaultB = checkpoints[checkpoints.length - 1].sha;

  return {
    a: draftA && valid.has(draftA) ? draftA : defaultA,
    b: draftB && valid.has(draftB) ? draftB : defaultB,
  };
}
