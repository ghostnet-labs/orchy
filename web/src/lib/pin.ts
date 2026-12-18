import { createSignal, onCleanup } from "solid-js";

/**
 * Keeps a scrolling box on its newest content (the bottom) until the person
 * scrolls up to read, and again once they are back at the bottom. It follows
 * whatever changes the size of the box or of `content`, the element inside it
 * that holds everything.
 */
export function pinBottom() {
  let box: HTMLElement | undefined;
  const [away, setAway] = createSignal(false);
  let top = 0, height = 0;
  const toEnd = () => {
    if (!box || away()) return;
    box.scrollTop = box.scrollHeight;
    [top, height] = [box.scrollTop, box.scrollHeight];
  };
  const ro = new ResizeObserver(toEnd);
  onCleanup(() => ro.disconnect());
  return {
    /** Whether the person has scrolled up, so new content is out of sight. */
    away,
    box: (e: HTMLElement) => { box = e; ro.observe(e); },
    content: (e: HTMLElement) => ro.observe(e),
    onScroll: () => {
      if (!box) return;
      // A gap at the bottom isn't enough to go by: content that has just been
      // added, or another room's, makes one too. Only moving up over content
      // that hasn't shrunk is the person's doing.
      if (box.scrollHeight - box.scrollTop - box.clientHeight < 30) setAway(false);
      else if (box.scrollTop < top && box.scrollHeight >= height) setAway(true);
      [top, height] = [box.scrollTop, box.scrollHeight];
    },
    /** Back to the newest, wherever they had scrolled to. */
    reset: () => { setAway(false); toEnd(); },
  };
}
