"use strict";

// The parts that only the desktop app has: opening folders, and terminals in
// which agents work. The app opens the page with ?app in its address.
const desk = {
  on: location.search === "?app",
  state: null,
  terminals: [], // {id, name, folder, screen, fit, box, tab, ended}
  shown: null,

  async start() {
    const style = element("link", { rel: "stylesheet", href: "lib/xterm.css" });
    document.head.append(style);
    for (const src of ["lib/xterm.min.js", "lib/xterm-addon-fit.min.js"]) {
      await new Promise((done, failed) => document.head.append(element("script", { src, onload: done, onerror: failed })));
    }
    for (const id of ["folder", "dock", "closing"]) $(id).hidden = false;
    document.body.classList.add("app");
    $("folder").addEventListener("click", () => this.welcome());
    this.sizing();
    this.state = await ask("/api/app/state");
    for (const t of this.state.terminals) this.attach(t, true); // after a reload
    this.bar();
    if (this.state.folder) return restart();
    if (this.state.start && this.state.key) return this.open(this.state.start);
    this.welcome();
  },

  // welcome shows what can be opened.
  async welcome() {
    const s = this.state = await ask("/api/app/state");
    const box = $("welcome");
    const parts = [element("h2", {}, s.folder ? "Open another folder" : "Welcome to kadi")];
    if (!s.key) {
      parts.push(element("p", {}, "Kadi encrypts everything that it stores. First, it needs a key, which is kept in the password store of this computer."),
        button("Create my key", guard(async () => {
          await ask("/api/app/key", {});
          await this.welcome();
          await this.backup();
        })));
      box.replaceChildren(...parts);
      box.hidden = false;
      return;
    }
    const choose = button("Choose a folder...", guard(async () => {
      const folder = await ask("/api/app/choose", {});
      if (folder) await this.open(folder);
    }));
    choose.className = "main";
    parts.push(element("p", {}, "Kadi reads the folder on this computer and shows how its code and documents fit together. The first time can take a while for a large folder."),
      element("div", { className: "actions" }, choose, s.folder && button("Back", () => { box.hidden = true; })));
    const list = [...new Set([s.suggest, ...s.recent])].filter((f) => f && f !== s.folder);
    if (list.length) {
      parts.push(element("h3", {}, "Open again"), ...list.map((folder) => {
        const name = folder.slice(Math.max(folder.lastIndexOf("\\"), folder.lastIndexOf("/")) + 1);
        return row({ kind: "folder", name }, { under: folder, onclick: guard(() => this.open(folder)) });
      }));
    }
    parts.push(element("h3", {}, "Agents on this computer"),
      ...s.agents.map((a) => element("p", { className: a.found ? "" : "quiet" }, element("b", {}, a.name), ". " + a.about + (a.found ? "." : ". Not installed."))),
      element("h3", {}, "Your key"), quiet("Without the key, what kadi stored can't be opened. Keep a copy somewhere safe."),
      button("Save a copy of the key...", guard(() => this.backup())));
    box.replaceChildren(...parts);
    box.hidden = false;
    choose.focus();
  },

  async backup() {
    const file = await ask("/api/app/backup", {});
    if (file) say("Saved as " + file + ". Anyone with this file can open your graphs, so move it off this computer.");
  },

  async open(folder) {
    const box = $("welcome");
    box.replaceChildren(element("h2", {}, "Reading the folder"), element("p", {}, folder), quiet("Nothing leaves this computer."));
    box.hidden = false;
    say("");
    let opened;
    try {
      opened = await ask("/api/app/open", { folder });
    } catch (problem) {
      await this.welcome();
      throw problem;
    }
    this.state = await ask("/api/app/state");
    box.hidden = true;
    this.bar();
    await restart();
    if (opened.known && (await this.update())) { // it changed since the last time
      await restart();
    }
  },

  // update reads the open folder again. It says whether anything changed.
  async update() {
    say("Looking for changes...");
    try {
      return await ask("/api/app/update", {});
    } finally {
      say("");
    }
  },

  /* Terminals */

  // bar shows the running terminals and what can be started.
  bar() {
    const tabs = this.terminals.map((t) => {
      t.tab = element("div", { className: t === this.shown ? "tab now" : "tab" },
        button(t.name + (t.ended ? " (ended)" : ""), () => this.show(t === this.shown ? null : t)),
        Object.assign(button("\u00d7", guard(() => this.stop(t))), { title: "Close", ariaLabel: "Close " + t.name }));
      t.tab.title = t.folder;
      return t.tab;
    });
    const start = this.state.folder ? this.state.agents.filter((a) => a.found)
      .map((a) => Object.assign(button("+ " + a.name, guard(() => this.run(a.id))), { title: a.about })) : [];
    $("tabs").replaceChildren(...tabs, element("span", { className: "quiet" }, start.length ? "Start in this folder:" : "Open a folder to start an agent in it."), ...start);
    $("grip").hidden = !this.shown;
    $("screens").hidden = !this.shown;
  },

  async run(agent) {
    const t = this.attach(await ask("/api/terminal/start", { agent, cols: 100, rows: 24 }));
    this.show(t);
  },

  // attach shows a terminal. If it has output from before, that may contain
  // questions to the terminal, which were answered then.
  attach(t, old) {
    t.catchingUp = old;
    t.box = element("div", { className: "screen", hidden: true });
    $("screens").append(t.box);
    t.screen = new Terminal({
      fontFamily: "'Cascadia Mono', Consolas, monospace", fontSize: 13, scrollback: 5000, allowProposedApi: false,
      minimumContrastRatio: 4.5, // also for grey text, on a dim screen
      theme: { background: "#0e1014", foreground: "#f6f7f9", cursor: "#f6f7f9", selectionBackground: "#3d5a80" },
    });
    t.fit = new FitAddon.FitAddon();
    t.screen.loadAddon(t.fit);
    t.screen.open(t.box);
    t.screen.attachCustomKeyEventHandler((e) => {
      if (!e.ctrlKey || e.altKey) return true;
      if (e.code === "KeyC" && (t.screen.hasSelection() || e.shiftKey)) {
        if (e.type === "keydown") navigator.clipboard.writeText(t.screen.getSelection()).then(() => t.screen.clearSelection());
        e.preventDefault();
        return false;
      }
      return e.code !== "KeyV"; // the page pastes by itself
    });
    // Keys go out one request after another, so that they stay in order.
    let keys = "", sending = false;
    t.screen.onData(async (data) => {
      if (t.catchingUp || t.ended) return;
      keys += data;
      if (sending) return;
      sending = true;
      try {
        while (keys && !t.ended) {
          const now = keys;
          keys = "";
          await ask("/api/terminal/write", { id: t.id, data: now });
        }
      } catch (problem) {
        say(problem.message);
      } finally {
        sending = false;
      }
    });
    t.screen.onResize(({ cols, rows }) => { if (!t.ended) ask("/api/terminal/size", { id: t.id, cols, rows }).catch(() => {}); });
    new ResizeObserver(() => { if (!t.box.hidden) t.fit.fit(); }).observe(t.box);
    this.terminals.push(t);
    this.follow(t);
    return t;
  },

  async follow(t) {
    let from = 0;
    while (this.terminals.includes(t)) {
      let part;
      try {
        part = await ask("/api/terminal/read?id=" + t.id + "&from=" + from);
      } catch {
        return; // it was closed
      }
      from = part.next;
      if (part.data) await new Promise((done) => t.screen.write(Uint8Array.from(atob(part.data), (c) => c.charCodeAt(0)), done));
      t.catchingUp = false;
      if (part.ended) {
        t.ended = true;
        t.screen.options.disableStdin = true;
        t.screen.write("\r\n\x1b[90m[The program ended.]\x1b[0m");
        this.bar();
        return;
      }
    }
  },

  show(t) {
    this.shown = t;
    for (const other of this.terminals) other.box.hidden = other !== t;
    this.bar();
    if (t) {
      t.fit.fit();
      t.screen.focus();
    }
  },

  async stop(t) {
    if (!t.ended && !(await this.decide({ title: "Close " + t.name + "?", text: "The program in it ends, and anything it hasn't saved is lost.",
      yes: "Close it", no: "Keep it" })).yes) return;
    t.ended = true;
    await ask("/api/terminal/stop", { id: t.id });
    this.terminals = this.terminals.filter((other) => other !== t);
    t.screen.dispose();
    t.box.remove();
    this.show(this.shown === t ? this.terminals.at(-1) || null : this.shown);
  },

  // decide asks a question in the look of the app, and answers {yes, again}:
  // again is true if the user ticked "Don't ask again". While it asks, the same
  // question is not asked twice.
  decide({ title, text, list = [], yes, no = "Cancel", offer = false }) {
    if (this.deciding) return this.deciding;
    const box = $("decide"), again = $("decide-again"), [stay, go] = box.querySelectorAll("button");
    $("decide-title").textContent = title;
    $("decide-text").textContent = text;
    $("decide-list").replaceChildren(...list.map((name) => element("li", {}, name)));
    $("decide-list").hidden = !list.length;
    again.hidden = !offer;
    again.firstElementChild.checked = false;
    stay.textContent = no;
    go.textContent = yes;
    box.returnValue = "";
    box.showModal();
    stay.focus(); // the safe answer
    return this.deciding = new Promise((done) => box.addEventListener("close", () => {
      this.deciding = null;
      done({ yes: box.returnValue === "yes", again: again.firstElementChild.checked });
    }, { once: true }));
  },

  // sizing lets the user change the height of the terminals.
  sizing() {
    const grip = $("grip");
    const set = (height) => {
      const most = innerHeight - 220;
      $("screens").style.height = Math.max(120, Math.min(most, height)) + "px";
    };
    grip.addEventListener("pointerdown", (e) => {
      grip.setPointerCapture(e.pointerId);
      const start = e.clientY, height = $("screens").offsetHeight;
      const move = (m) => set(height + start - m.clientY);
      grip.addEventListener("pointermove", move);
      grip.addEventListener("pointerup", () => grip.removeEventListener("pointermove", move), { once: true });
    });
    grip.addEventListener("keydown", (e) => {
      const step = { ArrowUp: 30, ArrowDown: -30 }[e.key];
      if (step) { set($("screens").offsetHeight + step); e.preventDefault(); }
    });
  },
};

// askToClose is called by the window when the user closes it while programs
// still run in the terminals. It answers true at once, so the window knows the
// page is asking, and closes the app only if the user says so.
function askToClose() {
  const quit = guard(() => ask("/api/app/quit", {}));
  if (choices.close === "now") { quit(); return true; }
  const names = desk.terminals.filter((t) => !t.ended).map((t) => t.name), one = names.length === 1;
  desk.decide({
    title: "Close kadi?",
    text: (one ? "This program is" : "These programs are") + " still running. Closing kadi stops " + (one ? "it" : "them") + ", and anything not saved is lost.",
    list: names, yes: "Close kadi", no: "Keep working", offer: true,
  }).then(({ yes, again }) => {
    if (!yes) return;
    if (again) { choices.save("close", "now"); $("close").value = "now"; }
    quit();
  });
  return true;
}
