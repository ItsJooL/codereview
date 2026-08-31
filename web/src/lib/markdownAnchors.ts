export interface MarkdownTokenLike {
  type: string;
  raw: string;
}

function normalizeLineEndings(value: string): string {
  return value.replace(/\r\n?/g, '\n');
}

function lineIndexAtOffset(value: string, offset: number): number {
  let line = 0;
  for (let index = 0; index < offset; index++) {
    if (value[index] === '\n') line++;
  }
  return line;
}

export function markdownTokenSourceLines(
  source: string,
  tokens: readonly MarkdownTokenLike[],
  sourceLineMap?: readonly number[],
): number[] {
  const normalizedSource = normalizeLineEndings(source);
  const lines: number[] = [];
  let cursor = 0;

  for (const token of tokens) {
    if (token.type === 'space') continue;

    const raw = normalizeLineEndings(token.raw);
    let offset = raw ? normalizedSource.indexOf(raw, cursor) : cursor;
    if (offset < 0) offset = raw ? normalizedSource.indexOf(raw) : cursor;

    const extractedLine = lineIndexAtOffset(normalizedSource, offset >= 0 ? offset : cursor);
    lines.push(sourceLineMap?.[extractedLine] ?? extractedLine + 1);
    if (offset >= 0) cursor = offset + raw.length;
  }

  return lines;
}
