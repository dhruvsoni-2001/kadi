"use strict";

const $ = (id) => document.getElementById(id);
const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;

// look says how to draw a kind of node.
function look(kind) {
  if (["folder", "more", "file", "section"].includes(kind)) return kind;
  return ["function", "method", "macro", "route"].includes(kind) ? "code" : "type";
}

let token = "";
let mode = "map"; // the view that shows
let detail = "folders"; // how much of the map is open
let open = null; // groups that are open on the map; null: let kadi choose
let reveal = []; // nodes that must show
let bubbles = new Map(); // what is on the map
let total = 0; // items in the whole graph
let selected = ""; // the id of a bubble, or of a group
let reading = ""; // what the panel shows
let reads = ""; // what kind of panel: "", "group", "facts" or "item"
let flow = null; // {key, name, steps, hidden, more, at, timer}
let impact = null; // {key, far: Map of key to distance}
let traced = null; // {ids, name}: the threads followed from these bubbles
let thread = null; // {from, to}: the line that is chosen
let asked = 0; // counts pictures, so that a late answer is ignored

// element makes an HTML element. Text is always set as text, never as HTML,
// because names and comments come from files that nobody checked.
function element(tag, properties, ...children) {
  const e = Object.assign(document.createElement(tag), properties);
  e.append(...children.filter(Boolean));
  return e;
}

const button = (text, onclick) => element("button", { type: "button", onclick }, text);
const quiet = (text) => element("p", { className: "quiet" }, text);
const number = (n, one, many) => n.toLocaleString() + " " + (n === 1 ? one : many);

// facts says the most useful things about a bubble in one line.
function facts(b) {
  return [b.entry && "starts here", b.items > 0 && number(b.items, "item", "items"), b.length > 0 && number(b.length, "line", "lines"),
    b.users > 0 ? "used " + (b.users === 1 ? "once" : b.users.toLocaleString() + " times") : b.kind !== "more" && b.uses > 0 && "uses others"].filter(Boolean).join(", ");
}

function say(text) { $("message").textContent = text; }
$("message").title = "Click to hide";
$("message").addEventListener("click", () => say(""));

async function ask(path, body) {
  const options = { headers: { Authorization: "Bearer " + token } };
  if (body) Object.assign(options, { method: "POST", body: JSON.stringify(body) });
  let response;
  try {
    response = await fetch(path, options);
  } catch {
    throw new Error("kadi is not running any more. Start it again.");
  }
  if (!response.ok) throw new Error((await response.text()).trim());
  return response.json();
}

// guard shows the problem if a task fails.
function guard(task) {
  return async (...values) => {
    try { await task(...values); } catch (problem) { say(problem.message); }
  };
}

/* The map */

function sizeOf(b) {
  if (b.kind === "more") return 9;
  return b.group ? Math.min(24, 9 + 1.6 * Math.log2(1 + b.items)) : Math.min(15, 5.5 + 1.2 * Math.log2(1 + b.uses));
}

// within says whether a bubble is somewhere inside an open group.
function within(b, group) {
  for (let g = b.parent; g; g = outer(g)) if (g === group) return true;
  return false;
}

// load asks for what is on the map and draws it. With level, it opens everything
// up to that level.
async function load({ fresh = false, level = "" } = {}) {
  const mine = ++asked;
  const view = await ask("/api/view", { open, reveal, fresh, detail: level, whole: detail === "all" });
  if (mine !== asked) return;
  document.title = view.name + " - kadi";
  $("name").textContent = view.name;
  if (open === null || level) open = view.open;
  total = view.items;
  const left = view.bubbles.reduce((sum, b) => sum + (b.kind === "more" ? b.items : 0), 0);
  say(view.bubbles.length === 0 ? desk.on ? "There is nothing to show in this folder." : "This graph is empty. Run kadi index first."
    : left && detail === "all" ? "This is too much to draw at once. " + number(left, "item is", "items are") + " in the grey circles." : view.cut ? "The thinnest lines are left out." : "");
  bubbles = new Map(view.bubbles.map((b) => [b.id, b]));
  if (!await map.set(view.bubbles, view.lines) || mine !== asked) return;
  legend(view);
  mark();
}

