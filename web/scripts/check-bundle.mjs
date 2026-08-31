import { readdir, readFile, stat } from 'node:fs/promises';
import { join } from 'node:path';

const root = 'dist';
const ordinaryLimit = 500_000;
const lazyRendererLimit = 750_000;

async function filesUnder(directory) {
  const entries = await readdir(directory, { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const fullPath = join(directory, entry.name);
    if (entry.isDirectory()) files.push(...await filesUnder(fullPath));
    else if (entry.name.endsWith('.js')) files.push(fullPath);
  }
  return files;
}

const oversized = [];
for (const file of await filesUnder(root)) {
  const info = await stat(file);
  if (info.size <= ordinaryLimit) continue;
  const source = await readFile(file, 'utf8');
  const isLazyRenderer = source.includes('mermaid');
  const limit = isLazyRenderer ? lazyRendererLimit : ordinaryLimit;
  if (info.size > limit) oversized.push(`${file}: ${info.size} bytes (limit ${limit})`);
}

if (oversized.length > 0) {
  console.error('Bundle budget exceeded:');
  for (const item of oversized) console.error(`  ${item}`);
  process.exit(1);
}
process.stdout.write('Bundle budget passed.\n');
