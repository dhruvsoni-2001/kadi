"use strict";

// The folder tree in the sidebar. A folder or file is read when it is first
// opened. What the map shows as chosen is marked here too.
const tree = {
  open: new Set(), inside: new Map(), now: "", drawn: 0,

  // reset forgets the folder that was read, and shows the top again.
  async reset() {
    this.open.clear();
    this.inside.clear();
    this.now = "";
    await this.draw();
    this.mark();
  },

  async read(id) {
    let found = this.inside.get(id);
    if (!found) {
      found = await ask("/api/inside?id=" + encodeURIComponent(id));
      // Folders first, then by name, as file explorers do.
      // A file has a bubble for the code that runs when it loads. In a tree that is the file itself.
      if (id.startsWith("file:")) found.bubbles = found.bubbles.filter((b) => b.kind !== "file");
      found.bubbles.sort((a, b) => (b.kind === "folder") - (a.kind === "folder") || a.label.localeCompare(b.label, undefined, { numeric: true }));
      this.inside.set(id, found);
    }
    return found;
  },

  async draw() {
    const mine = ++this.drawn, rows = [];
    const add = async (id, level) => {
      let found;
      try { found = await this.read(id); } catch (problem) {
        if (level === 1) throw problem;
        this.open.delete(id); // it is gone
        return;
      }
      for (const b of found.bubbles) {
        rows.push(this.row(b, level));
        if (b.group && this.open.has(b.id)) await add(b.id, level + 1);
      }
      if (found.more > 0) rows.push(element("p", { className: "quiet" }, number(found.more, "more", "more") + ". Search to find them."));
    };
    await add("folder:", 1);
    if (mine !== this.drawn) return;
    const box = $("tree"), held = box.contains(document.activeElement) ? document.activeElement.dataset.id : "";
    box.replaceChildren(...rows);
    for (const row of this.rows()) row.classList.toggle("now", row.dataset.id === this.now);
    this.tab(held);
    if (held) this.find(held)?.focus();
  },

  row(b, level) {
    const open = this.open.has(b.id);
    const twist = element("span", { className: "twist", ariaHidden: "true", textContent: b.group ? (open ? "\u25be" : "\u25b8") : "" });
    const row = element("button", { type: "button", role: "treeitem", tabIndex: -1, ariaLevel: String(level), title: b.path || b.label },
      twist, element("i", { className: look(b.kind) }), element("span", {}, b.label));
    if (b.group) row.ariaExpanded = String(open);
    row.dataset.id = b.id;
    row.style.paddingLeft = (level - 1) * 14 + 4 + "px";
    // The arrow only opens and closes. The name also shows the thing on the map.
    row.addEventListener("click", guard(async (e) => {
      if (b.group && (e.target === twist || open && b.id === this.now)) return this.toggle(b.id);
      this.now = b.id;
      if (b.group && !open) await this.toggle(b.id); else this.mark();
      await locate(b);
    }));
    return row;
  },

  async toggle(id) {
    if (!this.open.delete(id)) this.open.add(id);
    await this.draw();
  },

  rows() { return [...$("tree").querySelectorAll('[role="treeitem"]')]; },
  find(id) { return this.rows().find((row) => row.dataset.id === id); },

  // tab keeps one row reachable with the Tab key; the arrows move from there.
  tab(id) {
    const rows = this.rows(), at = rows.find((row) => row.dataset.id === (id || this.now)) || rows[0];
    for (const row of rows) row.tabIndex = row === at ? 0 : -1;
  },

  // mark shows what is chosen elsewhere, opening the folders around it.
  async mark(id = this.now, parent = "") {
    this.now = id;
    const around = [];
    for (let g = parent || (id && outer(id)); g && g !== "folder:"; g = outer(g)) if (!this.open.has(g)) around.push(g);
    if (around.length) {
      for (const g of around) this.open.add(g);
      await this.draw();
    }
    let shown = null;
    for (const row of this.rows()) {
      const now = row.dataset.id === id;
      row.classList.toggle("now", now);
      row.ariaSelected = String(now);
      if (now) shown = row;
    }
    this.tab();
    shown?.scrollIntoView({ block: "nearest" });
  },

  // key moves with the arrows, the way file explorers do.
  key(e) {
    const rows = this.rows(), row = e.target.closest('[role="treeitem"]'), at = rows.indexOf(row);
    if (at < 0) return;
    const level = Number(row.ariaLevel), group = row.ariaExpanded !== null;
    const move = (to) => {
      if (!to) return;
      for (const r of rows) r.tabIndex = -1;
      to.tabIndex = 0;
      to.focus();
    };
    const does = {
      ArrowDown: () => move(rows[at + 1]),
      ArrowUp: () => move(rows[at - 1]),
      Home: () => move(rows[0]),
      End: () => move(rows.at(-1)),
      ArrowRight: () => (row.ariaExpanded === "false" ? guard(() => this.toggle(row.dataset.id))() : move(group ? rows[at + 1] : null)),
      ArrowLeft: () => (row.ariaExpanded === "true" ? guard(() => this.toggle(row.dataset.id))()
        : move(rows.slice(0, at).findLast((r) => Number(r.ariaLevel) < level))),
    }[e.key];
    if (does) { e.preventDefault(); does(); }
  },
};