// legend explains the shapes and lines that are on the map. Each one is also a
// switch that hides them.
function legend(view) {
  const kinds = new Set(map.order.map((n) => n.kind)), lines = new Set(map.lines.map((l) => l.kind));
  const shapes = { folder: "Folders", file: "Files", code: "Functions", type: "Types", section: "Document sections" };
  const links = { calls: ["Calls", "code"], imports: ["Imports", "file"], mentions: ["Mentions", "section"], contains: ["Contains", "folder"] };
  const toggle = (kind, sign, text) => {
    const b = element("button", { type: "button", ariaPressed: String(!map.hidden.has(kind)), title: "Show or hide" }, sign, text);
    b.onclick = () => {
      if (!map.hidden.delete(kind)) map.hidden.add(kind);
      b.ariaPressed = String(!map.hidden.has(kind));
      map.draw();
    };
    return b;
  };
  $("legend").replaceChildren(
    ...Object.entries(shapes).filter(([k]) => kinds.has(k)).map(([k, text]) => toggle(k, element("i", { className: k }), text)),
    ...Object.entries(links).filter(([k]) => lines.has(k)).map(([k, [text, color]]) => {
      const sign = element("hr", {});
      sign.style.borderColor = `var(--${color})`;
      if (k === "contains") sign.style.borderTopStyle = "dotted";
      return toggle(k, sign, text);
    }));
  for (const b of $("detail").children) b.ariaPressed = String(b.dataset.detail === detail);
}

// bubbleOf returns the bubble that shows a node. A closed file stands for the
// node of that file.
function bubbleOf(key) {
  if (bubbles.has(key)) return key;
  for (const b of bubbles.values()) if (b.key === key) return b.id;
  return "";
}

// mark brings forward what belongs to the choice, the flow or the impact.
function mark() {
  tree.mark(selected, bubbles.get(selected)?.parent).catch((problem) => say(problem.message));
  if (mode !== "map") return views.mark();
  if (flow) {
    const near = new Set([bubbleOf(flow.key), ...flow.steps.map((s) => bubbleOf(s.key))]), steps = new Set();
    const step = flow.steps[flow.at];
    if (step) steps.add(bubbleOf(step.from) + " " + bubbleOf(step.key));
    return map.mark({ main: new Set([bubbleOf(step ? step.key : flow.key)]), near, steps });
  }
  if (impact) {
    const far = new Map();
    for (const [key, distance] of impact.far) {
      const id = bubbleOf(key);
      if (id) far.set(id, Math.min(distance, far.get(id) || 9));
    }
    const main = bubbleOf(impact.key);
    far.delete(main);
    return map.mark({ main: new Set([main]), near: new Set([main, ...far.keys()]), far });
  }
  if (traced) return map.mark(map.trace(traced.ids.filter((id) => bubbles.has(id))));
  if (thread && bubbles.has(thread.from) && bubbles.has(thread.to)) return map.mark(map.thread(thread.from, thread.to));
  if (bubbles.has(selected)) return map.mark(map.around(selected));
  map.mark(selected ? { main: new Set([selected]), near: new Set([...bubbles.values()].filter((b) => within(b, selected)).map((b) => b.id)) } : null);
}

// setMode shows another view.
async function setMode(next) {
  mode = next;
  for (const b of $("views").children) b.ariaPressed = String(b.dataset.view === mode);
  for (const id of ["picture", "tools", "zoom"]) $(id).hidden = mode !== "map";
  $("board").hidden = mode === "map";
  say("");
  player();
  if (mode !== "map") return views.show(mode);
  $("board").replaceChildren();
  views.watch?.disconnect();
  if (flow) await showFlow();
  else if (selected && !bubbles.has(selected) && !open.includes(selected)) {
    if (/^(folder|file):/.test(selected)) open = [...open, selected]; else reveal = [selected];
    await load();
  }
  mark();
}

/* Opening, closing and choosing */

const openGroup = guard(async (id) => {
  stop();
  if (!open.includes(id)) open = [...open, id];
  selected = id;
  await load();
  map.lookAt(id);
  groupPanel(id);
  remember();
});

