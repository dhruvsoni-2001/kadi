"use strict";

const $ = (id) => document.getElementById(id);
const colors = { folder: "#9c9c9c", more: "#6f6f6f", file: "#338ced", code: "#00a888", type: "#00a888", section: "#e76624" };
const shapes = { folder: "square", file: "square", type: "diamond" };
const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;
const wholePicture = { x: 0.5, y: 0.5, ratio: 1, angle: 0 };

// look says how to draw a kind of node.
function look(kind) {
  if (kind in colors) return kind;
  return kind === "function" || kind === "method" ? "code" : "type";
}

let token = "";
let open = null; // groups that the user opened; null: let the server choose
let reveal = []; // nodes that must show
let bubbles = new Map();
let selected = ""; // the id of a bubble
let flow = null; // {key, steps, at, timer, rows, buttons}
let asked = 0; // counts pictures, so that a late answer is ignored
const graph = new graphology.DirectedGraph();
let renderer = null;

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

function say(text) { $("message").textContent = text; }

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

/* The picture */

const weigh = (l) => (l.calls || 0) + (l.imports || 0) + (l.other || 0);

function sizeOf(b) {
  if (b.kind === "more") return 6;
  return b.group ? Math.min(30, 7 + 2.6 * Math.log2(1 + b.items)) : Math.min(15, 4 + 1.5 * Math.log2(1 + b.uses));
}

// outer returns the group around a group.
function outer(id) {
  if (!id || id === "folder:") return "";
  const path = id.slice(id.indexOf(":") + 1);
  return "folder:" + path.slice(0, Math.max(0, path.lastIndexOf("/")));
}

// within says whether a bubble is somewhere inside an open group.
function within(b, group) {
  for (let g = b.parent; g; g = outer(g)) if (g === group) return true;
  return false;
}

// load asks for a picture and draws it.
async function load(fresh) {
  const mine = ++asked;
  const view = await ask("/api/view", { open, reveal, fresh: Boolean(fresh) });
  if (mine !== asked) return;
  document.title = view.name + " - kadi";
  $("name").textContent = view.name;
  if (open === null) open = view.open;
  say(view.bubbles.length === 0 ? desk.on ? "There is nothing to show in this folder." : "This graph is empty. Run kadi index first." : view.cut ? "The thinnest lines are left out." : "");

  // New bubbles start where the group was that they came out of, or in the
  // middle of the bubbles that they now stand for.
  const places = new Map();
  const sums = new Map();
  graph.forEachNode((id, a) => {
    places.set(id, a);
    for (let g = bubbles.get(id).parent; g; g = outer(g)) {
      const s = sums.get(g) || { x: 0, y: 0, n: 0 };
      sums.set(g, { x: s.x + a.x, y: s.y + a.y, n: s.n + 1 });
    }
  });
  for (const [g, s] of sums) if (!places.has(g)) places.set(g, { x: s.x / s.n, y: s.y / s.n });
  const started = new Map();
  const nodes = view.bubbles.map((b) => {
    let at = places.get(b.id);
    if (!at) {
      let source = b.parent;
      while (source && !places.has(source)) source = outer(source);
      const n = started.get(b.parent) || 0;
      started.set(b.parent, n + 1);
      at = around(places.get(source) || { x: 0, y: 0 }, n);
    }
    return { id: b.id, parent: b.parent, size: sizeOf(b), x: at.x, y: at.y };
  });
  arrange(nodes, view.lines, 700);

  bubbles = new Map(view.bubbles.map((b) => [b.id, b]));
  if (!bubbles.has(selected)) selected = "";
  graph.clear();
  for (const n of nodes) {
    const b = bubbles.get(n.id), kind = look(b.kind);
    graph.addNode(n.id, { x: n.x, y: n.y, size: n.size, label: b.label, color: colors[kind], shape: shapes[kind] || "circle" });
  }
  for (const l of view.lines) {
    const weight = weigh(l);
    graph.addDirectedEdge(l.from, l.to, { weight, size: weight ? Math.min(5, 0.8 + Math.log10(weight)) : 0.6 });
  }
  if (!renderer) renderer = draw();
  mark();
}

