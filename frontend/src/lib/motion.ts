import { onMount } from "svelte";
import { fade } from "svelte/transition";

export function appear(node: Element) {
  const duration = parseFloat(
    getComputedStyle(node).getPropertyValue("--press"),
  );
  return fade(node, { duration });
}

// Keep a single indicator in the nav. CSS retargets the current
// transform on every click, including while a previous transition is running.
export function indicator(nav: HTMLElement, index: number) {
  const buttons = nav.querySelectorAll<HTMLElement>("button,a");
  function place() {
    const target = buttons[index];
    if (!target) return;
    const { offsetLeft: left, offsetWidth: width } = target;
    nav.style.setProperty("--x", left + "px");

    nav.style.setProperty("--width", width + "px");
    if (
      left < nav.scrollLeft ||
      left + width > nav.scrollLeft + nav.clientWidth
    )
      nav.scrollTo({ left: left - (nav.clientWidth - width) / 2 });
  }
  const observer = new ResizeObserver(place);
  observer.observe(nav);
  buttons.forEach((button) => observer.observe(button));
  place();
  return () => observer.disconnect();
}

// Keyed rows run this attachment once. Skip the initial snapshot and bound
// the number of simultaneous highlights, even after a long gap in the log.
export function addedRows() {
  let ready = false;
  let count = 0;
  onMount(() => {
    queueMicrotask(() => (ready = true));
  });
  return (node: HTMLElement) => {
    if (!ready || count >= 3) return;
    if (++count === 1) queueMicrotask(() => (count = 0));
    node.classList.add("added");
    node.addEventListener(
      "animationend",
      () => node.classList.remove("added"),
      {
        once: true,
      },
    );
  };
}