const closeGroup = guard(async (id) => {
  stop();
  open = open.filter((g) => g !== id && !within({ parent: g }, id));
  reveal = [];
  await load();
  selected = id;
  mark();
  if (!map.sees(id)) map.lookAt(id);
  groupPanel(id);
  remember();
});

// choose opens a group on the map and selects anything else.
const choose = guard(async (id) => {
  const b = bubbles.get(id);
  if (b.kind === "more") {
    if (!open.includes(b.parent) && b.parent !== "folder:") return openGroup(b.parent);
    return say("This group has too much to show at once. Search for what you need, and it will appear. The list has more too.");
  }
  if (b.group) return openGroup(id);
  say("");
  stop();
  selected = id;
  mark();
  if (b.key) await itemPanel(b.key); else groupPanel(id);
  remember();
});

// find shows a node on the map, where it may not be yet.
const find = guard(async (key) => {
  $("results").hidden = true;
  if (mode !== "map") { selected = ""; stop(); await setMode("map"); }
  stop();
  if (!bubbles.has(key)) {
    reveal = [key];
    await load();
  }
  selected = bubbleOf(key);
  if (!selected) throw new Error("This is no longer in the graph. Choose Refresh.");
  mark();
  map.lookAt(selected);
  await itemPanel(key);
  remember();
});

// pick reads a node. On the map, it also goes there.
const pick = guard(async (key) => {
  if (mode === "map" && !flow && !impact) return find(key);
  $("results").hidden = true;
  if (!flow && !impact) { selected = key; mark(); }
  await itemPanel(key);
  remember();
});

// locate shows what was chosen in the folder tree, on the map or in the view
// that is open.
async function locate(b) {
  if (mode !== "map") {
    if (b.group) return views.enter(b.id);
    selected = b.id;
    views.mark();
    await itemPanel(b.key);
    return remember();
  }
  stop();
  if (!bubbles.has(b.id) && !open.includes(b.id)) {
    reveal = [b.id];
    await load();
  }
  const id = bubbles.has(b.id) || open.includes(b.id) ? b.id : bubbleOf(b.key);
  if (!id) throw new Error("This is no longer in the graph. Choose Refresh.");
  selected = id;
  say("");
  mark();
  map.lookAt(id);
  if (b.key) await itemPanel(b.key); else groupPanel(id);
  remember();
}

/* The panel */

function show(...children) {
  $("panel").replaceChildren(...children.filter(Boolean));
  $("panel").scrollTop = 0;
}

// row shows a thing as a button. The second line is where it is, unless under
// says something else.
function row(thing, { right = "", under = thing.path + (thing.line ? ":" + thing.line : ""), onclick = () => pick(thing.key) } = {}) {
  return element("button", { type: "button", className: "row", onclick },
    element("i", { className: look(thing.kind) }), element("b", {}, thing.name || thing.path),
    element("small", {}, right), element("small", { className: "under" }, under));
}

// trail shows the groups around something. On the map, choosing one closes it.
function trail(id) {
  const parts = [];
  for (let g = id; g && g !== "folder:"; g = outer(g)) {
    const name = g.slice(g.indexOf(":") + 1);
    const label = name.slice(name.lastIndexOf("/") + 1), group = g;
    parts.unshift(mode !== "map" ? Object.assign(button(label, () => views.enter(group)), { title: "Open " + name })
      : bubbles.has(g) ? label : Object.assign(button(label, () => closeGroup(group)), { title: "Close " + name }));
  }
  return element("div", { className: "trail" }, ...parts.flatMap((p, i) => (i ? ["/", p] : [p])));
}

// listOf shows bubbles as text, for people who can't use the picture.
function listOf(list, onclick = (b) => choose(b.id)) {
  return [...list].sort((a, b) => (a.kind === "more") - (b.kind === "more") || b.uses - a.uses).slice(0, 60).map((b) => row({ kind: b.kind, name: b.label }, {
    right: b.items > 0 ? number(b.items, "item", "items") : "", under: "", onclick: () => onclick(b),
  }));
}

function overview() {
  reading = ""; reads = "";
  show(element("h2", {}, $("name").textContent), quiet(number(total, "item", "items") + " in this graph: functions, types and document sections."),
    quiet("On the map, choose a square with a number to open it, and anything else to read it. Scroll to come closer: more names and facts appear. Everything opens the whole graph at once."),
    element("h3", {}, "On the map"), ...listOf(bubbles.values(), (b) => (mode === "map" ? choose(b.id) : b.key || b.group ? views.choose(b) : setMode("map"))));
}

