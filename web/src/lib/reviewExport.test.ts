import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { reviewMarkdown } from './reviewExport.ts';

test('review export escapes Markdown values and preserves code fences safely', () => {
  const markdown = reviewMarkdown({
    verdict: 'COMMENTS_ONLY', summary: 'Use `value` <carefully>', contextKey: 'repo:*', checkpointA: 'a', checkpointB: 'b', agentMessage: 'agent <note>',
    comments: [{ id: '1', fileKey: 'repo:file.md', filePath: 'file*.md', lineNumber: 4, lineType: 'block', content: 'fix `this`', codeSnippet: '```code```', checkpointSha: 'b', resolved: false, sessionId: 's', anchor: { version: 1, snapshotId: 'snap', fileKey: 'repo:file.md', side: 'block', lineNumber: 4, markdownBlockId: 'new:block-1', reassociation: 'exact' } }],
  });
  assert.match(markdown, /file\\\*\.md/);
  assert.match(markdown, /Use \\`value\\` \\<carefully\\>/);
  assert.match(markdown, / {2}````\n```code```\n {2}````/);
  assert.match(markdown, /Anchor: block · new:block-1 · exact/);
});
