import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { markdownTokenSourceLines } from './markdownAnchors.ts';

test('maps rendered Markdown token starts to original source lines', () => {
  const source = '# Title\n\nIntro\n\n- first\n- second\n\n```go\nfmt.Println(1)\n```\n';
  const tokens = [
    { type: 'heading', raw: '# Title' },
    { type: 'space', raw: '\n\n' },
    { type: 'paragraph', raw: 'Intro' },
    { type: 'space', raw: '\n\n' },
    { type: 'list', raw: '- first\n- second' },
    { type: 'space', raw: '\n\n' },
    { type: 'code', raw: '```go\nfmt.Println(1)\n```' },
  ];

  assert.deepEqual(markdownTokenSourceLines(source, tokens), [1, 3, 5, 8]);
});

test('maps extracted diff content through its original source line numbers', () => {
  const extracted = '# Title\n\nChanged paragraph';
  const sourceLineMap = [20, 21, 25];
  const tokens = [
    { type: 'heading', raw: '# Title' },
    { type: 'space', raw: '\n\n' },
    { type: 'paragraph', raw: 'Changed paragraph' },
  ];

  assert.deepEqual(markdownTokenSourceLines(extracted, tokens, sourceLineMap), [20, 25]);
});
