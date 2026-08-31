

export interface TokenDiff {
  text: string;
  type: 'context' | 'added' | 'removed';
}

const MAX_LCS_TOKENS = 2000;
const MAX_TOKEN_DIFF_CHARACTERS = 32_768;

export function computeTokenDiff(oldText: string, newText: string): { oldTokens: TokenDiff[]; newTokens: TokenDiff[] } {
	if (oldText.length > MAX_TOKEN_DIFF_CHARACTERS || newText.length > MAX_TOKEN_DIFF_CHARACTERS) {
		return {
			oldTokens: [{ text: oldText, type: 'removed' }],
			newTokens: [{ text: newText, type: 'added' }],
		};
	}
  const oldWords = splitTokens(oldText);
  const newWords = splitTokens(newText);

  if (oldWords.length > MAX_LCS_TOKENS || newWords.length > MAX_LCS_TOKENS) {
    return {
      oldTokens: oldWords.map(text => ({ text, type: 'removed' })),
      newTokens: newWords.map(text => ({ text, type: 'added' })),
    };
  }

  const lcs = lcsTokens(oldWords, newWords);

  const oldTokens: TokenDiff[] = [];
  const newTokens: TokenDiff[] = [];

  let oi = 0, ni = 0, li = 0;

  while (oi < oldWords.length || ni < newWords.length) {
    if (
      li < lcs.length &&
      oi < oldWords.length && oldWords[oi] === lcs[li] &&
      ni < newWords.length && newWords[ni] === lcs[li]
    ) {
      oldTokens.push({ text: oldWords[oi], type: 'context' });
      newTokens.push({ text: newWords[ni], type: 'context' });
      oi++;
      ni++;
      li++;
    } else if (oi < oldWords.length && (li >= lcs.length || oldWords[oi] !== lcs[li])) {
      oldTokens.push({ text: oldWords[oi], type: 'removed' });
      oi++;
    } else if (ni < newWords.length) {
      newTokens.push({ text: newWords[ni], type: 'added' });
      ni++;
    }
  }

  return { oldTokens, newTokens };
}

function splitTokens(text: string): string[] {
  const tokens: string[] = [];
  let current = '';
  for (const char of text) {
    if (/\s/.test(char)) {
      if (current) tokens.push(current);
      tokens.push(char);
      current = '';
    } else {
      current += char;
    }
  }
  if (current) tokens.push(current);
  return tokens;
}

function lcsTokens(a: string[], b: string[]): string[] {
  const m = a.length;
  const n = b.length;
  const dp: number[][] = Array.from({ length: m + 1 }, () => Array(n + 1).fill(0));

  for (let i = 1; i <= m; i++) {
    for (let j = 1; j <= n; j++) {
      if (a[i - 1] === b[j - 1]) {
        dp[i][j] = dp[i - 1][j - 1] + 1;
      } else {
        dp[i][j] = Math.max(dp[i - 1][j], dp[i][j - 1]);
      }
    }
  }

  const result: string[] = [];
  let i = m, j = n;
  while (i > 0 && j > 0) {
    if (a[i - 1] === b[j - 1]) {
      result.unshift(a[i - 1]);
      i--;
      j--;
    } else if (dp[i - 1][j] > dp[i][j - 1]) {
      i--;
    } else {
      j--;
    }
  }
  return result;
}

export function renderTokenDiffs(tokens: TokenDiff[]): string {
  return tokens.map(t => {
    const escaped = escapeHtml(t.text);
    switch (t.type) {
      case 'added': return `<span class="token-added">${escaped}</span>`;
      case 'removed': return `<span class="token-removed">${escaped}</span>`;
      default: return escaped;
    }
  }).join('');
}

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}
