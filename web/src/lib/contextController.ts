export type ContextLoadState = 'loading' | 'ready' | 'stale' | 'server-lost' | 'error';

export class ContextController {
  private generation = 0;
  private active: globalThis.AbortController | null = null;
  state: ContextLoadState = 'loading';

  begin(): { generation: number; signal: globalThis.AbortSignal } {
    this.active?.abort();
    this.active = new globalThis.AbortController();
    this.state = 'loading';
    return { generation: ++this.generation, signal: this.active.signal };
  }
  accepts(generation: number): boolean { return generation === this.generation && !this.active?.signal.aborted; }
  succeed(generation: number): boolean { if (!this.accepts(generation)) return false; this.state = 'ready'; return true; }
  fail(generation: number, serverLost = false): boolean { if (!this.accepts(generation)) return false; this.state = serverLost ? 'server-lost' : 'error'; return true; }
  dispose(): void { this.active?.abort(); this.active = null; }
}

export const diffRequestController = new ContextController();
export const detailRequestController = new ContextController();