function draw() {
  const parts = Sigma.rendering;
  const r = new Sigma(graph, $("picture"), {
    settings: {
      labelDensity: 1.4, labelRenderedSizeThreshold: 5, minCameraRatio: 0.02, maxCameraRatio: 4, stagePadding: 60,
      doubleClickZoomingRatio: 1,
    },
    primitives: {
      nodes: { shapes: [parts.sdfCircle(), parts.sdfSquare(), parts.sdfDiamond()] },
      edges: { paths: [parts.pathCurved(), parts.pathLoop()], extremities: [parts.extremityArrow()], layers: [parts.layerPlain()] },
    },
    styles: {
      nodes: {
        x: { attribute: "x" }, y: { attribute: "y" }, size: { attribute: "size" },
        shape: { attribute: "shape" }, color: { attribute: "color" }, label: { attribute: "label" },
        opacity: (_, state) => (state.dim ? 0.18 : 1),
        depth: (_, state) => (state.isHovered || state.main ? "topNodes" : "nodes"),
        labelColor: "#efefef", labelSize: 12, labelFont: "system-ui, 'Segoe UI', sans-serif",
        labelVisibility: (_, state) => (state.isHovered || state.main ? "visible" : state.dim ? "hidden" : "auto"),
        backdropVisibility: (_, state) => (state.isHovered || state.main ? "visible" : "hidden"),
        backdropColor: "#26272b", backdropBorderColor: (_, state) => (state.main ? "#efefef" : "#5a5b60"),
        backdropBorderWidth: 1, backdropShadowColor: "rgba(0, 0, 0, 0.6)", backdropShadowBlur: 10, backdropPadding: 5,
        cursor: "pointer",
      },
      edges: {
        size: { attribute: "size" }, path: "curved", head: "arrow",
        color: (a, state) => (state.main ? "#efefef" : a.weight ? "#7c7e86" : "#4a4b51"),
        opacity: (a, state) => (state.main ? 0.95 : state.dim ? 0.06 : 0.45),
        depth: (_, state) => (state.main ? "topEdges" : "edges"),
      },
      stage: { background: "#101114" },
    },
  });
  // The picture also changes size without the window, such as for a terminal.
  new ResizeObserver(([e]) => { if (e.contentRect.width && e.contentRect.height) r.resize(); }).observe($("picture"));
  r.on("clickNode", ({ node }) => choose(node));
  r.on("clickStage", () => { stop(); selected = ""; mark(); overview(); });
  return r;
}

// mark dims what has nothing to do with the selection or the flow.
function mark() {
  const main = new Set(), near = new Set(), mainLines = new Set();
  if (flow) {
    near.add(bubbleOf(flow.key));
    for (const s of flow.steps) near.add(bubbleOf(s.key));
    const step = flow.steps[flow.at];
    main.add(bubbleOf(step ? step.key : flow.key));
    if (step) mainLines.add(graph.directedEdge(bubbleOf(step.from), bubbleOf(step.key)));
  } else if (selected) {
    main.add(selected);
    near.add(selected);
    graph.forEachNeighbor(selected, (id) => near.add(id));
    graph.forEachEdge(selected, (id, a) => { if (a.weight) mainLines.add(id); });
  }
  const some = near.size > 0;
  graph.forEachNode((id) => renderer.setNodeState(id, { main: main.has(id), dim: some && !near.has(id) }));
  graph.forEachEdge((id, _, from, to) => renderer.setEdgeState(id, {
    main: mainLines.has(id), dim: some && !mainLines.has(id) && !(flow && near.has(from) && near.has(to)),
  }));
}

// bubbleOf returns the bubble that shows a node. A closed file stands for the
// node of that file.
function bubbleOf(key) {
  if (bubbles.has(key)) return key;
  for (const b of bubbles.values()) if (b.key === key) return b.id;
  return "";
}

function move(state) {
  if (calm) renderer.getCamera().setState(state);
  else renderer.getCamera().animate(state, { duration: 450 });
}

// lookAt moves the picture to a bubble, or to everything in an open group.
function lookAt(id) {
  const ids = bubbles.has(id) ? [id] : [...bubbles.values()].filter((b) => within(b, id)).map((b) => b.id);
  if (ids.length === 0) return;
  renderer.refresh(); // the new places count from now on
  const places = ids.map((i) => renderer.graphToFramedGraph(graph.getNodeAttributes(i)));
  const xs = places.map((p) => p.x), ys = places.map((p) => p.y);
  const [left, right, low, high] = [Math.min(...xs), Math.max(...xs), Math.min(...ys), Math.max(...ys)];
  const ratio = ids.length === 1 ? Math.min(renderer.getCamera().ratio, 0.5) : Math.min(1.1, Math.max(0.15, 1.3 * Math.max(right - left, high - low)));
  move({ x: (left + right) / 2, y: (low + high) / 2, ratio });
}

/* Opening, closing and choosing */

const openGroup = guard(async (id) => {
  stop();
  if (!open.includes(id)) open = [...open, id];
  selected = "";
  await load();
  lookAt(id);
  groupPanel(id);
});

