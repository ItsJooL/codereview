<script lang="ts">
  import { appState } from '$lib/state';
  import { createComment, addCommentToState, updateCommentText, deleteCommentById } from '$lib/comments';
  import { commentAnchorState } from '$lib/commentState';
  import type { LineComment } from '$lib/types';
  import InlineComment from './InlineComment.svelte';
  import { highlightCode } from '$lib/highlight';
  import { markdownTokenSourceLines, type MarkdownTokenLike } from '$lib/markdownAnchors';
  import { ContextController } from '$lib/contextController';
  import { onDestroy, onMount } from 'svelte';

  export let oldContent: string = '';
  export let newContent: string = '';
  export let oldLineNumbers: number[] = [];
  export let newLineNumbers: number[] = [];
  export let filePath: string = '';

  interface RenderedBlock {
    id: string;
    ordinal: number;
    sourceLine: number;
    html: string;
    snippet: string;
  }

  let oldBlocks: RenderedBlock[] = [];
  let newBlocks: RenderedBlock[] = [];
  let isRendering = false;
	let renderedTruncated = false;
	let mermaidTruncated = false;
  let renderRoot: HTMLElement;
  const renderController = new ContextController();
	const MAX_RENDERED_BLOCKS = 1_000;
	const MAX_MERMAID_DIAGRAMS = 20;

  let commentingSide: 'old' | 'new' | null = null;
  let commentingBlockId: string | null = null;
  let commentingSnippet = '';

  const sanitizeConfig = {
    ALLOWED_TAGS: [
      'h1', 'h2', 'h3', 'h4', 'h5', 'h6',
      'p', 'br', 'hr',
      'strong', 'em', 'b', 'i', 'u', 's', 'del', 'ins',
      'a',
      'ul', 'ol', 'li',
      'table', 'thead', 'tbody', 'tr', 'th', 'td',
      'pre', 'code', 'blockquote',
      'div', 'span',
      'details', 'summary',
      'svg', 'g', 'path', 'line', 'polyline', 'polygon', 'rect', 'circle',
      'ellipse', 'text', 'tspan', 'defs', 'marker', 'use', 'clippath', 'mask',
      'pattern', 'lineargradient', 'radialgradient', 'stop', 'title', 'desc',
    ],
    ALLOWED_ATTR: [
      'href', 'title', 'class', 'id',
      'target', 'rel',
      'aria-label', 'aria-hidden',
      'viewBox', 'xmlns', 'fill', 'stroke', 'stroke-width', 'stroke-linecap',
      'stroke-linejoin', 'd', 'x', 'y', 'x1', 'x2', 'y1', 'y2', 'cx', 'cy',
      'r', 'rx', 'ry', 'width', 'height', 'points', 'transform', 'marker-end',
    ],
    ALLOW_DATA_ATTR: false,

    ALLOWED_URI_REGEXP: /^(?:(?:https?|mailto):|#)/i,
  };

  type Mermaid = typeof import('mermaid').default;
  type Purifier = typeof import('dompurify').default;
  let mermaid: Mermaid | null = null;
  let purifier: Purifier | null = null;

  async function getPurifier(): Promise<Purifier> {
    if (!purifier) {
      const module = await import('dompurify');
      purifier = module.default;
    }
    return purifier;
  }

  let mermaidId = 0;
  function initMermaid() {
    if (!mermaid) return;
    const isDark = typeof document !== 'undefined' && document.documentElement.getAttribute('data-theme') === 'dark';
    mermaid.initialize({
      startOnLoad: false,
      theme: isDark ? 'dark' : 'default',
      securityLevel: 'strict',
    });
  }

  async function createMarked() {
    const [{ Marked }, { markedHighlight }] = await Promise.all([
      import('marked'),
      import('marked-highlight'),
    ]);
    return new Marked(
      markedHighlight({
        async: true,
        langPrefix: 'hljs language-',
        async highlight(code: string, lang: string) {
          if (lang === 'mermaid') {
            return `<div class="mermaid-placeholder" data-mermaid="${encodeURIComponent(code)}">${escapeHtml(code)}</div>`;
          }
          return await highlightCode(code, lang || 'text');
        }
      })
    );
  }

  function escapeHtml(text: string): string {
    return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  }

  async function sanitize(html: string): Promise<string> {
    const instance = await getPurifier();
    return instance.sanitize(html, sanitizeConfig) as string;
  }

  async function renderMermaidDiagrams(container: HTMLElement, generation: number) {
    const placeholders = container.querySelectorAll('.mermaid-placeholder');
    if (placeholders.length === 0) return;
		if (placeholders.length > MAX_MERMAID_DIAGRAMS) mermaidTruncated = true;
    if (!mermaid) {
      const module = await import('mermaid');
      mermaid = module.default;
    }
		for (const el of Array.from(placeholders).slice(0, MAX_MERMAID_DIAGRAMS)) {
		if (!renderController.accepts(generation) || !el.isConnected) return;
      const code = decodeURIComponent(el.getAttribute('data-mermaid') || '');
      if (!code) continue;
      try {
        initMermaid();
        mermaidId++;
        const { svg } = await mermaid.render(`mermaid-${mermaidId}`, code);
        const cleanSvg = await sanitize(svg);
		if (!renderController.accepts(generation) || !el.isConnected) return;
        (el as HTMLElement).outerHTML = `<div class="mermaid-diagram">${cleanSvg}</div>`;
      } catch (e) {
		if (!renderController.accepts(generation) || !el.isConnected) return;
        console.error('Mermaid render error:', e);
        (el as HTMLElement).classList.add('mermaid-error');
      }
    }
  }

  function extractBlocks(html: string, sourceLines: number[] = []): RenderedBlock[] {
    if (!html) return [];
    if (typeof DOMParser === 'undefined') {
      return [{ id: stableBlockID(html, 0), ordinal: 0, sourceLine: sourceLines[0] ?? 1, html, snippet: '' }];
    }
    const parser = new DOMParser();
    const doc = parser.parseFromString(`<div>${html}</div>`, 'text/html');
    const container = doc.body.firstElementChild;
    if (!container || container.children.length === 0) {
      return html.trim() ? [{ id: stableBlockID(html, 0), ordinal: 0, sourceLine: sourceLines[0] ?? 1, html, snippet: '' }] : [];
    }
    const blocks: RenderedBlock[] = [];
    for (let i = 0; i < container.children.length; i++) {
      const child = container.children[i];
      const textSnippet = child.textContent?.trim().slice(0, 80) || '';
      blocks.push({
        id: stableBlockID(child.textContent || child.outerHTML, i),
        ordinal: i,
        sourceLine: sourceLines[i] ?? i + 1,
        html: child.outerHTML,
        snippet: textSnippet,
      });
    }
    return blocks;
  }

	function boundedBlocks(blocks: RenderedBlock[]): RenderedBlock[] {
		if (blocks.length > MAX_RENDERED_BLOCKS) {
			renderedTruncated = true;
			return blocks.slice(0, MAX_RENDERED_BLOCKS);
		}
		return blocks;
	}

  function stableBlockID(text: string, occurrence: number): string {
    let hash = 2166136261;
    for (let i = 0; i < text.length; i++) hash = Math.imul(hash ^ text.charCodeAt(i), 16777619);
    return `block-${(hash >>> 0).toString(36)}-${occurrence}`;
  }

  function blockAnchorID(side: 'old' | 'new', block: RenderedBlock): string {
    return `${side}:${block.id}`;
  }

  async function renderContent() {
		const request = renderController.begin();
    if (!oldContent && !newContent) {
      oldBlocks = [];
      newBlocks = [];
		isRendering = false;
		renderedTruncated = false;
		mermaidTruncated = false;
      return;
    }

    isRendering = true;
		renderedTruncated = false;
		mermaidTruncated = false;
    try {
      const marked = await createMarked();
      const oldTokens = oldContent ? marked.lexer(oldContent) as MarkdownTokenLike[] : [];
      const newTokens = newContent ? marked.lexer(newContent) as MarkdownTokenLike[] : [];
      const oldSourceLines = markdownTokenSourceLines(oldContent, oldTokens, oldLineNumbers);
      const newSourceLines = markdownTokenSourceLines(newContent, newTokens, newLineNumbers);
      const rawOld = oldContent ? await marked.parse(oldContent) : '<p class="empty">No previous version</p>';
      const rawNew = newContent ? await marked.parse(newContent) : '<p class="empty">No content</p>';
      const oldHtml = await sanitize(rawOld);
      const newHtml = await sanitize(rawNew);
		if (!renderController.accepts(request.generation)) return;
		oldBlocks = boundedBlocks(extractBlocks(oldHtml, oldSourceLines));
		newBlocks = boundedBlocks(extractBlocks(newHtml, newSourceLines));
    } catch (e) {
		if (!renderController.accepts(request.generation)) return;
      console.error('Markdown render error:', e);
      oldBlocks = [{ id: 'error-old', ordinal: 0, sourceLine: 1, html: '<p>Error rendering markdown</p>', snippet: '' }];
      newBlocks = [{ id: 'error-new', ordinal: 0, sourceLine: 1, html: '<p>Error rendering markdown</p>', snippet: '' }];
    }
		if (!renderController.accepts(request.generation)) return;
    isRendering = false;
    renderController.succeed(request.generation);

    setTimeout(async () => {
		if (!renderController.accepts(request.generation)) return;
      const oldEl = renderRoot?.querySelector('.old-body');
      const newEl = renderRoot?.querySelector('.new-body');
		if (oldEl) await renderMermaidDiagrams(oldEl as HTMLElement, request.generation);
		if (newEl) await renderMermaidDiagrams(newEl as HTMLElement, request.generation);
    }, 50);
  }

  function commentsForBlock(comments: LineComment[], block: RenderedBlock, side: 'old' | 'new'): LineComment[] {
    const currentFile = filePath || $appState.selectedFile || '';
    return comments.filter(c =>
      c.filePath === currentFile &&
      c.lineType === 'block' &&
      (c.anchor?.side ?? 'new') === side &&
      (c.anchor?.markdownBlockId === blockAnchorID(side, block) || (!c.anchor?.markdownBlockId && c.lineNumber === block.ordinal + 1))
    );
  }

  function startComment(side: 'old' | 'new', blockId: string, snippet: string) {
    commentingSide = side;
    commentingBlockId = `${side}:${blockId}`;
    commentingSnippet = snippet;
  }

  function cancelComment() {
    commentingSide = null;
    commentingBlockId = null;
    commentingSnippet = '';
  }

  function saveComment(text: string) {
    if (!text.trim()) return;
    const currentFile = filePath || $appState.selectedFile || '';
    if (!currentFile || commentingBlockId === null) return;
    const blockID = commentingBlockId.replace(/^(old|new):/, '');
    const block = (commentingSide === 'old' ? oldBlocks : newBlocks).find(candidate => candidate.id === blockID);
    if (!block) return;
    const blockNumber = block.sourceLine;
    const prefix = commentingSide === 'old' ? '[Old] ' : '';
    const comment = createComment(
      currentFile,
      blockNumber,
      'block',
      text,
      prefix + commentingSnippet,
      { snapshotId: $appState.comparisonSnapshotId ?? '', side: commentingSide ?? 'new', lineNumber: blockNumber, markdownBlockId: blockAnchorID(commentingSide ?? 'new', block) },
    );
    addCommentToState(comment);
    cancelComment();
  }

  function handleUpdateComment(commentId: string, newText: string) {
    updateCommentText(commentId, newText);
  }

  function handleDeleteComment(commentId: string) {
    deleteCommentById(commentId);
  }

  let lastOld = '';
  let lastNew = '';
	let lastOldLineNumbers: number[] = [];
	let lastNewLineNumbers: number[] = [];
	$: if (oldContent !== lastOld || newContent !== lastNew || oldLineNumbers !== lastOldLineNumbers || newLineNumbers !== lastNewLineNumbers) {
    lastOld = oldContent;
    lastNew = newContent;
    lastOldLineNumbers = oldLineNumbers;
    lastNewLineNumbers = newLineNumbers;
    renderContent();
  }

  onMount(() => {
    const observer = new MutationObserver(mutations => {
      if (mutations.some(mutation => mutation.attributeName === 'data-theme')) {
        void renderContent();
      }
    });
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    return () => observer.disconnect();
  });

	onDestroy(() => renderController.dispose());
</script>

<div class="rendered-diff" bind:this={renderRoot} data-file-path={filePath}>
  <div class="rendered-toolbar">
    <span class="toolbar-info">Rendered Markdown</span>
  </div>
	{#if renderedTruncated || mermaidTruncated}
		<div class="render-limit-notice" role="status">Rendered Markdown reached the review limit. Use Code view to inspect remaining blocks or diagrams.</div>
	{/if}

  {#if isRendering}
    <div class="loading">Rendering markdown...</div>
  {:else}
    <div class="rendered-content-wrapper">

      <div class="rendered-side">
        <div class="side-header">Old Version</div>
        <div class="markdown-body old-body">
          {#each oldBlocks as block (block.id)}
            <div class="block-wrapper" data-anchor-id={blockAnchorID('old', block)} data-block-id={block.ordinal + 1} data-source-line={block.sourceLine}>
              <div class="block-content">
                {@html block.html}
              </div>
              <button
                type="button"
                class="block-comment-trigger"
                onclick={() => startComment('old', block.id, block.snippet)}
                title="Comment on this block"
                aria-label="Comment on old Markdown block at line {block.sourceLine}"
              >
                +
              </button>
              {#if commentsForBlock($appState.comments, block, 'old').length > 0}
                <div class="block-comments">
                  {#each commentsForBlock($appState.comments, block, 'old') as comment (comment.id)}
                    <InlineComment
                      initialText={comment.content}
                      mode="display"
                      onSave={(text) => handleUpdateComment(comment.id, text)}
                      onCancel={() => {}}
                      onDelete={() => handleDeleteComment(comment.id)}
                      status={commentAnchorState(comment)}
                    />
                  {/each}
                </div>
              {/if}
              {#if commentingSide === 'old' && commentingBlockId === blockAnchorID('old', block)}
                <div class="block-comment-editor">
                  <InlineComment onSave={saveComment} onCancel={cancelComment} />
                </div>
              {/if}
            </div>
          {/each}
        </div>
      </div>

      <div class="rendered-side">
        <div class="side-header">New Version</div>
        <div class="markdown-body new-body">
          {#each newBlocks as block (block.id)}
            <div class="block-wrapper" data-anchor-id={blockAnchorID('new', block)} data-block-id={block.ordinal + 1} data-source-line={block.sourceLine}>
              <div class="block-content">
                {@html block.html}
              </div>
              <button
                type="button"
                class="block-comment-trigger"
                onclick={() => startComment('new', block.id, block.snippet)}
                title="Comment on this block"
                aria-label="Comment on Markdown block at line {block.sourceLine}"
              >
                +
              </button>
              {#if commentsForBlock($appState.comments, block, 'new').length > 0}
                <div class="block-comments">
                  {#each commentsForBlock($appState.comments, block, 'new') as comment (comment.id)}
                    <InlineComment
                      initialText={comment.content}
                      mode="display"
                      onSave={(text) => handleUpdateComment(comment.id, text)}
                      onCancel={() => {}}
                      onDelete={() => handleDeleteComment(comment.id)}
                      status={commentAnchorState(comment)}
                    />
                  {/each}
                </div>
              {/if}
              {#if commentingSide === 'new' && commentingBlockId === blockAnchorID('new', block)}
                <div class="block-comment-editor">
                  <InlineComment onSave={saveComment} onCancel={cancelComment} />
                </div>
              {/if}
            </div>
          {/each}
        </div>
      </div>
    </div>
  {/if}
</div>

<style>
  .rendered-diff {
    flex: 1;
    overflow: auto;
    font-family: var(--font-sans);
    font-size: 14px;
    line-height: 1.6;
    display: flex;
    flex-direction: column;
  }

  .rendered-toolbar {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 6px 12px;
    background: var(--color-bg);
    border-bottom: 1px solid var(--color-border);
  }

  .toolbar-info {
    font-size: 11px;
    color: var(--color-text-muted);
    text-transform: uppercase;
    letter-spacing: 0.5px;
  }

  .loading {
    padding: 40px;
    text-align: center;
    color: var(--color-text-muted);
  }

  .rendered-content-wrapper {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 1px;
    background: var(--color-border);
    flex: 1;
    overflow: auto;
  }

  .rendered-side {
    background: var(--color-surface);
    overflow: auto;
    display: flex;
    flex-direction: column;
  }

  .side-header {
    padding: 8px 12px;
    font-size: 11px;
    font-weight: 600;
    color: var(--color-text-muted);
    text-transform: uppercase;
    letter-spacing: 0.5px;
    border-bottom: 1px solid var(--color-border);
    background: var(--color-bg);
    position: sticky;
    top: 0;
    z-index: 1;
  }

  .markdown-body {
    padding: 16px;
    flex: 1;
  }

  .block-wrapper {
    position: relative;
    padding: 4px 6px;
    margin: 2px 0;
    border-radius: 4px;
    transition: background 0.15s;
  }

  .block-wrapper:hover {
    background: var(--color-surface-hover);
  }

  .block-comment-trigger {
    position: absolute;
    top: 4px;
    right: 4px;
    opacity: 0;
    width: 22px;
    height: 22px;
    border-radius: 4px;
    border: 1px solid var(--color-border);
    background: var(--color-surface);
    color: var(--color-text-muted);
    cursor: pointer;
    display: flex;
    align-items: center;
    justify-content: center;
    font-size: 14px;
    font-weight: 600;
    line-height: 1;
    transition: opacity 0.15s, color 0.15s, border-color 0.15s, background 0.15s;
    z-index: 2;
  }

  .block-wrapper:hover .block-comment-trigger,
  .block-comment-trigger:focus-visible {
    opacity: 1;
  }

  .block-comment-trigger:hover {
    color: var(--color-primary);
    border-color: var(--color-primary);
    background: var(--color-primary-50);
  }

  .block-comments {
    margin-top: 8px;
    padding: 4px 0;
  }

  .block-comment-editor {
    margin-top: 8px;
    padding: 4px 0;
  }

  .markdown-body :global(h1) { font-size: 24px; font-weight: 700; margin: 24px 0 12px; border-bottom: 1px solid var(--color-border); padding-bottom: 8px; }
  .markdown-body :global(h2) { font-size: 20px; font-weight: 600; margin: 20px 0 10px; }
  .markdown-body :global(h3) { font-size: 16px; font-weight: 600; margin: 16px 0 8px; }
  .markdown-body :global(h4) { font-size: 14px; font-weight: 600; margin: 12px 0 6px; }
  .markdown-body :global(p) { margin: 8px 0; }
  .markdown-body :global(strong) { font-weight: 600; }
  .markdown-body :global(em) { font-style: italic; }
  .markdown-body :global(a) { color: var(--color-primary-light); text-decoration: none; }
  .markdown-body :global(a:hover) { text-decoration: underline; }

  .markdown-body :global(code) {
    font-family: var(--font-mono);
    font-size: 13px;
    background: var(--color-bg);
    padding: 2px 5px;
    border-radius: 3px;
    border: 1px solid var(--color-border);
  }

  .markdown-body :global(pre) {
    background: var(--color-bg);
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    padding: 12px;
    overflow-x: auto;
    margin: 12px 0;
  }

  .markdown-body :global(pre code) {
    background: none;
    border: none;
    padding: 0;
  }

  .markdown-body :global(blockquote) {
    border-left: 3px solid var(--color-primary-light);
    padding-left: 16px;
    margin: 12px 0;
    color: var(--color-text-muted);
  }

  .markdown-body :global(ul), .markdown-body :global(ol) {
    padding-left: 24px;
    margin: 8px 0;
  }

  .markdown-body :global(li) { margin: 4px 0; }

  .markdown-body :global(table) {
    border-collapse: collapse;
    width: 100%;
    margin: 12px 0;
    font-size: 13px;
    border: 1px solid var(--color-border);
  }

  .markdown-body :global(th), .markdown-body :global(td) {
    border: 1px solid var(--color-border);
    padding: 8px 12px;
    text-align: left;
  }

  .markdown-body :global(th) {
    background: var(--color-bg);
    font-weight: 600;
  }

  .markdown-body :global(tr:nth-child(even)) { background: var(--color-surface-hover); }

  .markdown-body :global(hr) {
    border: none;
    border-top: 1px solid var(--color-border);
    margin: 20px 0;
  }

  .markdown-body :global(img) {
    max-width: 100%;
    height: auto;
    border-radius: var(--color-radius);
  }

  .markdown-body :global(.empty) {
    color: var(--color-text-muted);
    font-style: italic;
    padding: 20px;
  }

  .markdown-body :global(.mermaid-diagram) {
    margin: 16px 0;
    text-align: center;
    overflow-x: auto;
  }

  .markdown-body :global(.mermaid-diagram svg) {
    max-width: 100%;
    height: auto;
  }

  .markdown-body :global(.mermaid-placeholder) {
    background: var(--color-bg);
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    padding: 12px;
    font-family: var(--font-mono);
    font-size: 12px;
    white-space: pre-wrap;
    overflow-x: auto;
  }

  .markdown-body :global(.mermaid-error) {
    background: var(--color-removed-bg);
    border: 1px solid var(--color-needs-change);
    color: var(--color-needs-change);
  }

  :global(.line-highlight) {
    animation: block-highlight-flash 2s ease-out;
  }

  @keyframes block-highlight-flash {
    0% { background-color: var(--color-primary-100); }
    100% { background-color: transparent; }
  }
</style>
