// What Read, Edit and Write do for a run whose model is asked from the Mac
// (plan.go), inside the VM. The call comes from orchyd, as it can be too long
// for a command line. What it prints is the answer; exit code 1 says it failed.
import { mkdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { dirname, isAbsolute, relative, resolve } from "node:path";

const MOST = 60_000, LINES = 2_000, WIDE = 2_000;
const root = process.cwd();
const { name, input } = await (await fetch(`${process.env.ORCHYD}/files/0`)).json();

function run() {
  if (!input.file_path) throw new Error("file_path is missing");
  const path = resolve(root, input.file_path), from = relative(root, path);
  if (name !== "Read" && (from.startsWith("..") || isAbsolute(from))) throw new Error(`Write only inside the task's worktree, ${root}.`);
  if (name === "Write") {
    if (typeof input.content !== "string") throw new Error("content is missing");
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, input.content);
    return `Wrote ${path}`;
  }
  if (statSync(path).isDirectory()) throw new Error("That is a folder; list it with Bash.");
  const text = readFileSync(path, "utf8");
  if (name === "Edit") {
    const { old_string: was, new_string: now } = input;
    if (typeof was !== "string" || typeof now !== "string" || !was) throw new Error("old_string and new_string are needed; make a new file with Write");
    const parts = text.split(was);
    if (parts.length === 1) throw new Error("old_string isn't in the file. It must match exactly, spaces and line ends too.");
    if (parts.length > 2 && !input.replace_all) throw new Error(`old_string is in the file ${parts.length - 1} times. Give more of what is around it, or set replace_all.`);
    writeFileSync(path, parts.join(now));
    return `Changed ${path}${parts.length > 2 ? ` in ${parts.length - 1} places` : ""}`;
  }
  if (text.includes("\0")) throw new Error("That isn't a text file.");
  const lines = text.split("\n");
  if (lines.at(-1) === "") lines.pop();
  if (!lines.length) return "(the file is empty)";
  const first = Math.max(1, input.offset ?? 1), end = Math.min(lines.length, first - 1 + (input.limit ?? LINES));
  let out = "", size = 0, n = first;
  for (; n <= end; n++) {
    const l = lines[n - 1], row = `${String(n).padStart(6)}\t${l.length > WIDE ? `${l.slice(0, WIDE)}… (${l.length} characters)` : l}\n`;
    if ((size += Buffer.byteLength(row)) > MOST) break;
    out += row;
  }
  return out + (n <= lines.length ? `(${lines.length} lines in all; go on from ${n} with offset)` : "");
}

try { process.stdout.write(run()); } catch (e) { process.stdout.write(e.code === "ENOENT" ? "There is no such file." : e.message); process.exitCode = 1; }
