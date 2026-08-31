import type { LineComment, ReviewVerdict } from './types';

function inline(value: string): string {
  return value.replace(/([\\`*_{}<>[\]])/g, '\\$1');
}

function fenceFor(value: string): string {
  const longest = Math.max(0, ...Array.from(value.matchAll(/`+/g), match => match[0].length));
  return '`'.repeat(Math.max(3, longest + 1));
}

export function reviewMarkdown(input: {
  verdict: ReviewVerdict | null;
  summary: string;
  comments: LineComment[];
  contextKey: string | null;
  checkpointA: string | null;
  checkpointB: string | null;
  agentMessage: string;
}): string {
  const lines = [
    '# Review', '',
    `**Verdict:** ${input.verdict ?? 'None'}`,
    `**Context:** ${inline(input.contextKey ?? 'unavailable')}`,
    `**Range:** ${inline(input.checkpointA ?? 'none')} → ${inline(input.checkpointB ?? 'none')}`,
  ];
  if (input.agentMessage) lines.push('', '## Agent context', '', inline(input.agentMessage));
  if (input.summary) lines.push('', '## Summary', '', inline(input.summary));
  if (input.comments.length > 0) {
    lines.push('', '## Comments', '');
    for (const comment of input.comments) {
      const state = comment.anchor?.reassociation === 'stale' || comment.anchor?.reassociation === 'ambiguous'
        ? 'Stale anchor' : comment.resolved ? 'Resolved' : 'Open';
      lines.push(`- [${state}] **${inline(comment.filePath)}:${comment.lineNumber}** (${comment.lineType}): ${inline(comment.content)}`);
      if (comment.anchor) lines.push(`  - Anchor: ${inline(comment.anchor.side)} · ${inline(comment.anchor.markdownBlockId ?? comment.anchor.hunkId ?? 'line')} · ${inline(comment.anchor.reassociation ?? 'exact')}`);
      if (comment.codeSnippet) {
        const fence = fenceFor(comment.codeSnippet);
        lines.push(`  ${fence}`, comment.codeSnippet, `  ${fence}`);
      }
    }
  }
  return `${lines.join('\n')}\n`;
}