// groupPanel is about a group on the map.
function groupPanel(id) {
  reading = id; reads = "group";
  const b = bubbles.get(id), path = id.slice(id.indexOf(":") + 1);
  const inside = [...bubbles.values()].filter((c) => within(c, id));
  const own = inside.find((c) => c.kind === "file" && "file:" + c.path === id);
  show(trail(outer(id)), element("h2", {}, path.slice(path.lastIndexOf("/") + 1)),
    element("div", { className: "actions" },
      b ? button("Open", () => openGroup(id)) : button("Close", () => closeGroup(id)),
      own && button("About this file", () => choose(own.id)),
      b && button("Follow its threads", () => follow([id], path.slice(path.lastIndexOf("/") + 1))),
      button("See its layers", guard(async () => { views.group = id; await setMode("layers"); await groupFacts(id); remember(); }))),
    b && quiet(facts(b) + "."), b?.about && element("p", {}, b.about),
    inside.length > 0 && element("h3", {}, "Inside"), ...listOf(inside));
}

// groupFacts is about a group in one of the other views.
async function groupFacts(id) {
  reading = id; reads = "facts";
  const { group, bubbles: inside, more } = await ask("/api/inside?id=" + encodeURIComponent(id));
  if (reading !== id) return;
  show(trail(outer(id)), element("h2", {}, group.label),
    element("div", { className: "actions" },
      (views.group !== id || mode === "list" || mode === "flow") && button("Open", () => views.enter(id)),
      group.key && button("About this file", guard(() => itemPanel(group.key))),
      button("Show on the map", guard(async () => {
        stop();
        await setMode("map");
        await openGroup(id);
      }))),
    quiet(facts(group) + "."), group.about && element("p", {}, group.about),
    element("h3", {}, "Inside"), ...listOf(inside, (b) => views.choose(b)), more > 0 && quiet(number(more, "more", "more") + "."));
}

async function itemPanel(key) {
  reading = key; reads = "item";
  const item = await ask("/api/item?key=" + encodeURIComponent(key));
  if (reading !== key) return; // something else was chosen meanwhile
  const isFile = item.kind === "file", name = item.name || item.path;
  const prose = item.kind === "section" || isFile && /\.(md|markdown|txt)$/i.test(item.path);
  const code = item.code.map((text, i) => {
    const line = element("span", {}, text);
    line.dataset.line = (item.line || 1) + i;
    return line;
  });
  const used = item.related.some((r) => ["Called by", "Imported by", "Extended by", "Mentioned in"].includes(r.title));
  show(trail(isFile ? outer("file:" + item.path) : "file:" + item.path), element("h2", {}, name),
    quiet(item.kind + (item.line ? ", line " + item.line : "") + (item.entry ? ", can start here (" + item.entry + ")" : "")),
    element("div", { className: "actions" },
      item.related.some((r) => r.title === "Calls") && button("Play what it runs", () => play(key, name)),
      used && button("What could break", () => breaks(key, name)),
      button("Show on the map", () => find(key)),
      mode === "map" && bubbleOf(key) && button("Follow its threads", () => follow([bubbleOf(key)], name))),
    item.doc && element("p", {}, item.doc),
    ...item.related.flatMap((r) => [
      element("h3", {}, r.title + " (" + r.items.length + (r.more ? "+" : "") + ")"), ...r.items.map((t) => row(t)),
    ]),
    code.length > 0 && element("h3", {}, prose ? "Text" : "Code"),
    code.length > 0 && element("pre", { tabIndex: 0, className: prose ? "prose" : "" }, ...code),
    item.codeMore > 0 && quiet(number(item.codeMore, "more line", "more lines") + " in " + item.path));
}

/* Threads */

const nameOf = (id) => bubbles.get(id)?.label || id.slice(id.indexOf(":") + 1);

