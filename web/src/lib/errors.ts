import { writable } from 'svelte/store';

export interface AppError {
  id: string;
  operation: string;
  message: string;
  timestamp: number;
  retry?: () => Promise<void> | void;
}

export const errorStore = writable<AppError[]>([]);

export function addError(options: {
  operation: string;
  message?: string;
  error?: unknown;
  retry?: () => Promise<void> | void;
}): string {
  const id = `err-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
  let message = options.message || '';
  if (!message && options.error) {
    message = options.error instanceof Error ? options.error.message : String(options.error);
  }
  if (!message) message = 'An unexpected error occurred';

  const appErr: AppError = {
    id,
    operation: options.operation,
    message,
    timestamp: Date.now(),
    retry: options.retry,
  };

  errorStore.update(errors => [...errors, appErr]);

  if (!options.retry) {
    setTimeout(() => {
      dismissError(id);
    }, 6000);
  }

  return id;
}

export function dismissError(id: string) {
  errorStore.update(errors => errors.filter(e => e.id !== id));
}

export function clearErrors() {
  errorStore.set([]);
}
