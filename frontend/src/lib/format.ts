import { locale } from "./i18n.svelte";
function parseLocalDate(value: string): Date | null {
  const normalized = value.replace(/(\.\d{3})\d+(Z|[+-]\d{2}:\d{2})?$/, "$1$2");
  const date = new Date(normalized);
  return Number.isNaN(date.getTime()) ? null : date;
}

export function formatDateTime(value: string): string {
  if (!value) return "—";
  const date = parseLocalDate(value);
  if (!date) return value;
  return date.toLocaleString(locale.code, {
    dateStyle: "medium",
    timeStyle: "medium",
  });
}