// chooseThread selects a line: what runs from one place to another.
function chooseThread(line) {
  if (flow || impact) return;
  stop();
  selected = "";
  const from = line.from.b.id, to = line.to.b.id, c = line.counts;
  thread = { from, to };
  mark();
  reading = from + " " + to; reads = "thread";
  const parts = [[c.calls, "call", "calls"], [c.imports, "import", "imports"], [c.other, "other link", "other links"]].filter(([n]) => n > 0).map(([n, one, many]) => number(n, one, many));
  show(element("h2", {}, nameOf(from) + " → " + nameOf(to)),
    quiet(parts.length ? "From " + nameOf(from) + " to " + nameOf(to) + ": " + parts.join(", ") + "." : nameOf(to) + " is inside " + nameOf(from) + "."),
    element("div", { className: "actions" },
      button("Follow this thread", () => follow([from, to], nameOf(from) + " → " + nameOf(to))),
      button("Done", () => { stop(); mark(); overview(); })),
    element("h3", {}, "From"), ...listOf([line.from.b]),
    element("h3", {}, "To"), ...listOf([line.to.b]));
}

// follow shows every thread that leads to some places and away from them, as far
// as the map goes: where the data comes from and where it goes.
function follow(ids, name) {
  if (mode !== "map") return;
  stop();
  selected = "";
  traced = { ids, name };
  mark();
  const { before, after, far } = map.marks;
  map.fit([...map.marks.near].map((id) => map.nodes.get(id)).filter(Boolean));
  reading = ids.join(" "); reads = "threads";
  const list = (set) => [...set].map((id) => bubbles.get(id)).filter(Boolean).sort((a, b) => far.get(a.id) - far.get(b.id) || b.uses - a.uses);
  show(element("h2", {}, "Threads of " + name),
    quiet(before.size || after.size
      ? number(before.size, "place leads", "places lead") + " here, and it leads on to " + number(after.size, "place", "places") + ". Lines into it are " + (document.documentElement.dataset.theme === "light" ? "teal" : "cyan") + ", lines out of it are " + (document.documentElement.dataset.theme === "light" ? "pink" : "yellow") + "; stronger colour means closer. Open groups to follow a thread inside them."
      : "Nothing on the map leads here or away from here. Open groups to see the threads inside them."),
    element("div", { className: "actions" }, button("Done", () => { stop(); mark(); overview(); })),
    after.size > 0 && element("h3", {}, "Leads to (" + after.size + ")"), ...listOf(list(after), (b) => choose(b.id)),
    before.size > 0 && element("h3", {}, "Comes from (" + before.size + ")"), ...listOf(list(before), (b) => choose(b.id)));
}

/* What could break */

const breaks = guard(async (key, name) => {
  const { items, more } = await ask("/api/impact?key=" + encodeURIComponent(key));
  stop();
  impact = { key, far: new Map(items.map((t) => [t.key, t.distance])) };
  reveal = [key, ...impact.far.keys()];
  selected = "";
  if (mode !== "map") await setMode("map");
  await load();
  map.fit([...map.marks.near].map((id) => map.nodes.get(id)).filter(Boolean));
  reading = "";
  const titles = ["", "Uses it directly", "One step further", "Two steps further", "Three steps further"];
  show(element("h2", {}, "If " + name + " changes"),
    quiet(number(items.length, "place", "places") + (more ? " or more" : "") + " could be affected, as far as kadi can see from the code and documents. Stronger colour means closer."),
    element("div", { className: "actions" }, button("Done", () => { stop(); find(key); })),
    ...[1, 2, 3, 4].flatMap((d) => {
      const list = items.filter((t) => t.distance === d);
      return list.length ? [element("h3", {}, titles[d] + " (" + list.length + ")"), ...list.slice(0, 100).map((t) => row(t)),
        list.length > 100 && quiet(number(list.length - 100, "more", "more") + ".")] : [];
    }));
});

/* Playing a flow */

const play = guard(async (key, name) => {
  const { steps, hidden, more } = await ask("/api/flow?key=" + encodeURIComponent(key));
  if (steps.length === 0) return say("It only calls code outside this folder.");
  stop();
  flow = { key, name, steps, hidden, more, at: -1, timer: 0 };
  await setMode("flow");
  await itemPanel(key);
  go(-1);
});

