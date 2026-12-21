// Files on their way to a message: picked, pasted or dropped, sent to orchyd at
// once, and named by the message when it goes.
import { createSignal } from "solid-js";
import { room } from "./state";

export type Attached = { id: string; name: string; type: string; size: number };
export type Coming = Attached & { key: number; busy: boolean; bad: string };
const [all, setAll] = createSignal<Record<string, Coming[]>>({}); // by room, as what is half written
export const coming = () => all()[room.id] ?? [];
/** Whether any room has files for a message that isn't sent. */
export const waiting = () => Object.values(all()).some((l) => l.length);
const change = (id: string, f: (l: Coming[]) => Coming[]) => setAll({ ...all(), [id]: f(all()[id] ?? []) });
export const drop = (key: number) => change(room.id, (l) => l.filter((x) => x.key !== key));
export const clear = () => change(room.id, () => []);

export const isPicture = (type: string) => /^image\/(png|jpeg|gif|webp)$/.test(type);
export const fileURL = (id: string) => `/api/files/${id}?room=${encodeURIComponent(room.id)}`;
export const sizeOf = (n: number) => (n >= 1e6 ? `${(n / 1e6).toFixed(1)} MB` : n >= 1e3 ? `${Math.round(n / 1e3)} KB` : `${n} B`);

const EDGE = 1568; // pixels; the models see no more than this
// A picture no bigger than a model looks at; what a browser can't draw goes as it is.
async function fit(f: File): Promise<{ data: Blob; name: string }> {
  if (!f.type.startsWith("image/") || f.type === "image/svg+xml") return { data: f, name: f.name };
  const img = await createImageBitmap(f).catch(() => null);
  if (!img) return { data: f, name: f.name };
  const by = Math.min(1, EDGE / Math.max(img.width, img.height));
  if (by === 1 && isPicture(f.type) && f.size < 3_000_000) return { data: f, name: f.name };
  const c = document.createElement("canvas");
  c.width = Math.round(img.width * by); c.height = Math.round(img.height * by);
  c.getContext("2d")!.drawImage(img, 0, 0, c.width, c.height);
  const as = (type: string) => new Promise<Blob | null>((r) => c.toBlob(r, type, 0.9));
  // PNG keeps a screenshot's words sharp; a photo would be too big in it.
  let data = await as("image/png"), ext = "png";
  if (!data || data.size > 3_000_000) { data = await as("image/jpeg"); ext = "jpg"; }
  return data ? { data, name: f.name.replace(/\.[^.]*$/, "") + "." + ext } : { data: f, name: f.name };
}

let next = 1;
export function attach(files: Iterable<File>) {
  const to = room.id;
  for (const f of files) {
    const key = next++;
    const name = f.name && f.name !== "image.png" ? f.name : `screenshot ${new Date().toTimeString().slice(0, 8).replaceAll(":", ".")}.png`; // a pasted one has no name of its own
    const set = (v: Partial<Coming>) => change(to, (l) => l.map((x) => (x.key === key ? { ...x, ...v } : x)));
    if ((all()[to] ?? []).length >= 10) return;
    change(to, (l) => [...l, { key, id: "", name, type: f.type, size: f.size, busy: true, bad: "" }]);
    (async () => {
      const { data, name: as } = await fit(new File([f], name, { type: f.type }));
      const r = await fetch(`/api/files?room=${encodeURIComponent(to)}&name=${encodeURIComponent(as)}`, { method: "POST", headers: { "content-type": "application/octet-stream" }, body: data });
      if (!r.ok) throw new Error((await r.text()).trim());
      set({ ...(await r.json()), busy: false });
    })().catch((e) => set({ busy: false, bad: e instanceof TypeError ? "orchyd isn't answering" : e.message }));
  }
}
