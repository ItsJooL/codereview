import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { APIError, canonicalJSON, fetchDiff, fetchFiles, submitReview } from './api.ts';

test('fetchFiles returns the comparison snapshot with the file list', async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response(JSON.stringify({
    snapshot: { id: 'snapshot-a' },
    files: [],
  }), { status: 200, headers: { 'Content-Type': 'application/json' } });
  try {
    const result = await fetchFiles();
    assert.equal(result.snapshot.id, 'snapshot-a');
    assert.deepEqual(result.files, []);
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('fetchDiff uses the explicitly supplied snapshot', async () => {
  const originalFetch = globalThis.fetch;
  let requestedURL = '';
  globalThis.fetch = async input => {
    requestedURL = String(input);
    return new Response(JSON.stringify({ diff: { path: 'main.go', hunks: [] } }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };
  try {
    await fetchDiff('main.go', 'base', 'head', 'snapshot-b');
    assert.equal(new URL(requestedURL, 'http://localhost').searchParams.get('snapshot'), 'snapshot-b');
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('API failures preserve the server code and retryability', async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response(JSON.stringify({
    code: 'stale_snapshot',
    error: 'review context changed; reload before requesting a diff',
  }), { status: 409, headers: { 'Content-Type': 'application/json' } });
  try {
    await assert.rejects(
      fetchFiles(),
      error => error instanceof APIError && error.code === 'stale_snapshot' && error.status === 409 && !error.retryable,
    );
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('API requests convert a local deadline into a retryable timeout error', async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (_input, init) => new Promise((_resolve, reject) => {
    const signal = init?.signal;
    signal?.addEventListener('abort', () => reject(signal.reason), { once: true });
  });
  try {
    await assert.rejects(
      fetchFiles({ timeoutMs: 5 }),
      error => error instanceof APIError && error.code === 'request_timeout' && error.status === 408 && error.retryable,
    );
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('caller cancellation remains an abort and is not mislabeled as a timeout', async () => {
  const originalFetch = globalThis.fetch;
  const caller = new AbortController();
  globalThis.fetch = async (_input, init) => new Promise((_resolve, reject) => {
    const signal = init?.signal;
    signal?.addEventListener('abort', () => reject(signal.reason), { once: true });
  });
  try {
    const pending = fetchFiles({ signal: caller.signal, timeoutMs: 1_000 });
    caller.abort('superseded');
    await assert.rejects(pending, error => !(error instanceof APIError));
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('canonical submission JSON follows JSON.stringify omission and array-null semantics', () => {
  assert.equal(canonicalJSON({ anchor: undefined, content: 'review' }), '{"content":"review"}');
  assert.equal(canonicalJSON({ values: [undefined, 'review'] }), '{"values":[null,"review"]}');
});

test('submitReview hashes the JSON payload that is actually transmitted', async () => {
  const originalFetch = globalThis.fetch;
  let transmitted: Record<string, any> | undefined;
  globalThis.fetch = async (_input, init) => {
    const body = JSON.parse(String(init?.body)) as Record<string, any>;
    transmitted = body;
    return new Response(JSON.stringify({ submissionId: body.submissionId, submissionDigest: body.submissionDigest }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };
  try {
    await submitReview('COMMENTS_ONLY', 'summary', [{
      id: 'comment-1',
      fileKey: 'repo:file.md',
      filePath: 'file.md',
      lineNumber: 1,
      lineType: 'new',
      content: 'review',
      codeSnippet: 'line',
      checkpointSha: 'head',
      resolved: false,
      sessionId: '',
      anchor: undefined,
    }], 'csrf');
    assert.ok(transmitted);
    const { submissionDigest, ...payload } = transmitted;
    const bytes = await globalThis.crypto.subtle.digest('SHA-256', new globalThis.TextEncoder().encode(canonicalJSON(payload)));
    const expected = Array.from(new Uint8Array(bytes), byte => byte.toString(16).padStart(2, '0')).join('');
    assert.equal(submissionDigest, expected);
  } finally {
    globalThis.fetch = originalFetch;
  }
});