// showFlow brings every step on the map.
async function showFlow() {
  reveal = [flow.key, ...flow.steps.map((s) => s.key)];
  await load();
  map.fit([...new Set(reveal.map(bubbleOf))].map((id) => map.nodes.get(id)).filter(Boolean));
}

// player shows the buttons for the flow, under the map or the steps.
function player() {
  const box = $("player");
  box.hidden = !flow || mode !== "map" && mode !== "flow";
  if (box.hidden) return;
  const step = flow.steps[flow.at];
  const back = button("Back", () => { pause(); go(flow.at - 1); }), next = button("Next", () => { pause(); go(flow.at + 1); });
  back.disabled = flow.at < 0;
  next.disabled = flow.at === flow.steps.length - 1;
  const held = box.contains(document.activeElement) ? [...box.querySelectorAll("button")].indexOf(document.activeElement) : -1;
  box.replaceChildren(back, button(flow.timer ? "Pause" : "Play", () => (flow.timer ? pause() : run())), next,
    element("span", { title: step?.name || flow.name }, step ? flow.at + 1 + " of " + flow.steps.length + ": " + (step.name || step.path) : "Start: " + flow.name),
    mode === "map" ? button("Show the steps", guard(() => setMode("flow"))) : button("Show on the map", guard(() => setMode("map"))),
    button("Done", guard(async () => { const { key } = flow; stop(); if (mode === "flow") await views.show("flow"); else await find(key); })));
  if (held >= 0) box.querySelectorAll("button")[held]?.focus();
}

// go shows one step of the flow; -1 is the start.
function go(at) {
  flow.at = at;
  player();
  mark();
  if (mode === "flow") return $("board").querySelector(`[data-step="${at}"]`)?.scrollIntoView({ block: "center", behavior: calm ? "auto" : "smooth" });
  // Move the map only if the step is out of sight.
  const id = bubbleOf(at < 0 ? flow.key : flow.steps[at].key);
  if (at >= 0 && !map.sees(id)) map.lookAt(id);
}

function run() {
  if (flow.at === flow.steps.length - 1) go(-1);
  flow.timer = setInterval(() => {
    if (mode !== "map" && mode !== "flow") return pause();
    if (flow.at + 1 === flow.steps.length - 1) pause();
    go(flow.at + 1);
  }, 1400);
  player();
}

function pause() {
  clearInterval(flow.timer);
  flow.timer = 0;
  player();
}

// stop ends the flow and the impact.
function stop() {
  if (flow) clearInterval(flow.timer);
  flow = impact = traced = thread = null;
  player();
}

/* Searching */

let typing = 0, searches = 0;
const search = guard(async () => {
  const mine = ++searches, text = $("query").value.trim();
  if (!text) { $("results").hidden = true; return; }
  const found = await ask("/api/search?q=" + encodeURIComponent(text));
  if (mine !== searches) return;
  $("results").replaceChildren(...(found.length ? found.map((t) => row(t, { onclick: () => { stop(); pick(t.key); } })) : [quiet("Nothing found.")]));
  $("results").hidden = false;
});
$("query").addEventListener("input", () => {
  clearTimeout(typing);
  typing = setTimeout(search, 180);
});
$("query").addEventListener("focus", () => { $("results").hidden = !$("query").value.trim() || !$("results").children.length; });
$("query").addEventListener("keydown", async (e) => {
  if (e.key !== "Enter") return;
  clearTimeout(typing);
  await search();
  $("results").querySelector("button")?.focus();
});

/* Keys and buttons */

