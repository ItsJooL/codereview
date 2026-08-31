export interface ReviewURLState {
  file: string | null;
  a: string | null;
  b: string | null;
  view: 'split' | 'unified' | null;
  drawer: boolean;
}

export function readReviewURL(search: string): ReviewURLState {
  const params = new globalThis.URLSearchParams(search);
  const view = params.get('view');
  return {
    file: params.get('file'), a: params.get('a'), b: params.get('b'),
    view: view === 'split' || view === 'unified' ? view : null,
    drawer: params.get('drawer') === '1',
  };
}

export function writeReviewURL(current: string, state: ReviewURLState): string {
  const params = new globalThis.URLSearchParams(current);
  for (const key of ['file', 'a', 'b', 'view', 'drawer']) params.delete(key);
  if (state.file) params.set('file', state.file);
  if (state.a) params.set('a', state.a);
  if (state.b) params.set('b', state.b);
  if (state.view) params.set('view', state.view);
  if (state.drawer) params.set('drawer', '1');
  const encoded = params.toString();
  return encoded ? `?${encoded}` : '';
}
