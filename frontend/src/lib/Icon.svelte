<script lang="ts">
  let { name, size = 24 }: { name: string; size?: number } = $props();
</script>

<svg
  class="icon"
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width="1.8"
  stroke-linecap="round"
  stroke-linejoin="round"
  aria-hidden="true"
>
  {#if name === "desktop"}
    <rect x="2" y="4" width="20" height="13" rx="2" /><path
      d="M12 17v4M8 21h8"
    />
  {:else if name === "copy"}
    <rect x="8" y="8" width="13" height="13" rx="2" /><path
      d="M15 5V3H3v12h2"
    />
  {:else if name === "check"}
    <path d="m4 12 5 5L20 6" />
  {:else if name === "team"}
    <circle cx="9" cy="8" r="3.5" /><path
      d="M2 20v-1a7 5 0 0 1 14 0v1M16 5a3.5 3.5 0 0 1 0 6.5M18 14.5q4 1 4 5"
    />
  {:else if name === "bolt"}
    <path d="M14 2 4 14h7l-1 8 10-12h-7z" />
  {:else if name === "arrow"}
    <path d="M4 12h16m-7-7 7 7-7 7" />
  {:else if name === "down"}
    <path d="M12 4v16m-7-7 7 7 7-7" />
  {:else if name === "records"}
    <ellipse cx="12" cy="5" rx="8" ry="3" /><path
      d="M4 5v14a8 3 0 0 0 16 0V5M4 12a8 3 0 0 0 16 0"
    />
  {:else if name === "chat"}
    <path d="M4 5h16v11H11l-5 4v-4H4z" />
  {:else if name === "key"}
    <circle cx="8" cy="15" r="4"></circle><path d="m11 12 8-8m-2 2 2 2m-5 1 2 2"
    ></path>
  {:else if name === "provider"}
    <path d="M8 3v4m8-4v4M6 7h12v3a6 6 0 0 1-12 0V7Zm6 9v5"></path>
  {:else if name === "proxy"}
    <circle cx="6" cy="12" r="2.5"></circle><circle cx="18" cy="6" r="2.5"
    ></circle><circle cx="18" cy="18" r="2.5"></circle><path
      d="m8.2 10.8 7.6-3.6m-7.6 6 7.6 3.6"
    ></path>
  {:else if name === "logs"}
    <path d="M5 4h14v16H5zM8 8h8m-8 4h8m-8 4h5"></path>
  {:else if name === "plus"}
    <path d="M12 5v14M5 12h14"></path>
  {:else if name === "trash"}
    <path d="M4 7h16m-10 4v5m4-5v5M9 7l1-3h4l1 3m3 0-1 13H7L6 7"></path>
  {:else if name === "power"}
    <path d="M12 3v9"></path><path d="M7.1 5.7a8 8 0 1 0 9.8 0"></path>
  {:else if name === "login"}
    <path d="M14 5h5v14h-5m-4-3 4-4-4-4m4 4H4" />
  {:else if name === "logout"}
    <path d="M10 5H5v14h5m4-3 4-4-4-4m4 4H9"></path>
  {:else if name === "refresh"}
    <path d="M20 7v5h-5M4 17v-5h5m9.5-4A8 8 0 0 0 5 9m.5 7A8 8 0 0 0 19 15"
    ></path>
  {:else if name === "chevron"}
    <path d="m9 18 6-6-6-6"></path>
  {:else if name === "sun"}
    <circle cx="12" cy="12" r="4"></circle><path
      d="M12 2v2M12 20v2M4.22 4.22l1.42 1.42M18.36 18.36l1.42 1.42M2 12h2M20 12h2M4.22 19.78l1.42-1.42M18.36 5.64l1.42-1.42"
    ></path>
  {:else if name === "moon"}
    <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79Z"></path>
  {:else if name === "overview"}
    <path d="M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z" />
  {:else if name === "usage"}
    <path d="M4 20V10m8 10V4m8 16v-7" />
  {:else if name === "settings"}
    <path d="M3 7h5m4 0h9M3 17h9m4 0h5" /><circle cx="10" cy="7" r="2" /><circle
      cx="14"
      cy="17"
      r="2"
    />
  {:else}
    <circle cx="12" cy="12" r="9"></circle><path d="M12 8v5m0 3h.01"></path>
  {/if}
</svg>
