export type Theme = "light" | "dark";

const THEME_KEY = "camarades.theme";

// Until the user picks a theme, start with the one the device prefers.
// Older versions could also store "system", which means the same.
function initialTheme(): Theme {
  const saved = localStorage.getItem(THEME_KEY);
  if (saved === "light" || saved === "dark") return saved;
  return window.matchMedia("(prefers-color-scheme: dark)").matches
    ? "dark"
    : "light";
}

function apply(theme: Theme) {
  document.documentElement.setAttribute("data-theme", theme);
  document.documentElement.style.colorScheme = theme;
  const meta = document.querySelector<HTMLMetaElement>(
    'meta[name="theme-color"]',
  );
  if (meta) meta.content = theme === "dark" ? "#0d1117" : "#ffffff";
}

export function createThemeStore() {
  let theme = $state<Theme>(initialTheme());
  apply(theme);

  return {
    get theme() {
      return theme;
    },
    set(value: Theme) {
      theme = value;
      localStorage.setItem(THEME_KEY, value);
      apply(value);
    },
  };
}
