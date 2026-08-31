import type { CommentAnchor, LineComment } from './types';
import { get } from 'svelte/store';
import { appState } from './state';
import { scopedFileKey } from './repositoryState';
import { scheduleDraftSave } from './draft';
export { commentAnchorID, commentAnchorState, getCommentsForLine } from './commentState';

export function createComment(
  filePath: string,
  lineNum: number,
  lineType: 'old' | 'new' | 'block',
  content: string,
  codeSnippet: string,
  anchor?: Partial<CommentAnchor>,
): LineComment {
  const state = get(appState);
  const repositoryKey = state.activeRepositoryKey ?? 'repo:unknown';
  return {
    id: `cmt-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
    fileKey: scopedFileKey(repositoryKey, filePath),
    filePath,
    repo: repositoryKey,
    lineNumber: lineNum,
    lineType,
    content,
    codeSnippet,
    checkpointSha: state.checkpointB ?? '',
    resolved: false,
    sessionId: '',
    anchor: anchor ? {
      version: anchor.version ?? 1,
      snapshotId: anchor.snapshotId ?? '',
      fileKey: anchor.fileKey ?? scopedFileKey(repositoryKey, filePath),
      side: anchor.side ?? lineType,
      lineNumber: anchor.lineNumber ?? lineNum,
      hunkId: anchor.hunkId,
      surroundingHash: anchor.surroundingHash,
      blobHash: anchor.blobHash,
      markdownBlockId: anchor.markdownBlockId,
      reassociation: anchor.reassociation ?? 'exact',
    } : undefined,
  };
}

export function addCommentToState(comment: LineComment): void {
  appState.update(s => ({
    ...s,
    comments: [...s.comments, comment],
  }));

  scheduleDraftSave(true);
}

export function saveNewComment(
  activeCommentLine: { lineNum: number; lineType: 'old' | 'new'; content: string },
  selectedFile: string,
  text: string
): void {
  const comment = createComment(
    selectedFile,
    activeCommentLine.lineNum,
    activeCommentLine.lineType,
    text,
    activeCommentLine.content
  );
  addCommentToState(comment);
}

export function updateCommentText(commentId: string, newText: string): void {
  appState.update(s => ({
    ...s,
    comments: s.comments.map(c =>
      c.id === commentId ? { ...c, content: newText } : c
    ),
  }));
  scheduleDraftSave(true);
}

export function resolveComment(commentId: string, resolvedBy: 'auto' | 'manual' = 'manual'): void {
  appState.update(s => ({
    ...s,
    comments: s.comments.map(c =>
      c.id === commentId ? { ...c, resolved: true, resolvedBy } : c
    ),
  }));
  scheduleDraftSave(true);
}

export function deleteCommentById(commentId: string): void {
  appState.update(s => {
    const newDeleted = new Set(s.deletedCommentIds);
    newDeleted.add(commentId);
    return {
      ...s,
      comments: s.comments.filter(c => c.id !== commentId),
      deletedCommentIds: newDeleted,
    };
  });
  scheduleDraftSave(true);
}

export function restoreComment(comment: LineComment): void {
  appState.update(s => {
    if (s.comments.some(existing => existing.id === comment.id)) return s;
    const deletedCommentIds = new Set(s.deletedCommentIds);
    deletedCommentIds.delete(comment.id);
    return { ...s, comments: [...s.comments, comment], deletedCommentIds };
  });
  scheduleDraftSave(true);
}

export function loadExistingComments(existingComments: LineComment[]): void {
  appState.update(s => ({
    ...s,
    comments: existingComments,
    deletedCommentIds: new Set(),
  }));
}
