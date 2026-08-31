<script lang="ts">
  import { highlightCode, detectLanguage } from '$lib/highlight';

  export let code: string;
  export let filePath: string = '';

  let html = '';
  let lang = detectLanguage(filePath);
  let highlightGeneration = 0;

  $: if (code) {
    lang = detectLanguage(filePath);
    const generation = ++highlightGeneration;
    html = '';
    highlightCode(code, lang).then(h => {
      if (generation === highlightGeneration) html = h;
    });
  } else {
    highlightGeneration++;
    html = '';
  }
</script>

{#if html}
  {@html html}
{:else}
  <code>{code}</code>
{/if}
