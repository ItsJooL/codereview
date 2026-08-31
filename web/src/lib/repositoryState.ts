export function scopedFileKey(repositoryKey: string, filePath: string): string {
  return `${repositoryKey}:${filePath}`;
}
