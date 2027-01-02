// Changing single values in a JSON file without touching the rest of its text,
// so that a change made in a form is as small in Git as one made by hand.
// A path is a list of keys; {name: "arm"} picks the list item of that name.

/** The text as a tree that knows where every value stands: {start, end, value, members | items}. */
function parse(text) {
  JSON.parse(text); // one clear error for anything that is not JSON
  let i = 0;
  const space = () => { while (i < text.length && " \t\n\r".includes(text[i])) i++; };
  const string = () => { const s = i++; while (text[i] !== '"') i += text[i] === "\\" ? 2 : 1; return JSON.parse(text.slice(s, ++i)); };
  const node = () => {
    space();
    const n = { start: i };
    if (text[i] === "{" || text[i] === "[") {
      const map = text[i++] === "{", kids = [];
      for (space(); text[i] !== (map ? "}" : "]"); space()) {
        if (text[i] === ",") { i++; continue; }
        if (!map) { kids.push(node()); continue; }
        const at = i, key = string();
        space(); i++; // the colon
        kids.push(Object.assign(node(), { key, at }));
      }
      i++;
      n[map ? "members" : "items"] = kids;
    } else if (text[i] === '"') n.value = string();
    else { while (i < text.length && !/[\s,\]}]/.test(text[i])) i++; n.value = JSON.parse(text.slice(n.start, i)); }
    n.end = i;
    return n;
  };
  return node();
}
const child = (n, key) => key && typeof key === "object" ? n.items?.find(x => x.members?.some(m => m.key === "name" && m.value === key.name)) : n.items ? n.items[key] : n.members?.findLast(m => m.key === key);

/** Like JSON.stringify with two spaces, but short lists of numbers stay on one line. */
const print = (v, pad) => JSON.stringify(v, null, 2).replace(/\[[\s\d.,eE+-]*\]/g, a => JSON.stringify(JSON.parse(a)).replace(/,/g, ", ")).replace(/\n/g, "\n" + pad);

/** The text with value at path; undefined takes a member out. Objects that are missing on the way are added. */
export function setAt(text, path, value) {
  if (value === undefined) {
    const up = path.slice(0, -1).reduce((n, k) => n && child(n, k), parse(text)), list = up?.members, i = list ? list.findLastIndex(m => m.key === path.at(-1)) : -1;
    if (i < 0) return text;
    const from = i ? list[i - 1].end : up.start + 1, to = i ? list[i].end : list[i + 1]?.at ?? up.end - 1;
    return text.slice(0, from) + (i || list.length === 1 ? "" : text.slice(from, list[0].at)) + text.slice(to);
  }
  let n = parse(text);
  for (let d = 0; d < path.length; d++) {
    const next = child(n, path[d]);
    if (next) { n = next; continue; }
    if (!n.members || typeof path[d] !== "string") throw new Error(`The file has nothing at ${label(path.slice(0, d + 1))}.`);
    const rest = path.slice(d + 1).reduceRight((v, k) => { if (typeof k !== "string") throw new Error(`The file has nothing at ${label(path)}.`); return { [k]: v }; }, value);
    const line = text.slice(text.lastIndexOf("\n", n.start) + 1, n.start), pad = /^\s*/.exec(line)[0], last = n.members.at(-1);
    const entry = `\n${pad}  ${JSON.stringify(path[d])}: ${print(rest, pad + "  ")}`;
    return last ? `${text.slice(0, last.end)},${entry}${text.slice(last.end)}` : `${text.slice(0, n.start)}{${entry}\n${pad}}${text.slice(n.end)}`;
  }
  const pad = /^\s*/.exec(text.slice(text.lastIndexOf("\n", n.start) + 1, n.start))[0];
  return text.slice(0, n.start) + print(value, pad) + text.slice(n.end);
}
export const getAt = (data, path) => path.reduce((v, k) => v == null ? undefined : k && typeof k === "object" ? Array.isArray(v) ? v.find(x => x?.name === k.name) : undefined : Object.hasOwn(Object(v), k) ? v[k] : undefined, data);
/** control.kp, sensors[gyro].rate */
export const label = path => path.reduce((s, k) => k && typeof k === "object" ? `${s}[${k.name}]` : typeof k === "number" ? `${s}[${k + 1}]` : s ? `${s}.${k}` : k, "");

/** What differs between two JSON values: [{path, from, to}], lists of named things matched by name. */
export function differences(a, b, path = [], out = []) {
  if (out.length >= 200 || JSON.stringify(a) === JSON.stringify(b)) return out;
  const named = v => Array.isArray(v) && v.length > 0 && v.every(x => typeof x?.name === "string") && new Set(v.map(x => x.name)).size === v.length, plain = v => v && typeof v === "object" && !Array.isArray(v);
  if (plain(a) && plain(b)) for (const k of new Set([...Object.keys(a), ...Object.keys(b)])) differences(a[k], b[k], [...path, k], out);
  else if (named(a) && named(b)) for (const name of new Set([...a, ...b].map(x => x.name))) differences(a.find(x => x.name === name), b.find(x => x.name === name), [...path, { name }], out);
  else if (Array.isArray(a) && Array.isArray(b) && a.length === b.length && a.some(x => x && typeof x === "object")) a.forEach((x, i) => differences(x, b[i], [...path, i], out));
  else out.push({ path, from: a, to: b });
  return out;
}