const closeGroup = guard(async (id) => {
  stop();
  open = open.filter((g) => g !== id && !within({ parent: g }, id));
  reveal = [];
  await load();
  selected = id;
  mark();
  groupPanel(id);
});

// choose opens a group and selects anything else.
const choose = guard(async (id) => {
  const b = bubbles.get(id);
  if (b.kind === "more") {
    if (!open.includes(b.parent) && b.parent !== "folder:") return openGroup(b.parent);
    return say("This group has too much to show at once. Search for what you need, and it will appear.");
  }
  if (b.group) return openGroup(id);
  say("");
  stop();
  selected = id;
  mark();
  if (b.key) await itemPanel(b.key); else groupPanel(id);
});

// find shows a node that may not be in the picture yet.
const find = guard(async (key) => {
  $("results").hidden = true;
  stop();
  if (!bubbles.has(key)) {
    reveal = [key];
    await load();
  }
  selected = bubbleOf(key);
  if (!selected) throw new Error("This is no longer in the graph. Reload the page.");
  mark();
  lookAt(selected);
  await itemPanel(key);
});

/* The panel */

function show(...children) {
  $("panel").replaceChildren(...children.filter(Boolean));
  $("panel").scrollTop = 0;
}

// row shows a thing as a button. The second line is where it is, unless under
// says something else.
function row(thing, { right = "", under = thing.path + (thing.line ? ":" + thing.line : ""), onclick = () => find(thing.key) } = {}) {
  return element("button", { type: "button", className: "row", onclick },
    element("i", { className: look(thing.kind) }), element("b", {}, thing.name || thing.path),
    element("small", {}, right), element("small", { className: "under" }, under));
}

// trail shows the groups around something. Choosing one closes it.
function trail(id) {
  const parts = [];
  for (let g = id; g && g !== "folder:"; g = outer(g)) {
    const name = g.slice(g.indexOf(":") + 1);
    const label = name.slice(name.lastIndexOf("/") + 1), group = g;
    parts.unshift(bubbles.has(g) ? label
      : Object.assign(button(label, () => closeGroup(group)), { title: "Close " + name }));
  }
  return element("div", { className: "trail" }, ...parts.flatMap((p, i) => (i ? ["/", p] : [p])));
}

// listOf shows bubbles as text, for people who can't use the picture.
function listOf(list) {
  return [...list].sort((a, b) => b.uses - a.uses).slice(0, 60).map((b) => row({ kind: b.kind, name: b.label }, {
    right: b.group ? number(b.items, "item", "items") : "", under: "", onclick: () => choose(b.id),
  }));
}

function overview() {
  let items = 0;
  for (const b of bubbles.values()) items += b.items || (b.kind === "file" ? 0 : 1);
  show(element("h2", {}, $("name").textContent), quiet(number(items, "item", "items") + " in this graph."),
    quiet("Choose a square to open it, and anything else to read it. Larger means more inside, or more links."),
    element("h3", {}, "In the picture"), ...listOf(bubbles.values()));
}

function groupPanel(id) {
  const b = bubbles.get(id), path = id.slice(id.indexOf(":") + 1);
  const inside = [...bubbles.values()].filter((c) => within(c, id));
  const own = inside.find((c) => c.kind === "file" && "file:" + c.path === id);
  show(trail(outer(id)), element("h2", {}, path.slice(path.lastIndexOf("/") + 1)),
    element("div", { className: "actions" },
      b ? button("Open", () => openGroup(id)) : button("Close", () => closeGroup(id)),
      own && button("About this file", () => choose(own.id))),
    b && quiet(number(b.items, "item", "items") + " inside, " + number(b.uses, "link", "links") + " to and from it."),
    inside.length > 0 && element("h3", {}, "Inside"), ...listOf(inside));
}

async function itemPanel(key) {
  const item = await ask("/api/item?key=" + encodeURIComponent(key));
  if (flow || selected !== bubbleOf(key)) return; // something else was chosen meanwhile
  const isFile = item.kind === "file";
  const code = item.code.map((text, i) => {
    const line = element("span", {}, text);
    line.dataset.line = (item.line || 1) + i;
    return line;
  });
  show(trail(isFile ? outer("file:" + item.path) : "file:" + item.path), element("h2", {}, item.name || item.path),
    quiet(item.kind + (item.line ? ", line " + item.line : "") + (item.entry ? ", can start here (" + item.entry + ")" : "")),
    element("div", { className: "actions" },
      item.related.some((r) => r.title === "Calls") && button("Play what it runs", () => play(key, item.name || item.path)),
      button("Show in picture", () => lookAt(bubbleOf(key)))),
    item.doc && element("p", {}, item.doc),
    ...item.related.flatMap((r) => [
      element("h3", {}, r.title + " (" + r.items.length + (r.more ? "+" : "") + ")"), ...r.items.map((t) => row(t)),
    ]),
    code.length > 0 && element("h3", {}, item.kind === "section" ? "Text" : "Code"),
    code.length > 0 && element("pre", { tabIndex: 0 }, ...code),
    item.codeMore > 0 && quiet(number(item.codeMore, "more line", "more lines") + " in " + item.path));
}