document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") { $("results").hidden = true; $("look").open = false; }
  if (e.altKey || e.metaKey || !$("welcome").hidden || e.target.closest("input, textarea, select")) return;
  if (e.ctrlKey) {
    if (e.key.toLowerCase() === "b") { $("explorer").click(); e.preventDefault(); }
    return;
  }
  const view = $("views").children[Number(e.key) - 1];
  if (view) view.click();
  else if (e.key === "/") { $("query").focus(); e.preventDefault(); }
  else if (e.key.toLowerCase() === "f" && mode === "map") map.fit();
  else if (e.key.toLowerCase() === "d") $("side").click();
});
document.addEventListener("pointerdown", (e) => {
  if (!$("find").contains(e.target)) $("results").hidden = true;
  if (!$("look").contains(e.target)) $("look").open = false;
});
for (const b of $("views").children) b.addEventListener("click", guard(async () => { await setMode(b.dataset.view); remember(); }));
for (const b of $("detail").children) {
  b.addEventListener("click", guard(async () => {
    stop();
    detail = b.dataset.detail;
    open = null; reveal = []; selected = "";
    await load({ level: detail });
    map.fit();
    overview();
    remember();
  }));
}
// The details panel: hide it, or drag its edge to make it wider or narrower.
function sidePanel() { $("side").ariaPressed = String(choices.panel !== "hide"); }
$("side").addEventListener("click", () => { choices.save("panel", choices.panel === "hide" ? "show" : "hide"); sidePanel(); });
{
  const edge = $("edge");
  const set = (width) => {
    const px = Math.round(Math.max(240, Math.min(innerWidth * 0.6, width))) + "px";
    document.documentElement.style.setProperty("--side", px);
    return px;
  };
  edge.addEventListener("pointerdown", (e) => {
    edge.setPointerCapture(e.pointerId);
    const start = e.clientX, width = $("panel").offsetWidth;
    let last = "";
    const move = (m) => { last = set(width + start - m.clientX); };
    edge.addEventListener("pointermove", move);
    edge.addEventListener("pointerup", () => { edge.removeEventListener("pointermove", move); if (last) choices.save("side", last); }, { once: true });
  });
  edge.addEventListener("dblclick", () => { choices.save("side", ""); document.documentElement.style.removeProperty("--side"); });
  edge.addEventListener("keydown", (e) => {
    const step = { ArrowLeft: 30, ArrowRight: -30 }[e.key];
    if (step) { choices.save("side", set($("panel").offsetWidth + step)); e.preventDefault(); }
  });
}
sidePanel();
// The folder tree: the same, on the left.
function sidebar() { $("explorer").ariaPressed = String(choices.tree !== "hide"); }
$("explorer").addEventListener("click", () => { choices.save("tree", choices.tree === "hide" ? "show" : "hide"); sidebar(); });
{
  const divide = $("divide");
  const set = (width) => {
    const px = Math.round(Math.max(180, Math.min(innerWidth * 0.4, width))) + "px";
    document.documentElement.style.setProperty("--left", px);
    return px;
  };
  divide.addEventListener("pointerdown", (e) => {
    divide.setPointerCapture(e.pointerId);
    const start = e.clientX, width = $("sidebar").offsetWidth;
    let last = "";
    const move = (m) => { last = set(width + m.clientX - start); };
    divide.addEventListener("pointermove", move);
    divide.addEventListener("pointerup", () => { divide.removeEventListener("pointermove", move); if (last) choices.save("left", last); }, { once: true });
  });
  divide.addEventListener("dblclick", () => { choices.save("left", ""); document.documentElement.style.removeProperty("--left"); });
  divide.addEventListener("keydown", (e) => {
    const step = { ArrowRight: 30, ArrowLeft: -30 }[e.key];
    if (step) { choices.save("left", set($("sidebar").offsetWidth + step)); e.preventDefault(); }
  });
}
sidebar();
$("tree").addEventListener("keydown", (e) => tree.key(e));
$("closer").addEventListener("click", () => map.zoom(1.4));
$("further").addEventListener("click", () => map.zoom(1 / 1.4));
$("fit").addEventListener("click", () => map.fit());

function applyLook() {
  map.settings = { lines: Number(choices.lines), by: choices.by };
  map.recolor();
  for (const name of ["theme", "lines", "text", "by", "close"]) $(name).value = choices[name];
}
for (const name of ["theme", "lines", "text", "by", "close"]) {
  $(name).addEventListener("change", guard(async () => {
    choices.save(name, $(name).value);
    applyLook();
    if (name === "lines" && mode === "layers") await views.show(mode);
  }));
}
for (const query of ["(prefers-color-scheme: light)", "(prefers-contrast: more)"]) {
  matchMedia(query).addEventListener("change", () => { choices.apply(); applyLook(); });
}

/* Back and forward */

// past keeps the places the user went to. Each one is also an entry in the
// browser's history, so Alt+Left, Alt+Right, the mouse's side buttons and the
// browser's own buttons go back and forward too.
const past = { places: new Map(), order: [], at: -1, next: 1, busy: false };

