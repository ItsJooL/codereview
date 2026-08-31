import hljs from 'highlight.js/lib/core';
import type { LanguageFn } from 'highlight.js';

const languageLoaders: Record<string, () => Promise<{ default: LanguageFn }>> = {
  javascript: () => import('highlight.js/lib/languages/javascript'),
  typescript: () => import('highlight.js/lib/languages/typescript'),
  go: () => import('highlight.js/lib/languages/go'),
  python: () => import('highlight.js/lib/languages/python'),
  rust: () => import('highlight.js/lib/languages/rust'),
  java: () => import('highlight.js/lib/languages/java'),
  html: () => import('highlight.js/lib/languages/xml'),
  css: () => import('highlight.js/lib/languages/css'),
  json: () => import('highlight.js/lib/languages/json'),
  yaml: () => import('highlight.js/lib/languages/yaml'),
  markdown: () => import('highlight.js/lib/languages/markdown'),
  bash: () => import('highlight.js/lib/languages/bash'),
  sql: () => import('highlight.js/lib/languages/sql'),
  toml: () => import('highlight.js/lib/languages/ini'),
  svelte: () => import('highlight.js/lib/languages/xml'),
};
const languagePromises = new Map<string, Promise<void>>();
const MAX_HIGHLIGHT_CHARACTERS = 32_768;

async function ensureLanguage(lang: string): Promise<void> {
  if (hljs.getLanguage(lang)) return;
  const loader = languageLoaders[lang];
  if (!loader) return;
  let promise = languagePromises.get(lang);
  if (!promise) {
    promise = loader().then(module => {
      hljs.registerLanguage(lang, module.default);
    });
    languagePromises.set(lang, promise);
  }
  await promise;
}

export async function highlightCode(code: string, lang: string): Promise<string> {
	if (code.length > MAX_HIGHLIGHT_CHARACTERS) return escapeHtml(code);
  try {
    await ensureLanguage(lang);
    const useLang = hljs.getLanguage(lang) ? lang : 'plaintext';
    return hljs.highlight(code, { language: useLang, ignoreIllegals: true }).value;
  } catch {
    return `<code>${escapeHtml(code)}</code>`;
  }
}

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

export function detectLanguage(filePath: string): string {
  const ext = filePath.split('.').pop()?.toLowerCase() || '';
  const langMap: Record<string, string> = {
    'js': 'javascript',
    'jsx': 'javascript',
    'ts': 'typescript',
    'tsx': 'typescript',
    'go': 'go',
    'py': 'python',
    'rs': 'rust',
    'java': 'java',
    'html': 'html',
    'css': 'css',
    'json': 'json',
    'yaml': 'yaml',
    'yml': 'yaml',
    'md': 'markdown',
    'sh': 'bash',
    'sql': 'sql',
    'toml': 'toml',
    'svelte': 'svelte',
    'mdx': 'markdown',
  };
  return langMap[ext] || 'text';
}
