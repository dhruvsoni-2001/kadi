"use strict";

// The views other than the map. Each one fills the board.
const views = {
  group: "folder:", kind: "", order: "uses",

  async show(view) {
    const parts = await this[view]();
    if (mode !== view) return; // another view was chosen meanwhile
    $("board").replaceChildren(...parts.filter(Boolean));
    $("board").scrollTop = 0;
    this.watch?.disconnect();
    this.after?.();
    this.after = null;
    this.mark();
  },

  // enter shows what is in a group, in the view that is open.
  enter(id) {
    return guard(async () => {
      this.group = id;
      selected = id === "folder:" ? "" : id;
      if (mode === "list" || mode === "flow") await setMode("layers"); else await this.show(mode);
      if (selected) await groupFacts(id); else overview();
      remember();
    })();
  },

  // place is the way back to the groups around this one.
  place() {
    const parts = [];
    for (let g = this.group; g; g = outer(g)) {
      const name = g === "folder:" ? $("name").textContent : g.slice(Math.max(g.lastIndexOf("/"), g.indexOf(":")) + 1), id = g;
      parts.unshift(parts.length ? button(name, () => this.enter(id)) : element("b", {}, name));
    }
    return element("div", { className: "trail" }, ...parts.flatMap((p, i) => (i ? ["/", p] : [p])));
  },

  // inside asks for a group, and steps into a folder that has only one thing.
  async inside() {
    for (;;) {
      let found;
      try {
        found = await ask("/api/inside?id=" + encodeURIComponent(this.group));
      } catch (problem) {
        if (this.group === "folder:") throw problem;
        this.group = "folder:"; // it is gone
        continue;
      }
      if (found.bubbles.length !== 1 || !found.bubbles[0].group) return found;
      this.group = found.bubbles[0].id;
    }
  },

  card(b, ...more) {
    const c = element("button", { type: "button", className: "card " + look(b.kind) }, element("b", {}, b.label || b.name || b.path), ...more);
    c.dataset.id = b.id || b.key;
    if (b.group && b.id) {
      // Open goes inside at once. It runs before the card's own click.
      c.append(element("span", { className: "open", ariaHidden: "true" }, "Open \u203a"));
      c.addEventListener("click", (e) => { if (e.target.closest(".open")) { e.stopImmediatePropagation(); this.enter(b.id); } });
      c.addEventListener("dblclick", () => this.enter(b.id));
    }
    return c;
  },

  // choose reads one thing and, for a group, opens it the second time.
  choose(b) {
    return guard(async () => {
      if (b.group && selected === b.id) return this.enter(b.id);
      selected = b.id;
      this.mark();
      if (b.group) await groupFacts(b.id); else await itemPanel(b.key);
      remember();
    })();
  },

  // mark shows what is chosen.
  mark() {
    const board = $("board"), playing = mode === "flow" && flow;
    for (const e of board.querySelectorAll("[data-id]")) e.classList.toggle("now", playing ? Number(e.dataset.step) === flow.at : e.dataset.id === selected);
    const layers = board.querySelector(".layers");
    if (!layers) return;
    const near = new Set();
    for (const p of layers.querySelectorAll("path")) {
      const on = p.dataset.from === selected || p.dataset.to === selected;
      p.classList.toggle("now", on);
      if (on) near.add(p.dataset.from).add(p.dataset.to);
    }
    layers.classList.toggle("some", near.size > 0);
    for (const c of layers.querySelectorAll(".card")) c.classList.toggle("near", near.has(c.dataset.id));
  },

  /* Layers */

  async layers() {
    const { group, bubbles: all, lines, more } = await this.inside();
    const weigh = (l) => (l.calls || 0) + (l.imports || 0) + (l.other || 0);
    const links = lines.filter(weigh);
    const linked = new Set(links.flatMap((l) => [l.from, l.to]));
    // Something that uses another thing stands above it. In a circle of uses,
    // the weakest link doesn't count.
    const below = new Map(all.map((b) => [b.id, []]));
    const reaches = (from, to, seen = new Set()) => from === to || !seen.has(from) && Boolean(seen.add(from)) && below.get(from).some((n) => reaches(n, to, seen));
    for (const l of links) if (!reaches(l.to, l.from)) below.get(l.from).push(l.to);
    const depth = new Map(all.map((b) => [b.id, 0]));
    for (let changed = true; changed;) {
      changed = false;
      for (const [id, list] of below) for (const n of list) if (depth.get(n) <= depth.get(id)) { depth.set(n, depth.get(id) + 1); changed = true; }
    }
    const rows = [];
    for (const b of all) if (linked.has(b.id)) (rows[depth.get(b.id)] ||= []).push(b);
    // Cards stand near what they are linked to, so that fewer lines cross.
    const where = new Map();
    for (const row of rows) {
      const wishes = new Map(row.map((b) => {
        const above = links.filter((l) => l.to === b.id && where.has(l.from)).map((l) => where.get(l.from));
        return [b.id, above.length ? above.reduce((x, y) => x + y, 0) / above.length : 0.5];
      }));
      row.sort((a, b) => wishes.get(a.id) - wishes.get(b.id) || b.uses - a.uses);
      row.forEach((b, i) => where.set(b.id, (i + 0.5) / row.length));
    }
    const make = (b) => {
      const c = this.card(b, b.about && element("small", {}, b.about), element("small", {}, facts(b)));
      c.onclick = () => this.choose(b);
      if (b.group) c.title = "Open goes inside. Double-click or choose it again does too";
      return c;
    };
    const alone = all.filter((b) => !linked.has(b.id));
    const box = element("div", { className: "layers" }, ...rows.map((row) => element("div", { className: "layer" }, ...row.map(make))));
    if (rows.length) this.after = () => this.join(box, links, weigh);
    return [this.place(), element("h2", {}, "Layers"),
      quiet(rows.length ? "Each card uses cards below it. Choose a card to see its links. Open goes inside a folder or file."
        : all.length ? (all.some((b) => /\.(html?|css|svg)$/i.test(b.path || b.label || "")) ? "Kadi can't read links in HTML and CSS files yet, so they show none here. " : "Nothing here links to anything else in the same place. ")
          + "Open goes inside a folder or file." : "There is nothing in here."),
      rows.length > 0 && box,
      alone.length > 0 && element("h3", {}, rows.length ? "No links to the others here" : group.kind === "file" ? "In this file" : "In this folder"),
      alone.length > 0 && element("div", { className: "layer" }, ...alone.map(make)),
      more > 0 && quiet(number(more, "more thing is", "more things are") + " not shown. The list has more.")];
  },

  // join draws the lines between cards, again whenever the cards move.
  join(box, links, weigh) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    box.prepend(svg);
    const cards = new Map([...box.querySelectorAll(".card")].map((c) => [c.dataset.id, c]));
    const paths = links.map((l) => {
      const p = document.createElementNS(svg.namespaceURI, "path");
      p.setAttribute("class", (l.calls || 0) >= Math.max(l.imports || 0, l.other || 0) ? "calls" : (l.imports || 0) >= (l.other || 0) ? "imports" : "mentions");
      p.setAttribute("stroke-width", Math.min(6, 1.4 + Math.log2(weigh(l)) / 2) * map.settings.lines);
      p.dataset.from = l.from; p.dataset.to = l.to;
      svg.append(p);
      return p;
    });
    const draw = () => {
      const base = box.getBoundingClientRect();
      for (const p of paths) {
        const a = cards.get(p.dataset.from).getBoundingClientRect(), b = cards.get(p.dataset.to).getBoundingClientRect();
        const down = b.top >= a.bottom, same = !down && b.bottom > a.top;
        const x1 = a.left + a.width / 2 - base.left, x2 = b.left + b.width / 2 - base.left;
        const y1 = (same || down ? a.bottom : a.top) - base.top, y2 = (down ? b.top : b.bottom) - base.top;
        const pull = same ? 34 : (y2 - y1) / 2;
        p.setAttribute("d", `M${x1} ${y1}C${x1} ${y1 + pull} ${x2} ${same ? y2 + pull : y2 - pull} ${x2} ${y2}`);
      }
    };
    this.watch = new ResizeObserver(draw);
    this.watch.observe(box);
    draw();
  },

  /* Running order */

  async flow() {
    if (flow) return this.steps();
    const [starts, used] = await Promise.all([ask("/api/entries"), ask("/api/list?kind=function&order=uses")]);
    if (!starts.length && !used.items.length) {
      return [element("h2", {}, "Running order"), quiet("There is no code here that kadi can follow. It reads Go, JavaScript, TypeScript and Python. For documents, use Map or Layers.")];
    }
    const names = { main: "Programs", test: "Tests" };
    const groups = new Map();
    for (const s of starts) {
      const title = names[s.entry] || "Runs by itself: " + s.entry;
      groups.set(title, [...(groups.get(title) || []), s]);
    }
    const choices = (list) => element("div", { className: "layer" }, ...list.map((t) => {
      const c = this.card(t, element("small", {}, t.path));
      c.onclick = () => play(t.key, t.label || t.name || t.path);
      return c;
    }));
    const place = (title) => ({ Programs: -1, Tests: 1 })[title] || 0;
    const order = [...groups].sort(([a], [b]) => place(a) - place(b));
    return [element("h2", {}, "Running order"), quiet("Choose where to start. Kadi then shows what runs first, next and last."),
      ...order.flatMap(([title, list]) => [element("h3", {}, title + " (" + list.length + ")"), choices(list.slice(0, 24)),
        list.length > 24 && quiet(number(list.length - 24, "more is", "more are") + " not shown. Search for a name to find it.")]),
      used.items.length > 0 && element("h3", {}, "Functions with the most links"),
      used.items.length > 0 && choices(used.items.slice(0, 16))];
  },

  steps() {
    const start = this.card({ key: flow.key, kind: "function", name: flow.name }, element("small", {}, "The start"));
    start.dataset.step = -1;
    start.onclick = () => { pause(); go(-1); };
    const rows = flow.steps.map((s, i) => {
      const tags = tagsOf(s);
      const c = this.card(s, element("small", {}, s.path + (s.line ? ":" + s.line : "")),
        tags.length > 0 && element("div", { className: "tags" }, ...tags.map((t) => element("span", { className: t.startsWith("if: ") ? "if" : "" }, t))));
      c.dataset.step = i;
      c.onclick = guard(async () => { pause(); go(i); await itemPanel(s.key); });
      const branch = element("div", { className: s.guess ? "branch guess" : "branch" }, c);
      branch.style.marginLeft = 22 + 34 * (s.depth - 1) + "px";
      return element("div", { className: "step" }, element("span", {}, String(i + 1)), branch);
    });
    return [element("h2", {}, "What " + flow.name + " runs"),
      quiet("From top to bottom, in the order the code says. The card above and to the left is the caller. Steps with a condition may not run."),
      element("div", { className: "steps" }, element("div", { className: "step" }, element("span", {}, ""), start), ...rows),
      flow.hidden > 0 && quiet(number(flow.hidden, "call", "calls") + " to libraries or unknown code are not shown."),
      flow.more && quiet("There is more. Choose a step and play what it runs, to go deeper.")];
  },

  /* Size */

  async size() {
    const { bubbles: all, more } = await this.inside();
    const bySize = (found) => found.filter((b) => b.length > 0).sort((a, b) => b.length - a.length);
    const list = bySize(all);
    // The largest groups also show what is in them.
    const within = new Map(await Promise.all(list.slice(0, 16).filter((b) => b.group).map(async (b) =>
      [b.id, bySize((await ask("/api/inside?id=" + encodeURIComponent(b.id))).bubbles)])));
    const most = Math.log2(2 + Math.max(0, ...list.map((b) => b.users)));
    const box = element("div", { className: "blocks" });
    const draw = () => {
      const { clientWidth: w, clientHeight: h } = box;
      if (!w || !h) return;
      box.replaceChildren(...blocks(list.map((b) => b.length), w, h).map((r, i) => {
        const b = list[i];
        const put = (e, b, r) => {
          const share = Math.min(40, Math.round(40 * Math.log2(1 + b.users) / most));
          Object.assign(e.style, { left: r.x + "px", top: r.y + "px", width: r.w + "px", height: r.h + "px", background: `color-mix(in oklab, var(--file) ${share}%, var(--raised))` });
          e.title = b.label + ": " + facts(b);
          e.dataset.id = b.id;
          return e;
        };
        const head = element("button", { type: "button", onclick: () => this.choose(b) }, element("b", {}, b.label), r.h > 60 && element("small", {}, facts(b)));
        const parts = within.get(b.id), top = 50, e = put(element("div", {}, head), b, r);
        if (parts?.length && r.w > 130 && r.h > 110) {
          e.append(element("div", {}, ...blocks(parts.map((p) => p.length), r.w - 18, r.h - top - 16).map((r, j) =>
            put(element("button", { type: "button", onclick: () => this.choose(parts[j]) }, r.w > 46 && r.h > 20 ? parts[j].label : ""), parts[j], r))));
        }
        return e;
      }));
      this.mark();
    };
    this.after = () => {
      this.watch = new ResizeObserver(draw);
      this.watch.observe(box);
    };
    return [this.place(), element("h2", {}, "Size"),
      quiet("A larger block has more lines. A bluer block is used more by others. Choose a block to read about it, and again to open it."
        + (more ? " " + number(more, "thing is", "things are") + " not shown." : "")),
      list.length ? box : quiet("There is nothing to measure here.")];
  },

  /* List */

  async list() {
    const { items, total } = await ask("/api/list?kind=" + encodeURIComponent(this.kind) + "&order=" + this.order);
    const again = guard(() => this.show("list"));
    const kinds = { "": "Everything", folder: "Folders", file: "Files", function: "Functions", method: "Methods", class: "Classes", type: "Types", interface: "Interfaces", section: "Document sections" };
    const kind = element("select", { ariaLabel: "Kind", onchange: () => { this.kind = kind.value; again(); } },
      ...Object.entries(kinds).map(([value, text]) => element("option", { value, selected: value === this.kind }, text)));
    const heads = [["name", "Name"], ["", "Where"], ["length", "Lines"], ["users", "Used by"], ["uses", "All links"]].map(([order, text], i) => {
      const now = order === this.order;
      const th = element("th", { scope: "col", className: i > 1 ? "n" : "" },
        order ? button(text + (now ? (i ? " ↓" : " ↑") : ""), () => { this.order = order; again(); }) : text);
      if (now) th.ariaSort = i ? "descending" : "ascending";
      return th;
    });
    const rows = items.map((b) => {
      const name = element("button", { type: "button", onclick: () => this.choose(b) }, element("i", { className: look(b.kind) }), b.label);
      const tr = element("tr", {}, element("td", {}, name), element("td", { className: "quiet" }, b.path),
        ...[b.length, b.users, b.uses].map((n) => element("td", { className: "n" }, n.toLocaleString())));
      tr.dataset.id = b.id;
      return tr;
    });
    return [element("h2", {}, "List"), element("div", { className: "actions" }, element("label", {}, "Show ", kind)),
      quiet(number(total, "thing", "things") + (total > items.length ? ". The first " + items.length + " are shown." : ".")),
      element("table", {}, element("thead", {}, element("tr", {}, ...heads)), element("tbody", {}, ...rows))];
  },
};

