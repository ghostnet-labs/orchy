import { onCleanup } from "solid-js";

/**
 * Keeps a scrolling box on its newest content (the bottom) unless the person
 * scrolled up to read; call follow() when content is added. The box also
 * stays at the bottom when it changes size.
 */
export function pinBottom() {
  let el: HTMLElement | undefined;
  let stuck = true;
  const toEnd = () => { if (stuck && el) el.scrollTop = el.scrollHeight; };
  const ro = new ResizeObserver(toEnd);
  onCleanup(() => ro.disconnect());
  return {
    ref: (e: HTMLElement) => { el = e; ro.observe(e); },
    onScroll: () => { if (el) stuck = el.scrollHeight - el.scrollTop - el.clientHeight < 30; },
    follow: () => requestAnimationFrame(toEnd),
    reset: () => { stuck = true; requestAnimationFrame(toEnd); },
  };
}
