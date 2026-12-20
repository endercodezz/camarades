<script lang="ts">
  let { label, value, max }: { label: string; value: number; max: number } =
    $props();
  const fraction = $derived(Math.min(1, Math.max(0, value / max)));
</script>

<div
  class="meter"
  role="progressbar"
  aria-label={label}
  aria-valuenow={Math.min(value, max)}
  aria-valuemax={max}
>
  <div style:transform={`scaleX(${fraction})`}></div>
</div>
