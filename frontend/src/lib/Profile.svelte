<script lang="ts">
  import type { Snippet } from "svelte";
  import Mark from "./Mark.svelte";
  let {
    name,
    subtitle,
    children,
  }: { name: string; subtitle: string; children: Snippet } = $props();
</script>

<aside class="profile">
  <div class="identity">
    <div class="avatar"><Mark /></div>
    <div>
      <h1 tabindex="-1">{name}</h1>
      <div class="subtitle">{subtitle}</div>
    </div>
  </div>
  {@render children()}
</aside>
