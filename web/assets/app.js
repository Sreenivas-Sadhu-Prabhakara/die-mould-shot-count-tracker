/* Die and mould shot counts: the local interface.
 * Every figure is worked out by the Go package behind /api. This file sends
 * what was typed and draws the answers, always as text and never as markup. */
(function () {
  "use strict";

  function byId(id) { return document.getElementById(id); }
  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function put(parent) { for (var i = 1; i < arguments.length; i++) if (arguments[i]) parent.appendChild(arguments[i]); return parent; }
  function count(n, tool) { return n === null ? "not known" : Number(n).toLocaleString(tool.reg.currency === "INR" ? "en-IN" : "en-US"); }
  function when(stamp) { return stamp ? stamp.slice(0, 16).replace("T", " ") : ""; }
  function button(label, about, onClick) {
    var b = el("button", "tbtn", label);
    b.type = "button"; b.setAttribute("aria-label", label + ": " + about); b.addEventListener("click", onClick);
    return b;
  }
  function flash(msg, level) {
    var box = byId("flash");
    box.textContent = msg; box.className = "flash " + (level || ""); box.hidden = !msg;
    if (msg) box.scrollIntoView({ block: "nearest" });
  }
  function nowStamp() { var d = new Date(); return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16); }
  function sentence(text) { return text.charAt(0).toUpperCase() + text.slice(1).replace(/\.$/, "") + "."; }
  function chip(level, words) { return el("span", "chip " + level, words); }

  var S = null;
  var STATUS = { red: "Act now", amber: "Look at this", green: "On schedule" };
  function tool(id) { return S.tools.filter(function (t) { return t.id === Number(id); })[0]; }
  function label(t) { return t.reg.code + " · " + t.reg.name; }
  function inUse() { return S.tools.filter(function (t) { return !t.removed && !t.retired; }); }
  function kept() { return S.tools.filter(function (t) { return !t.removed; }); }

  function api(path, body) {
    var opts = body ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : {};
    return fetch(path, opts).then(function (res) {
      return res.json().then(function (data) {
        if (!res.ok) throw new Error(data.error || "the program answered " + res.status);
        return data;
      });
    }, function () { throw new Error("The program is not answering. Check that it is still running"); });
  }

  function load() {
    return api("api/state").then(function (s) { S = s; draw(); }).catch(function (e) { flash("Could not load the register. " + sentence(e.message), "bad"); });
  }

  /* ---------- asking ---------- */

  // ask resolves to null when the user goes back, or to the reason typed.
  function ask(title, text, yes, wantReason) {
    var d = byId("ask");
    byId("ask-title").textContent = title; byId("ask-text").textContent = text; byId("ask-yes").textContent = yes;
    byId("ask-field").hidden = !wantReason;
    byId("ask-reason").required = !!wantReason; byId("ask-reason").value = "";
    d.returnValue = "no"; d.showModal();
    return new Promise(function (done) {
      d.addEventListener("close", function () { done(d.returnValue === "yes" ? byId("ask-reason").value : null); }, { once: true });
    });
  }

  /* ---------- sending ---------- */

  function send(entry) {
    entry.by = byId("by").value;
    return api("api/entry", entry).then(function (res) {
      if (!res.confirm) return res.entry;
      return ask("Is this right?", "Not saved yet: " + res.confirm.replace(/[.?]$/, "") + (/\?$/.test(res.confirm) ? "?" : "."), "Save it anyway").then(function (yes) {
        if (yes === null) return null;
        entry.confirm = true;
        return send(entry);
      });
    });
  }

  function saved(id, words) {
    return load().then(function () {
      var t = tool(id);
      var urgent = t && !t.retired && !t.removed ? t.flags.filter(function (f) { return f.level === "red"; }) : [];
      flash(words + (urgent.length ? " " + label(t) + " needs attention: " + urgent.map(function (f) { return f.text; }).join(". ") + "." : ""), urgent.length ? "bad" : "ok");
    });
  }

  function resetForm(form) {
    form.reset(); form.replacing = null;
    form.querySelectorAll("select[data-tool]").forEach(function (s) { s.disabled = false; });
    form.querySelector(".fixing").hidden = true;
    form.querySelector(".fixing input").required = false;
    form.timed = false;
    freshen();
    shape();
  }

  // A page left open all day must not stamp an evening run with the morning's
  // time, so a time the user has not set follows the clock.
  function freshen() {
    document.querySelectorAll("form[data-kind]").forEach(function (f) { if (!f.timed) f.elements.at.value = nowStamp(); });
  }

  document.querySelectorAll("form[data-kind]").forEach(function (form) {
    var kind = form.dataset.kind;
    var box = el("div", "fixing"), input = el("input"), l = el("label", null, "Why is it being changed"), f = el("div", "field");
    box.hidden = true; input.type = "text"; input.maxLength = 300; input.id = kind + "-reason"; l.htmlFor = input.id;
    put(box, el("p"), put(f, l, input), button("Stop correcting", "leave the entry as it is", function () { resetForm(form); }));
    form.insertBefore(box, form.firstChild);

    form.elements.at.addEventListener("input", function () { form.timed = true; });
    form.addEventListener("submit", function (ev) {
      ev.preventDefault();
      freshen();
      var fields = {};
      form.querySelectorAll("[name]").forEach(function (n) { if (!n.disabled && n.name !== "at") fields[n.name] = n.value; });
      var pick = form.querySelector("select[data-tool]");
      var save = form.querySelector("[type=submit]");
      save.disabled = true;
      send({ kind: kind, tool: pick ? Number(pick.value) : 0, at: form.elements.at.value, fields: fields, replace: form.replacing || 0, reason: input.value }).then(function (e) {
        if (!e) return null;
        resetForm(form);
        if (pick) pick.value = String(e.tool);
        return saved(e.tool, "Saved as entry #" + e.seq + ".");
      }).catch(function (e) { flash("Not saved. " + sentence(e.message), "bad"); }).then(function () { save.disabled = false; });
    });
  });

  /* ---------- correcting and removing ---------- */

  var HOME = { tool: "tools", run: "run", plan: "work", work: "work", move: "place", revise: "tools", retire: "tools" };

  function typed(e) {
    function s(v) { return v === null || v === undefined ? "" : String(v); }
    function money(v) { return v === null || v === undefined ? "" : Math.floor(v / 100) + "." + ("0" + (v % 100)).slice(-2); }
    function meter(m) { return m ? { reading: s(m.reading), oldLast: s(m.oldLast), newStart: m.oldLast === undefined ? "" : s(m.newStart || 0) } : {}; }
    var o;
    switch (e.kind) {
    case "tool":
      o = Object.assign({}, e.reg, { life: s(e.reg.life), cost: money(e.reg.cost), opening: e.reg.basis === "unknown" ? "" : s(e.reg.opening), counterStart: e.reg.hasCounter ? s(e.reg.counterStart) : "" });
      break;
    case "run": o = Object.assign({}, e.run, { basis: e.run.parts ? "parts" : "shots", quantity: s(e.run.parts || e.run.shots) }, meter(e.run.meter)); break;
    case "plan": o = Object.assign({}, e.plan, { since: s(e.plan.since) }); break;
    case "work": o = Object.assign({}, e.work, { plan: e.work.plan ? s(e.work.plan) : "repair", cost: money(e.work.cost) }, meter(e.work.meter)); break;
    case "revise": o = Object.assign({}, e.revise, { addCost: e.revise.addCost ? money(e.revise.addCost) : "" }); break;
    default: o = e[e.kind];
    }
    return o;
  }

  function correct(e) {
    var form = byId(e.kind + "-form");
    resetForm(form);
    var pick = form.querySelector("select[data-tool]");
    if (pick) { // a retired tool is not in the list, but its entries can still be corrected
      choose(pick, String(e.tool));
      if (pick.value !== String(e.tool)) { option(pick, String(e.tool), label(tool(e.tool)) + " (retired)"); pick.value = String(e.tool); }
      pick.disabled = true;
    }
    form.replacing = e.id;
    shape();
    var values = typed(e), plan = byId("work-plan");
    if (e.kind === "work" && e.work.plan && !Array.prototype.some.call(plan.options, function (o) { return o.value === values.plan; })) option(plan, values.plan, e.work.title + " (plan stopped)");
    form.querySelectorAll("[name]").forEach(function (n) { if (n.name !== "at") n.value = values[n.name] === undefined ? "" : values[n.name]; });
    form.elements.at.value = e.at;
    form.timed = true;
    form.querySelectorAll("details").forEach(function (d) { d.open = !!values.oldLast; });
    shape();
    form.querySelector(".fixing p").textContent = "Correcting entry #" + e.id + ". The first version stays in the history.";
    form.querySelector(".fixing input").value = "";
    form.querySelector(".fixing input").required = true;
    form.querySelector(".fixing").hidden = false;
    show(HOME[e.kind]);
    form.scrollIntoView();
    form.querySelector(".fixing input").focus();
  }

  function remove(e, words) {
    ask(words + "?", "It stops counting, but stays in the history with your name and reason.", words, true).then(function (reason) {
      if (reason === null) return null;
      return send({ kind: e.kind, tool: e.tool, replace: e.id, void: true, reason: reason }).then(function () { return saved(e.tool, "Entry #" + e.id + " no longer counts."); });
    }).catch(function (err) { flash("Not removed. " + sentence(err.message), "bad"); });
  }

  function acts(e, about, removeWords) {
    return put(el("td", "acts"), button("Correct", about, function () { correct(e); }), button(removeWords || "Remove", about, function () { remove(e, (removeWords || "Remove") + " entry #" + e.id); }));
  }

  function current(t, id) { return t.history.filter(function (h) { return h.entry.id === id && h.state === "current"; })[0].entry; }

  /* ---------- forms that change shape ---------- */

  // The counter fields are the same on the run and the maintenance forms.
  ["run", "work"].forEach(function (kind) {
    var box = byId(kind + "-by-counter");
    function field(name, words, hint, required) {
      var l = el("label", null, words + " "), i = el("input"), f = el("div", "field");
      i.type = "text"; i.inputMode = "numeric"; i.id = kind + "-" + name; i.name = name; i.required = required; l.htmlFor = i.id;
      if (hint) l.appendChild(el("span", "hint", hint));
      return put(f, l, i);
    }
    var d = el("details", "assumptions");
    put(d, el("summary", null, "The counter was changed, reset or stuck"),
      el("p", "hint", "Enter the last reading of the old counter. If it stuck or was reset without a note, add your best figure for the shots it missed."),
      put(el("div", "row2"), field("oldLast", "Old counter's last reading", "", false), field("newStart", "New counter started at", "blank = 0", false)));
    put(box, put(el("div", "row2"), field("reading", kind === "run" ? "Counter reading at the end" : "Counter reading when the job was done", "", true), el("div", "field")), put(el("div", "field"), d));
  });

  function enable(box, on) { box.hidden = !on; box.querySelectorAll("input,select").forEach(function (n) { n.disabled = !on; }); }
  function whole(text) { var v = text.replace(/,/g, "").trim(); return /^\d+$/.test(v) ? Number(v) : 0; }

  function shape() {
    var t = tool(byId("run-tool").value);
    var byCounter = !!t && t.counter !== null;
    enable(byId("run-by-count"), !byCounter); enable(byId("run-by-counter"), byCounter);
    byId("run-standing").textContent = !t ? "" : (t.count === null ? "Total not known; " + count(t.logged, t) + " shots recorded here" : count(t.count, t) + " shots so far") +
      (byCounter ? ". Counter last read " + count(t.counter, t) : "") + (t.lastRun ? ". Last run logged " + when(t.lastRun) : ". No run logged yet") + ".";
    var parts = byId("run-basis").value === "parts";
    byId("run-parts-hint").hidden = !parts;
    byId("run-quantity-label").textContent = parts ? "All parts made" : "How many";
    var made = whole(byId("run-quantity").value), cavities = t ? whole(byId("run-cavities").value) || t.reg.cavities : 0;
    byId("run-sum").textContent = t && parts && made && !byCounter ? count(made, t) + " parts ÷ " + cavities + " cavities = " + count(Math.ceil(made / cavities), t) + " shots" : "";

    var w = tool(byId("work-tool").value), plan = byId("work-plan"), was = plan.value;
    enable(byId("work-by-counter"), !!w && w.counter !== null);
    plan.replaceChildren(); option(plan, "", "Choose…");
    if (w) w.plans.forEach(function (p) { option(plan, String(p.id), p.title); });
    option(plan, "repair", "Repair, not on a plan");
    choose(plan, was);

    var unknown = byId("tool-basis").value === "unknown";
    byId("tool-opening").disabled = unknown;
    if (unknown) byId("tool-opening").value = "";
  }
  ["run-tool", "run-basis", "work-tool", "tool-basis"].forEach(function (id) { byId(id).addEventListener("change", shape); });
  ["run-quantity", "run-cavities"].forEach(function (id) { byId(id).addEventListener("input", shape); });

  function option(select, value, words) { var o = el("option", null, words); o.value = value; select.appendChild(o); }
  function choose(select, value) { if (Array.prototype.some.call(select.options, function (o) { return o.value === value; })) select.value = value; }

  /* ---------- drawing ---------- */

  function draw() {
    byId("data-file").textContent = S.dataFile;
    document.querySelectorAll("select[data-tool]").forEach(function (s) {
      var was = s.value;
      s.replaceChildren(); option(s, "", "Choose…");
      (s.dataset.tool === "all" ? S.tools : inUse()).forEach(function (t) { option(s, String(t.id), label(t) + (t.removed ? " (removed)" : t.retired ? " (retired)" : "")); });
      choose(s, was);
    });
    var type = byId("tool-type"), was = type.value;
    type.replaceChildren(); option(type, "", "Choose…");
    S.types.forEach(function (x) { option(type, x, x); });
    choose(type, was);
    freshen();
    drawBoard(); drawPlans(); drawPlaces(); drawCosts(); drawTools(); drawHistory(); shape();
  }

  function heading(t, level, words) { return put(el("h3"), el("span", null, t.reg.code), el("span", "name", t.reg.name), chip(level, words)); }

  function shotsText(t) {
    if (t.count === null) return count(t.logged, t) + " shots recorded here, plus an unknown number before";
    return count(t.count, t) + " shots" + (t.reg.basis === "estimated" ? " (starting count estimated)" : "") + (t.fromParts ? ", " + count(t.fromParts, t) + " of them worked out from parts" : "");
  }

  function drawBoard() {
    var rank = { red: 0, amber: 1, green: 2 }, tools = inUse();
    tools.sort(function (a, b) { return rank[a.level] - rank[b.level] || a.reg.code.localeCompare(b.reg.code); });
    var counts = byId("board-counts"); counts.replaceChildren();
    if (tools.length) Object.keys(STATUS).forEach(function (level) {
      counts.appendChild(put(el("div"), el("b", null, tools.filter(function (t) { return t.level === level; }).length), document.createTextNode(STATUS[level])));
    });
    byId("board-empty").hidden = tools.length > 0;
    byId("board-list").replaceChildren.apply(byId("board-list"), tools.map(function (t) {
      var ul = el("ul");
      t.flags.forEach(function (f) { ul.appendChild(el("li", null, f.text)); });
      var place = el("p", "facts", "At " + t.location + ", recorded " + when(t.locatedAt) + ". ");
      if (t.locationNote) place.appendChild(el("span", "warned", t.locationNote + "."));
      return put(el("li"), heading(t, t.level, STATUS[t.level]), ul,
        el("p", "facts", shotsText(t) + ". " + t.lifeText.charAt(0).toUpperCase() + t.lifeText.slice(1) + ". " + (t.lastRun ? "Last run logged " + when(t.lastRun) : "No run logged yet") + "."), place);
    }));
  }

  function row(cells) { var tr = el("tr"); cells.forEach(function (c) { tr.appendChild(typeof c === "object" ? c : el("td", null, c)); }); return tr; }
  function num(text) { return el("td", "num", text); }
  function toolCell(t) { return put(el("td"), el("strong", null, t.reg.code), el("span", "small", t.reg.name)); }
  function none(columns, words) { var c = el("td", null, words); c.colSpan = columns; return row([c]); }
  function fill(id, rows, columns, words) {
    var b = byId(id).tBodies[0], heads = byId(id).tHead.rows[0].cells;
    rows.forEach(function (tr) { Array.prototype.forEach.call(tr.cells, function (c, i) { if (heads[i].textContent) c.setAttribute("data-label", heads[i].textContent + ": "); }); });
    b.replaceChildren.apply(b, rows.length ? rows : [none(columns, words)]);
  }

  function drawPlans() {
    var rows = [];
    inUse().forEach(function (t) {
      t.plans.forEach(function (p) {
        var standing = p.left === null ? "No record, treat as due" : p.left < 0 ? "Overdue by " + count(-p.left, t) + " shots" : p.left === 0 ? "Due now" : "Due in " + count(p.left, t) + " shots";
        rows.push(row([toolCell(t), put(el("td", null, p.title), p.changed ? el("span", "small warned", p.changed) : null), num(count(p.interval, t)), num(count(p.since, t)),
          put(el("td"), chip(p.level, standing)), p.lastDone ? when(p.lastDone) : "Not recorded here", acts(current(t, p.id), t.reg.code + " " + p.title, "Stop")]));
      });
    });
    fill("plan-table", rows, 7, "No plans yet. Without one, nothing here will warn you.");
  }

  function drawPlaces() {
    fill("place-table", inUse().map(function (t) {
      return row([toolCell(t), put(el("td", null, t.location), t.locationNote ? el("span", "small warned", t.locationNote) : null), put(el("td", null, when(t.locatedAt)), el("span", "small", "by " + t.locatedBy)),
        put(el("td", "acts"), button("Seen there now", label(t), function () {
          send({ kind: "move", tool: t.id, at: nowStamp(), fields: { location: t.location } }).then(function (e) { return e && saved(t.id, t.reg.code + " confirmed at " + t.location + "."); }).catch(function (e) { flash("Not saved. " + sentence(e.message), "bad"); });
        }))]);
    }), 4, "No dies or moulds registered.");
  }

  function drawCosts() {
    byId("cost-empty").hidden = kept().length > 0;
    byId("cost-list").replaceChildren.apply(byId("cost-list"), kept().map(function (t) {
      var c = t.cost, dl = el("dl", "costs");
      function fact(k, v) { if (v) dl.appendChild(put(el("div"), el("dt", null, k), el("dd", null, v))); }
      fact("Tool cost per shot", c.rate); fact("Tool cost per part", c.perPart); fact("Upkeep per shot", c.upkeepRate); fact("Both, per shot", c.allIn);
      fact("Tool cost per shot in the end", c.final);
      fact("Cost put into the tool", c.total); fact("Spread over shots so far", c.recovered); fact(t.retired ? "Never spread" : "Still to spread", c.balance); fact("Upkeep recorded", c.upkeep);
      var notes = [];
      if (c.final) notes.push("Tool cost in the end is the whole cost over the shots really made, before upkeep and anything it was sold for");
      if (c.missing) notes.push("No tool cost per shot, because " + c.missing);
      if (c.basis) notes.push(c.basis);
      if (c.partNow) notes.push("Per part: " + c.partNow);
      if (c.noCost) notes.push(c.noCost + " of " + c.jobs + " jobs have no cost recorded, so upkeep is higher than shown");
      if (!c.jobs) notes.push("No maintenance or repair recorded yet, so upkeep is not known");
      if (!t.logged && c.jobs > c.noCost) notes.push("No shots recorded here yet, so there is no upkeep per shot");
      if (t.reg.basis === "estimated") notes.push("The starting count is an estimate, so these figures are too");
      if (t.reg.owner) notes.push("Owned by " + t.reg.owner);
      return put(el("li"), t.retired ? heading(t, "off", "Retired: " + t.retired) : put(el("h3"), el("span", null, t.reg.code), el("span", "name", t.reg.name)), dl, el("p", "facts", notes.join(". ") + (notes.length ? "." : "")));
    }));
  }

  function drawTools() {
    fill("tool-table", kept().map(function (t) {
      var reg = current(t, t.id);
      return row([put(toolCell(t), t.reg.owner ? el("span", "small", "owned by " + t.reg.owner) : null), put(num(count(t.count, t)), t.reg.basis === "estimated" ? el("span", "small", "estimated start") : null), num(count(t.life, t)), num(count(t.lifeLeft, t)),
        t.retired ? "Retired: " + t.retired : t.lastRun ? when(t.lastRun) : "None logged", acts(reg, label(t))]);
    }), 6, "None yet. Register the first one below.");
  }

  function drawHistory() {
    var t = tool(byId("history-tool").value), csv = byId("history-csv");
    csv.hidden = !t;
    byId("history-print").hidden = !t;
    byId("history-head").textContent = t ? label(t) + " · " + shotsText(t) + " · " + t.lifeText + " · printed or viewed " + when(S.now) : "";
    if (!t) { fill("history-table", [], 8, "Choose a die or mould."); return; }
    csv.href = "api/history.csv?tool=" + t.id;
    fill("history-table", t.history.map(function (h) {
      var e = h.entry, live = h.state === "current";
      var what = put(el("td"), el("span", "what", h.text));
      if (!live) what.appendChild(el("span", "small", h.state === "removed" && !e.void ? "Removed, no longer counts" : h.state === "replaced" ? "Replaced by a later version" : ""));
      if (e.reason) what.appendChild(el("span", "small", (e.void ? "" : "Corrects #" + e.id + ": ") + e.reason));
      var recorded = put(el("td", null, when(e.recordedAt)), el("span", "small", "by " + e.by), h.lateDays > 0 ? el("span", "small warned", h.lateDays + (h.lateDays === 1 ? " day" : " days") + " after") : null);
      var tr = row([e.seq, when(e.at), what, num(h.shots === null ? "" : count(h.shots, t)), num(live ? count(h.count, t) : ""), num(h.cost || ""), recorded, live ? acts(e, "entry #" + e.seq) : el("td", "acts")]);
      if (!live && !e.void) tr.className = "old";
      return tr;
    }), 8, "");
  }
  byId("history-tool").addEventListener("change", drawHistory);
  byId("history-print").addEventListener("click", function () { window.print(); });

  /* ---------- tabs and start ---------- */

  function show(name) {
    document.querySelectorAll("[data-tab]").forEach(function (b) { b.setAttribute("aria-pressed", String(b.dataset.tab === name)); });
    document.querySelectorAll(".panel").forEach(function (p) { p.hidden = p.id !== "panel-" + name; });
  }
  document.querySelectorAll("[data-tab]").forEach(function (b) { b.addEventListener("click", function () { flash(""); freshen(); show(b.dataset.tab); }); });
  window.addEventListener("focus", function () { // another window may have added entries
    if (!Array.prototype.some.call(document.querySelectorAll("form[data-kind]"), function (f) { return f.replacing; })) load();
  });

  try { byId("by").value = localStorage.getItem("shots-by") || ""; } catch (e) { /* storage blocked: the name is typed each time */ }
  byId("by").addEventListener("change", function () { try { localStorage.setItem("shots-by", byId("by").value); } catch (e) { /* as above */ } });
  load();
})();