// here says where the user is: the view, what is open, the choice, the panel
// and the place on the map.
function here() {
  return { mode, detail, open: open && [...open], reveal: [...reveal], selected, reading, reads, group: views.group,
    camera: { ...(map.moving ? map.moving.to : map.camera) } };
}

const sameStep = (a, b) => JSON.stringify({ ...a, camera: 0 }) === JSON.stringify({ ...b, camera: 0 });

// remember adds where the user is now. A step that changes only the place on
// the map updates the last entry instead of adding one.
function remember() {
  if (past.busy) return;
  const now = here(), last = past.places.get(past.order[past.at]);
  if (last && sameStep(last, now)) { last.camera = now.camera; return; }
  const id = past.next++;
  past.order = past.order.slice(0, past.at + 1);
  past.order.push(id);
  past.places.set(id, now);
  past.at = past.order.length - 1;
  if (past.at === 0) history.replaceState({ kadi: id }, ""); else history.pushState({ kadi: id }, "");
  arrows();
}

// forget starts again, for another folder or a fresh graph.
function forget() {
  past.places.clear(); past.order = []; past.at = -1;
}

// settle keeps the place on the map when the user moves it by hand.
function settle() {
  const last = past.places.get(past.order[past.at]);
  if (last && !past.busy) last.camera = { ...map.camera };
}

function arrows() {
  $("back").disabled = past.at <= 0;
  $("forward").disabled = past.at >= past.order.length - 1;
}

// restore goes back to a place that remember kept.
const restore = guard(async (p) => {
  past.busy = true;
  try {
    stop();
    detail = p.detail; open = p.open && [...p.open]; reveal = [...p.reveal]; selected = p.selected; views.group = p.group;
    await load();
    await setMode(p.mode);
    if (p.mode === "map") map.move(p.camera, true);
    if (p.reads === "item") await itemPanel(p.reading);
    else if (p.reads === "facts") await groupFacts(p.reading);
    else if (p.reads === "group" && (bubbles.has(p.reading) || open.includes(p.reading))) groupPanel(p.reading);
    else overview();
  } finally {
    past.busy = false;
    arrows();
  }
});

addEventListener("popstate", (e) => {
  const id = e.state?.kadi, at = past.order.indexOf(id);
  if (at < 0) return arrows(); // from an earlier folder
  settle();
  past.at = at;
  arrows();
  restore(past.places.get(id));
});
$("back").addEventListener("click", () => history.back());
$("forward").addEventListener("click", () => history.forward());
$("picture").addEventListener("pointerup", settle);
$("picture").addEventListener("keyup", settle);
$("picture").addEventListener("wheel", () => { clearTimeout(past.wait); past.wait = setTimeout(settle, 250); }, { passive: true });

/* Starting */

map.onchoose = choose;
map.onthread = chooseThread;
map.oncircle = (id) => {
  if (flow || impact) return;
  selected = id;
  mark();
  groupPanel(id);
  remember();
};
map.onempty = () => {
  if (flow) return; // Done ends it
  stop();
  selected = "";
  mark();
  overview();
  remember();
};
map.start($("picture").firstElementChild);
applyLook();

const restart = guard(async () => {
  stop();
  open = null; reveal = []; selected = ""; detail = "folders";
  views.group = "folder:";
  await load({ fresh: true });
  await tree.reset();
  map.fit(null, true);
  overview();
  await setMode(mode);
  forget();
  remember();
});
$("reset").addEventListener("click", guard(async () => {
  if (desk.on) await desk.update();
  await restart();
}));

// The address holds a code that works once. It is swapped for a token that this
// tab keeps, so that the page can be reloaded.
guard(async () => {
  const code = location.hash.slice(1);
  history.replaceState(null, "", location.pathname + location.search);
  token = sessionStorage.getItem("token") || "";
  if (code) {
    const response = await fetch("/api/start", { method: "POST", body: code });
    if (response.ok) token = await response.text();
    else if (!token) throw new Error((await response.text()).trim());
    sessionStorage.setItem("token", token);
  }
  if (!token) throw new Error("Open this page with: kadi view");
  await (desk.on ? desk.start() : restart());
})();