// tagsOf says in words what is special about a step.
function tagsOf(s) {
  const timing = { deferred: "at the end", concurrent: "at the same time", callback: "only if called back" };
  return [s.condition && "if: " + s.condition, timing[s.timing], s.loop && "repeats", s.guess && s.timing !== "callback" && "a guess",
    s.repeated && "its steps are shown above"].filter(Boolean);
}

// blocks divides a rectangle by size, with blocks as square as possible. The
// sizes must go from large to small.
function blocks(sizes, width, height) {
  const total = sizes.reduce((a, b) => a + b, 0), places = [];
  const areas = sizes.map((s) => s / total * width * height);
  let x = 0, y = 0, w = width, h = height;
  for (let i = 0; i < areas.length;) {
    const side = Math.min(w, h);
    let count = 0, sum = 0, worst = Infinity;
    while (i + count < areas.length) {
      const next = sum + areas[i + count];
      const ratio = Math.max(side * side * areas[i] / (next * next), next * next / (side * side * areas[i + count]));
      if (ratio > worst) break;
      worst = ratio; sum = next; count++;
    }
    const thick = sum / side;
    let along = 0;
    for (let j = i; j < i + count; j++) {
      const length = areas[j] / thick;
      places.push(w >= h ? { x, y: y + along, w: thick, h: length } : { x: x + along, y, w: length, h: thick });
      along += length;
    }
    if (w >= h) { x += thick; w -= thick; } else { y += thick; h -= thick; }
    i += count;
  }
  return places;
}
