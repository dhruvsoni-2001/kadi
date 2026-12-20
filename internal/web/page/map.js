"use strict";

// map draws the graph on a canvas: groups as circles, things as shapes, links as
// lines. It draws only names that have room, and more facts as they come closer.
const map = {
  canvas: null, pen: null,
  nodes: new Map(), // id: {b, kind, x, y, r, from}
  circles: [], lines: [], order: [],
  camera: { x: 0, y: 0, k: 1 },
  hidden: new Set(), // kinds that the user switched off
  hover: "", marks: null, moving: null, waiting: false, boxes: [], layouts: 0,
  colors: {}, settings: { lines: 1, by: "kind" },
  onchoose: () => {}, oncircle: () => {}, onempty: () => {}, onthread: () => {},

  start(canvas) {
    this.canvas = canvas;
    this.pen = canvas.getContext("2d");
    new ResizeObserver(() => this.resize()).observe(canvas.parentElement);
    this.listen();
    this.recolor();
  },

  // recolor reads the colours of the theme.
  recolor() {
    const style = getComputedStyle(document.documentElement);
    for (const name of ["space", "panel", "line", "text", "quiet", "folder", "file", "code", "type", "section", "more", "strong", "from", "rest", "faded"]) {
      this.colors[name] = style.getPropertyValue("--" + name).trim();
    }
    this.colors.size = parseFloat(style.fontSize);
    this.draw();
  },

  resize() {
    const { clientWidth: w, clientHeight: h } = this.canvas.parentElement;
    if (!w || !h) return;
    const first = !this.width, middle = first ? null : this.toWorld(this.width / 2, this.height / 2);
    const grow = first ? 1 : Math.min(w / this.width, h / this.height);
    this.width = w; this.height = h;
    const dots = devicePixelRatio || 1;
    this.canvas.width = Math.round(w * dots); this.canvas.height = Math.round(h * dots);
    // A picture drawn for a wide box is laid out again for a tall one, and the
    // other way round, so a narrow window does not get a thin strip.
    if (!first && this.input && (w > h * 1.25) !== this.wide) {
      this.set(this.input.bubbles, this.input.lines).then((done) => done && this.fit(null, true));
    } else if (first) this.fit(null, true);
    else {
      // Keep what was in view in view: the zoom follows the smaller side.
      const k = Math.max(0.02, Math.min(12, this.camera.k * grow));
      this.camera = { k, x: middle.x, y: middle.y };
    }
    this.paint(); // at once, because the canvas is now empty
  },

  toWorld(x, y) { return { x: (x - this.width / 2) / this.camera.k + this.camera.x, y: (y - this.height / 2) / this.camera.k + this.camera.y }; },
  toScreen(x, y) { return { x: (x - this.camera.x) * this.camera.k + this.width / 2, y: (y - this.camera.y) * this.camera.k + this.height / 2 }; },

  // set shows other bubbles. What was there before glides to its new place.
  // It says false if other bubbles came before it was done.
  async set(bubbles, lines) {
    const mine = ++this.layouts;
    const sized = bubbles.map((b) => ({ id: b.id, parent: b.parent, size: sizeOf(b) }));
    this.input = { bubbles, lines };
    this.wide = (this.width || 2) > (this.height || 1) * 1.25;
    const { places, circles } = await layOut(sized, lines, this.wide);
    if (mine !== this.layouts) return false;
    const before = this.nodes, circlesBefore = new Map(this.circles.map((c) => [c.id, c]));
    this.nodes = new Map(bubbles.map((b) => {
      const at = places.get(b.id);
      let from = before.get(b.id);
      for (let g = b.parent; !from && g; g = outer(g)) from = before.get(g) || circlesBefore.get(g);
      return [b.id, { b, kind: look(b.kind), ...at, from: from && { x: from.x, y: from.y, r: from.r } }];
    }));
    this.circles = circles.map((c) => ({ ...c, from: circlesBefore.get(c.id) || before.get(c.id) }));
    for (const c of this.circles) if (c.from) c.from = { x: c.from.x, y: c.from.y, r: c.from.r };
    this.order = [...this.nodes.values()].sort((a, b) => b.b.uses - a.b.uses || b.r - a.r);
    this.most = Math.log2(2 + Math.max(0, ...bubbles.map((b) => b.users)));
    const circleOf = new Map(this.circles.map((c) => [c.id, c]));
    const homes = (id) => {
      const list = [];
      for (let g = id; g && g !== "folder:"; g = outer(g)) list.unshift(circleOf.get(g));
      return list;
    };
    this.lines = lines.flatMap((l) => {
      const weight = (l.calls || 0) + (l.imports || 0) + (l.other || 0);
      const from = this.nodes.get(l.from), to = this.nodes.get(l.to);
      if (!weight && from.kind === "file") return []; // the circle of the file says this
      const kind = !weight ? "contains" : (l.calls || 0) >= Math.max(l.imports || 0, l.other || 0) ? "calls" : (l.imports || 0) >= (l.other || 0) ? "imports" : "mentions";
      // Lines between groups run past the middle of each group, so that those
      // with the same way come together.
      const a = homes(from.b.parent), b = homes(to.b.parent);
      let i = 0;
      while (i < a.length && a[i] === b[i]) i++;
      const by = a[i] || b[i] ? [a[i] || from, b[i] || to] : null;
      return [{ from, to, by, kind, counts: l, width: weight ? Math.min(4.5, 1.1 + Math.log10(weight)) : 1 }];
    });
    this.hover = "";
    if (before.size && !calm) this.glide = performance.now();
    this.draw();
    return true;
  },

  // fit moves the camera to a list of places, or to everything.
  fit(list, now) {
    const all = list || (this.circles.length ? [...this.circles.filter((c) => c.depth === 1), ...this.nodes.values()] : [...this.nodes.values()]);
    if (!all.length || !this.width) return;
    let [left, right, low, high] = [Infinity, -Infinity, Infinity, -Infinity];
    for (const { x, y, r } of all) {
      left = Math.min(left, x - r); right = Math.max(right, x + r); low = Math.min(low, y - r); high = Math.max(high, y + r);
    }
    const k = Math.min(list ? 3.2 : 4, (this.width - 110) / (right - left), (this.height - 130) / (high - low));
    this.move({ x: (left + right) / 2, y: (low + high) / 2 - 22 / k, k }, now); // the buttons are at the top
  },

  move(to, now) {
    if (now || calm) { this.camera = to; this.moving = null; } else this.moving = { from: { ...this.camera }, to, at: performance.now() };
    this.draw();
  },

  zoom(factor, x = this.width / 2, y = this.height / 2) {
    const fixed = this.toWorld(x, y), k = Math.max(0.02, Math.min(12, this.camera.k * factor));
    this.moving = null;
    this.camera = { k, x: fixed.x - (x - this.width / 2) / k, y: fixed.y - (y - this.height / 2) / k };
    this.draw();
  },

  // look shows one thing, close enough to read it.
  lookAt(id) {
    const n = this.nodes.get(id), c = this.circles.find((c) => c.id === id);
    if (c) this.fit([c]);
    else if (n) this.move({ x: n.x, y: n.y, k: Math.max(this.camera.k, 1.6) });
  },

  // sees says whether a thing is well inside the window.
  sees(id) {
    const n = this.nodes.get(id);
    if (!n) return true;
    const { x, y } = this.toScreen(n.x, n.y);
    return x > 60 && y > 60 && x < this.width - 60 && y < this.height - 80;
  },

  // mark brings some things forward: {main, near: Set of ids, steps: Set of
  // "from to", far: Map of id to distance}, or null.
  mark(marks) { this.marks = marks; this.draw(); },

  draw() {
    if (this.waiting || !this.width) return;
    this.waiting = true;
    requestAnimationFrame((now) => {
      this.waiting = false;
      let more = false;
      const ease = (t) => 1 - (1 - t) ** 3;
      if (this.moving) {
        const t = Math.min(1, (now - this.moving.at) / 420), { from, to } = this.moving, e = ease(Math.max(0, t));
        const k = from.k * (to.k / from.k) ** e;
        this.camera = { k, x: from.x + (to.x - from.x) * e, y: from.y + (to.y - from.y) * e };
        if (t < 1) more = true; else this.moving = null;
      }
      let part = 1;
      if (this.glide) {
        part = Math.min(1, Math.max(0, (now - this.glide) / 420));
        if (part < 1) more = true; else this.glide = 0;
        part = ease(part);
      }
      this.paint(part);
      if (more) this.draw();
    });
  },

  colorOf(n) {
    if (this.settings.by === "use" && n.kind !== "more") {
      const share = Math.round(100 * Math.log2(1 + n.b.users) / this.most);
      return `color-mix(in oklab, ${this.colors.strong} ${share}%, ${this.colors.faded})`;
    }
    return this.colors[n.kind];
  },

  paint(part = 1) {
    const { pen, colors, camera, width, height } = this, dots = devicePixelRatio || 1, k = camera.k;
    const marks = this.marks || (this.hover ? this.around(this.hover) : null);
    pen.setTransform(dots, 0, 0, dots, 0, 0);
    pen.fillStyle = colors.space;
    pen.fillRect(0, 0, width, height);
    const spot = (o) => {
      const f = part < 1 && o.from, v = f ? { x: f.x + (o.x - f.x) * part, y: f.y + (o.y - f.y) * part, r: f.r + (o.r - f.r) * part } : o;
      o.sx = (v.x - camera.x) * k + width / 2; o.sy = (v.y - camera.y) * k + height / 2; o.sr = v.r * k;
      o.seen = o.sx + o.sr > 0 && o.sy + o.sr > 0 && o.sx - o.sr < width && o.sy - o.sr < height;
    };
    for (const c of this.circles) {
      spot(c);
      if (!c.seen) continue;
      pen.beginPath();
      pen.arc(c.sx, c.sy, c.sr, 0, 7);
      const file = c.id.startsWith("file:"), here = marks?.main.has(c.id);
      pen.globalAlpha = file ? 0.09 : 0.06;
      pen.fillStyle = file ? colors.file : colors.folder;
      pen.fill();
      pen.globalAlpha = here ? 1 : file ? 0.75 : 0.6;
      pen.strokeStyle = here ? colors.strong : file ? colors.file : colors.folder;
      pen.lineWidth = here ? 2.5 : file ? 1 : 1.3;
      pen.stroke();
    }
    for (const n of this.order) {
      spot(n);
      n.sr = Math.max(marks?.main.has(n.b.id) ? 6 : marks?.near.has(n.b.id) && marks.near.size < 400 ? 4.5 : 2.6, n.sr);
      n.off = this.hidden.has(n.kind);
    }
    this.drawLines(marks);
    for (const back of [true, false]) { // faded things stay behind the others
      for (const n of this.order) {
        if (!n.seen || n.off || Boolean(marks && !marks.near.has(n.b.id)) !== back) continue;
        this.shape(n, back, marks);
      }
    }
    pen.globalAlpha = 1;
    this.drawNames(marks);
  },

  shape(n, faded, marks) {
    const { pen, colors } = this, r = n.sr;
    pen.globalAlpha = faded ? 0.5 : 1;
    pen.beginPath();
    if (n.kind === "file" || n.kind === "folder") pen.roundRect(n.sx - r * 0.88, n.sy - r * 0.88, r * 1.76, r * 1.76, r * 0.3);
    else if (n.kind === "type") { pen.moveTo(n.sx, n.sy - r * 1.15); pen.lineTo(n.sx + r * 1.15, n.sy); pen.lineTo(n.sx, n.sy + r * 1.15); pen.lineTo(n.sx - r * 1.15, n.sy); pen.closePath(); }
    else pen.arc(n.sx, n.sy, r, 0, 7);
    const distance = marks?.far?.get(n.b.id), tone = marks?.before?.has(n.b.id) ? colors.from : colors.strong;
    pen.fillStyle = distance ? `color-mix(in oklab, ${tone} ${[100, 72, 50, 36][distance - 1]}%, ${colors.space})` : this.colorOf(n);
    pen.fill();
    if (marks?.main.has(n.b.id)) {
      pen.strokeStyle = colors.space; pen.lineWidth = 2; pen.stroke();
      pen.beginPath(); pen.arc(n.sx, n.sy, r * 1.2 + 5, 0, 7);
      pen.strokeStyle = colors.strong; pen.lineWidth = 3; pen.stroke();
    } else if (r > 5) {
      pen.strokeStyle = colors.space; pen.lineWidth = 1.5; pen.stroke();
    }
    // A group shows how much is in it.
    if (n.b.items > 0 && n.b.group && r > 11) {
      pen.fillStyle = colors.space;
      pen.font = `600 ${Math.min(15, r * 0.7)}px system-ui, "Segoe UI", sans-serif`;
      pen.textAlign = "center"; pen.textBaseline = "middle";
      pen.fillText(n.b.items > 9999 ? Math.round(n.b.items / 1000) + "k" : n.b.items, n.sx, n.sy + 0.5);
    }
  },

  drawLines(marks) {
    const { pen, colors } = this, strong = this.settings.lines;
    const tint = { calls: colors.code, imports: colors.file, mentions: colors.section, contains: colors.folder };
    // Many lines at once would hide each other and the rest.
    const many = Math.min(1, Math.sqrt(500 / this.lines.length)), rest = many * colors.rest * (strong > 1 ? 1.35 : 1);
    const arrows = this.lines.length < 700;
    for (const l of this.lines) l.hit = null;
    for (const front of marks ? [false, true] : [false]) {
      for (const l of this.lines) {
        const { from: a, to: b } = l;
        if (this.hidden.has(l.kind) || a.off || b.off || !a.seen && !b.seen && (a.sx < 0 && b.sx < 0 || a.sy < 0 && b.sy < 0 || a.sx > this.width && b.sx > this.width || a.sy > this.height && b.sy > this.height)) continue;
        const main = marks ? marks.steps ? marks.steps.has(a.b.id + " " + b.b.id) : marks.main.has(a.b.id) || marks.main.has(b.b.id) || marks.far && marks.near.has(a.b.id) && marks.near.has(b.b.id) : false;
        if (marks && main !== front) continue;
        const x = b.sx - a.sx, y = b.sy - a.sy, length = Math.hypot(x, y);
        if (length < a.sr + b.sr + 2) continue;
        const bend = Math.min(0.14, 14 / length + 0.05), mx = (a.sx + b.sx) / 2 - y * bend, my = (a.sy + b.sy) / 2 + x * bend;
        let [px, py, qx, qy] = [mx, my, mx, my];
        if (l.by && this.lines.length > 250) {
          const [p, q] = l.by, share = 0.75;
          px = mx + (p.sx - mx) * share; py = my + (p.sy - my) * share; qx = mx + (q.sx - mx) * share; qy = my + (q.sy - my) * share;
        }
        const ends = (n, r, cx, cy) => { const ex = cx - n.sx, ey = cy - n.sy, e = Math.hypot(ex, ey) || 1; return [n.sx + ex / e * r, n.sy + ey / e * r]; };
        const size = l.width * strong * (main ? 1.35 : 0.5 + many / 2), head = arrows || main ? 4.5 + size * 1.6 : 0;
        const [x1, y1] = ends(a, a.sr, px, py), [x2, y2] = ends(b, b.sr * (b.kind === "type" ? 1.15 : 1) + 1, qx, qy), [x3, y3] = ends(b, b.sr + 1 + head, qx, qy);
        pen.globalAlpha = main ? 1 : marks ? Math.max(0.05, Math.min(0.25, 120 / this.lines.length)) : l.kind === "contains" ? rest * 0.8 : rest;
        // A traced thread shows its way: what leads in has one colour, what leads out another.
        pen.strokeStyle = pen.fillStyle = main && marks.up ? (marks.up.has(a.b.id + " " + b.b.id) ? colors.from : colors.strong) : tint[l.kind];
        l.hit = [x1, y1, px, py, qx, qy, x3, y3];
        pen.lineWidth = size;
        pen.setLineDash(l.kind === "contains" ? [2, 4] : []);
        pen.beginPath(); pen.moveTo(x1, y1); pen.bezierCurveTo(px, py, qx, qy, x3, y3); pen.stroke();
        if (head && l.kind !== "contains") {
          const ux = (x2 - x3) / head, uy = (y2 - y3) / head, w = head * 0.45;
          pen.beginPath(); pen.moveTo(x2, y2); pen.lineTo(x3 - uy * w, y3 + ux * w); pen.lineTo(x3 + uy * w, y3 - ux * w); pen.fill();
        }
      }
    }
    pen.setLineDash([]);
  },

  // drawNames writes the most important names first, and only where there is room.
  drawNames(marks) {
    const { pen, colors } = this, size = colors.size, boxes = this.boxes = [];
    const free = (b) => boxes.every((o) => b.x >= o.x + o.w || b.x + b.w <= o.x || b.y >= o.y + o.h || b.y + b.h <= o.y);
    const fonts = [`600 ${size}px system-ui, "Segoe UI", sans-serif`, `${size * 0.88}px system-ui, "Segoe UI", sans-serif`];
    const short = (text, most) => {
      if (pen.measureText(text).width <= most) return text;
      let [low, high] = [0, text.length];
      while (low < high) { const m = (low + high + 1) >> 1; if (pen.measureText(text.slice(0, m) + "…").width <= most) low = m; else high = m - 1; }
      return text.slice(0, low) + "…";
    };
    const write = (texts, places, { must, faded, edge }) => {
      let w = 0;
      const lines = texts.map((t, i) => {
        pen.font = fonts[Math.min(i, 1)];
        const text = short(t, i ? 250 : 300);
        w = Math.max(w, pen.measureText(text).width);
        return text;
      });
      const h = size * 1.35 + (lines.length - 1) * size * 1.25 + 4;
      w += 12;
      const boxesToTry = places(w, h);
      const inside = (b) => b.x >= 2 && b.x + b.w <= this.width - 2;
      const box = boxesToTry.find((b) => inside(b) && free(b)) || (must && (boxesToTry.find(inside) || boxesToTry[0]));
      if (!box) return false;
      boxes.push(box);
      pen.globalAlpha = faded ? 0.6 : 0.9;
      pen.fillStyle = colors.space;
      pen.beginPath(); pen.roundRect(box.x, box.y, w, h, 5); pen.fill();
      pen.globalAlpha = faded ? 0.75 : 1;
      if (edge) { pen.strokeStyle = edge; pen.lineWidth = 1.2; pen.stroke(); }
      pen.textAlign = "left"; pen.textBaseline = "top";
      lines.forEach((text, i) => {
        pen.font = fonts[Math.min(i, 1)];
        pen.fillStyle = i ? colors.quiet : colors.text;
        pen.fillText(text, box.x + 6, box.y + 3 + (i ? size * 1.35 + (i - 1) * size * 1.25 : 0));
      });
      pen.globalAlpha = 1;
      return true;
    };
    // Names keep off the larger shapes.
    for (const n of this.order) if (n.seen && !n.off && n.sr > 5) boxes.push({ x: n.sx - n.sr, y: n.sy - n.sr, w: 2 * n.sr, h: 2 * n.sr });
    const beside = (n) => (w, h) => {
      const d = n.sr + 4;
      return [{ x: n.sx + d, y: n.sy - h / 2, w, h }, { x: n.sx - w / 2, y: n.sy + d, w, h }, { x: n.sx - d - w, y: n.sy - h / 2, w, h }, { x: n.sx - w / 2, y: n.sy - d - h, w, h }];
    };
    const name = (n, must, faded) => {
      // Names of dots this small would hide the dots. An open file has its name
      // on its circle.
      if (!must && (n.sr < 5 || n.kind === "file" && n.b.parent === "file:" + n.b.path && n.sr < 14)) return false;
      const texts = [n.b.label];
      if (must || n.sr > 9) texts.push(facts(n.b));
      if ((must && n.b.id === this.hover || n.sr > 17) && n.b.about) texts.push(n.b.about);
      const edge = must ? colors.strong : texts.length > 2 ? colors.line : "";
      return write(texts, beside(n), { must, faded, edge }) || texts.length > 1 && write([n.b.label], beside(n), { faded });
    };
    const first = new Set(marks ? [...marks.main] : []);
    if (this.hover) first.add(this.hover);
    for (const id of first) { const n = this.nodes.get(id); if (n?.seen) name(n, true); }
    for (const c of [...this.circles].sort((a, b) => b.sr - a.sr)) {
      const file = c.id.startsWith("file:");
      if (!c.seen || c.sr < (file ? 24 : 30)) continue;
      const label = c.id.slice(Math.max(c.id.lastIndexOf("/"), c.id.indexOf(":")) + 1);
      pen.font = fonts[0];
      if (file && pen.measureText(label).width > c.sr * 2.6) continue;
      const top = Math.max(4, c.sy - c.sr);
      write([label], (w, h) => [{ x: c.sx - w / 2, y: top - h / 2 + (top === 4 ? h / 2 : 0), w, h }, { x: c.sx - w / 2, y: c.sy + c.sr - h / 2, w, h }],
        { edge: file ? colors.file : colors.folder });
    }
    let room = 260;
    if (marks) for (const n of this.order) if (n.seen && !n.off && marks.near.has(n.b.id) && !first.has(n.b.id) && room > 0 && name(n)) room--;
    for (const n of this.order) {
      if (room <= 0) break;
      if (!n.seen || n.off || first.has(n.b.id) || marks?.near.has(n.b.id)) continue;
      if (name(n, false, Boolean(marks))) room--;
    }
  },

  // trace marks everything that leads to the things in ids, and everything they
  // lead to, step by step: where something comes from and where it goes.
  trace(ids, most = 8) {
    const out = new Map(), into = new Map();
    for (const l of this.lines) {
      if (l.kind === "contains" || this.hidden.has(l.kind)) continue;
      (out.get(l.from.b.id) || out.set(l.from.b.id, []).get(l.from.b.id)).push(l);
      (into.get(l.to.b.id) || into.set(l.to.b.id, []).get(l.to.b.id)).push(l);
    }
    const chosen = new Set(ids), near = new Set(ids), far = new Map(), steps = new Set(), up = new Set(), after = new Set(), before = new Set();
    const walk = (links, forward) => {
      const seen = new Set(ids);
      let edge = [...ids];
      for (let depth = 1; edge.length && depth <= most; depth++) {
        const next = [];
        for (const id of edge) {
          for (const l of links.get(id) || []) {
            const other = forward ? l.to.b.id : l.from.b.id, key = l.from.b.id + " " + l.to.b.id;
            steps.add(key);
            if (!forward && !(chosen.has(l.from.b.id) && chosen.has(l.to.b.id))) up.add(key); // a chosen thread leads out
            if (seen.has(other)) continue;
            seen.add(other); near.add(other); next.push(other);
            (forward ? after : before).add(other);
            far.set(other, Math.min(far.get(other) || 9, depth, 4));
          }
        }
        edge = next;
      }
    };
    walk(out, true);
    walk(into, false);
    for (const id of ids) { far.delete(id); after.delete(id); before.delete(id); }
    for (const id of after) before.delete(id); // on both sides: it goes there too
    return { main: new Set(ids), near, far, steps, up, before, after };
  },

  // thread marks one line and its two ends.
  thread(from, to) {
    return { main: new Set([from, to]), near: new Set([from, to]), steps: new Set([from + " " + to]) };
  },

  // around marks a thing and what it is linked to.
  around(id) {
    const near = new Set([id]);
    for (const l of this.lines) {
      if (l.from.b.id === id) near.add(l.to.b.id);
      else if (l.to.b.id === id) near.add(l.from.b.id);
    }
    return { main: new Set([id]), near };
  },

  // at returns what is at a place on the screen: {node} or {circle}.
  at(x, y) {
    let best = null, least = 9;
    for (const n of this.order) {
      if (!n.seen || n.off) continue;
      const d = Math.hypot(n.sx - x, n.sy - y) - n.sr;
      if (d < least) { least = d; best = n; }
    }
    if (best) return { node: best.b.id };
    // A line is chosen near its curve, which is drawn as a cubic Bezier.
    let line = null, closest = 6;
    for (const l of this.lines) {
      if (!l.hit || l.kind === "contains") continue;
      const [x1, y1, px, py, qx, qy, x2, y2] = l.hit;
      if (x < Math.min(x1, px, qx, x2) - 6 || x > Math.max(x1, px, qx, x2) + 6 || y < Math.min(y1, py, qy, y2) - 6 || y > Math.max(y1, py, qy, y2) + 6) continue;
      for (let i = 0; i <= 20; i++) {
        const t = i / 20, u = 1 - t;
        const d = Math.hypot(u * u * u * x1 + 3 * u * u * t * px + 3 * u * t * t * qx + t * t * t * x2 - x,
          u * u * u * y1 + 3 * u * u * t * py + 3 * u * t * t * qy + t * t * t * y2 - y);
        if (d < closest) { closest = d; line = l; }
      }
    }
    if (line) return { line };
    for (let i = this.circles.length - 1; i >= 0; i--) {
      const c = this.circles[i];
      if (c.seen && Math.hypot(c.sx - x, c.sy - y) < c.sr) return { circle: c.id };
    }
    return {};
  },

  listen() {
    const { canvas } = this, held = new Map();
    let moved = 0;
    const place = (e) => { const box = canvas.getBoundingClientRect(); return { x: e.clientX - box.left, y: e.clientY - box.top }; };
    canvas.addEventListener("pointerdown", (e) => {
      if (e.button) return;
      canvas.setPointerCapture(e.pointerId);
      if (held.size === 0) moved = 0;
      held.set(e.pointerId, place(e));
    });
    canvas.addEventListener("pointermove", (e) => {
      const now = place(e), last = held.get(e.pointerId);
      if (!last) {
        const found = this.at(now.x, now.y), id = found.node || "";
        canvas.style.cursor = id || found.line ? "pointer" : "grab";
        if (id !== this.hover) { this.hover = id; this.draw(); }
        return;
      }
      moved += Math.hypot(now.x - last.x, now.y - last.y);
      if (held.size === 2) { // two fingers
        const other = [...held].find(([id]) => id !== e.pointerId)[1];
        const before = Math.hypot(last.x - other.x, last.y - other.y), after = Math.hypot(now.x - other.x, now.y - other.y);
        if (before > 5 && after > 5) this.zoom(after / before, other.x, other.y);
      } else if (moved > 4) {
        canvas.style.cursor = "grabbing";
        this.moving = null;
        this.camera = { ...this.camera, x: this.camera.x - (now.x - last.x) / this.camera.k, y: this.camera.y - (now.y - last.y) / this.camera.k };
        this.draw();
      }
      held.set(e.pointerId, now);
    });
    const release = (e) => {
      const at = held.get(e.pointerId);
      held.delete(e.pointerId);
      if (!at || held.size || moved > 4 || e.type === "pointercancel") return;
      const { node, circle, line } = this.at(at.x, at.y);
      if (node) this.onchoose(node); else if (line) this.onthread(line); else if (circle) this.oncircle(circle); else this.onempty();
    };
    canvas.addEventListener("pointerup", release);
    canvas.addEventListener("pointercancel", release);
    canvas.addEventListener("pointerleave", () => { if (this.hover) { this.hover = ""; this.draw(); } });
    canvas.addEventListener("wheel", (e) => {
      e.preventDefault();
      const { x, y } = place(e), step = e.deltaMode ? e.deltaY * 30 : e.deltaY;
      this.zoom(Math.exp(-Math.max(-160, Math.min(160, step)) * (e.ctrlKey ? 0.008 : 0.0022)), x, y);
    }, { passive: false });
    canvas.addEventListener("keydown", (e) => {
      if (e.altKey || e.ctrlKey || e.metaKey) return; // Alt+Left and Alt+Right go back and forward
      const step = 70 / this.camera.k, way = { ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step] }[e.key];
      if (way) this.move({ ...this.camera, x: this.camera.x + way[0], y: this.camera.y + way[1] }, true);
      else if (e.key === "+" || e.key === "=") this.zoom(1.25);
      else if (e.key === "-") this.zoom(0.8);
      else return;
      e.preventDefault();
    });
  },
};
