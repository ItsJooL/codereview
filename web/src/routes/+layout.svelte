<script>
  import '../app.css';
  import Toolbar from '$lib/components/Toolbar.svelte';
  import ErrorToasts from '$lib/components/ErrorToasts.svelte';
</script>

<a href="#main-content" class="skip-link">Skip to main content</a>

<div class="app">
  <header class="toolbar">
    <div class="toolbar-left">
      <h1 class="logo">code-review</h1>
    </div>
    <div class="toolbar-center">
      <Toolbar />
    </div>
    <div class="toolbar-right"></div>
  </header>
  <main id="main-content" class="content">
    <slot />
  </main>
  <ErrorToasts />
</div>

<style>
  .app { display: flex; flex-direction: column; height: 100vh; height: 100dvh; min-height: 0; }
  .toolbar { display: flex; align-items: center; justify-content: space-between; height: 48px; padding: 0 16px; background: var(--color-primary); color: white; border-bottom: 1px solid var(--color-primary-dark); flex-shrink: 0; }
  .toolbar-left, .toolbar-center, .toolbar-right { display: flex; align-items: center; gap: 12px; }
  .logo { font-size: 15px; font-weight: 600; letter-spacing: -0.3px; }
  .content { flex: 1; overflow: hidden; }

  @media (max-width: 900px) {
    .toolbar {
      height: auto;
      min-height: 48px;
      align-items: flex-start;
      padding: max(6px, env(safe-area-inset-top)) max(10px, env(safe-area-inset-right)) 6px max(10px, env(safe-area-inset-left));
    }
    .toolbar-left { padding-top: 8px; }
    .toolbar-center { min-width: 0; width: 100%; flex: 1; justify-content: flex-end; }
  }
</style>
