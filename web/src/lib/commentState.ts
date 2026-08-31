import type { CommentAnchor, LineComment } from './types';

export function getCommentsForLine(
  comments: LineComment[],
  filePath: string,
  lineNum: number | undefined,
  lineType: 'old' | 'new' | 'block',
): LineComment[] {
  if (lineNum === undefined) return [];
  return comments.filter(comment =>
    comment.filePath === filePath &&
    (comment.anchor?.lineNumber ?? comment.lineNumber) === lineNum &&
    (comment.anchor?.side ?? comment.lineType) === lineType,
  );
}

export function commentAnchorState(comment: LineComment): 'open' | 'resolved-manual' | 'resolved-auto' | 'stale-anchor' {
  if (comment.anchor?.reassociation === 'stale' || comment.anchor?.reassociation === 'ambiguous') return 'stale-anchor';
  if (comment.resolved) return comment.resolvedBy === 'auto' ? 'resolved-auto' : 'resolved-manual';
  return 'open';
}

export function commentAnchorID(anchor: Pick<CommentAnchor, 'fileKey' | 'side' | 'lineNumber'>): string {
  return `${anchor.fileKey}:${anchor.side}:${anchor.lineNumber}`;
}