/* Playing a flow */

const timing = { deferred: "at the end", concurrent: "at the same time", callback: "only if called back" };

const play = guard(async (key, name) => {
  const answer = await ask("/api/flow?key=" + encodeURIComponent(key));
  if (answer.steps.length === 0) return say("It only calls code outside this folder.");
  reveal = [key, ...answer.steps.map((s) => s.key)];
  await load();
  const rows = answer.steps.map((s, i) => {
    const notes = [timing[s.timing], s.loop && "repeats", s.condition && "if: " + s.condition,
      s.guess && s.timing !== "callback" && "a guess", s.repeated && "its steps are shown above"].filter(Boolean).join("; ");
    const r = row(s, { right: String(i + 1), under: notes || undefined, onclick: () => { pause(); go(i); } });
    r.style.paddingLeft = 6 + 12 * (s.depth - 1) + "px";
    return r;
  });
  const buttons = {
    back: button("Back", () => { pause(); go(flow.at - 1); }),
    run: button("Pause", () => (flow.timer ? pause() : run())),
    next: button("Next", () => { pause(); go(flow.at + 1); }),
  };
  flow = { key, steps: answer.steps, at: -1, timer: 0, rows, buttons };
  show(element("h2", {}, "What " + name + " runs"),
    quiet("In the order the code says. Steps with a condition may not run."),
    element("div", { className: "actions" }, buttons.back, buttons.run, buttons.next, button("Done", () => find(key))),
    ...rows,
    answer.hidden > 0 && quiet(number(answer.hidden, "call", "calls") + " to libraries or unknown code are not shown."),
    answer.more && quiet("There is more. Play one of these functions to go deeper."));
  move(wholePicture);
  go(-1);
  run();
});

// go shows one step of the flow; -1 is the start.
function go(at) {
  flow.at = at;
  flow.rows.forEach((r, i) => r.classList.toggle("now", i === at));
  flow.buttons.back.disabled = at < 0;
  flow.buttons.next.disabled = at === flow.steps.length - 1;
  flow.rows[at]?.scrollIntoView({ block: "nearest" });
  mark();
  // Move the picture only if the step is out of sight.
  const place = graph.getNodeAttributes(bubbleOf(at < 0 ? flow.key : flow.steps[at].key));
  const { x, y } = renderer.graphToViewport(place), { width, height } = renderer.getDimensions();
  if (at >= 0 && (x < 40 || y < 40 || x > width - 40 || y > height - 40)) {
    const target = renderer.graphToFramedGraph(place);
    move({ x: target.x, y: target.y });
  }
}

function run() {
  if (flow.at === flow.steps.length - 1) go(-1);
  flow.timer = setInterval(() => {
    go(flow.at + 1);
    if (flow.at === flow.steps.length - 1) pause();
  }, 1400);
  flow.buttons.run.textContent = "Pause";
}

function pause() {
  clearInterval(flow.timer);
  flow.timer = 0;
  flow.buttons.run.textContent = "Play";
}

function stop() {
  if (flow) pause();
  flow = null;
}

/* Searching */

let typing = 0, searches = 0;
const search = guard(async () => {
  const mine = ++searches, text = $("query").value.trim();
  if (!text) { $("results").hidden = true; return; }
  const found = await ask("/api/search?q=" + encodeURIComponent(text));
  if (mine !== searches) return;
  $("results").replaceChildren(...(found.length ? found.map((t) => row(t)) : [quiet("Nothing found.")]));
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
document.addEventListener("keydown", (e) => { if (e.key === "Escape") $("results").hidden = true; });
document.addEventListener("pointerdown", (e) => { if (!$("find").contains(e.target)) $("results").hidden = true; });

/* Starting */

const restart = guard(async () => {
  stop();
  open = null; reveal = []; selected = "";
  await load(true);
  overview();
  if (renderer) move(wholePicture);
});
$("reset").addEventListener("click", guard(async () => {
  if (desk.on) await desk.update();
  await restart();
}));
$("fit").addEventListener("click", () => { if (renderer) move(wholePicture); });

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
