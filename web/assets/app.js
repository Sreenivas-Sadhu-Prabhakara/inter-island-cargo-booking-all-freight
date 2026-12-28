/* Inter-Island Cargo Booking & All-In Freight Cost Sheet: the local interface.
 *
 * Every rule, every rate lookup and every total lives in the Go package behind
 * /api. This file sends what was typed, as typed, and draws the answers.
 * Amounts are parsed by the server, so there is one parser and it is the
 * tested one. Everything is built with createElement and textContent: a typed
 * name goes into the page as text, never as markup. */
(function () {
  "use strict";

  function byId(id) { return document.getElementById(id); }
  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); }
  function flash(msg, level) {
    var b = byId("flash");
    b.textContent = msg || "";
    if (level) b.setAttribute("data-level", level); else b.removeAttribute("data-level");
    b.hidden = !msg;
    if (msg) b.scrollIntoView({ block: "nearest" });
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }
  function api(method, path, body) {
    var opt = { method: method, headers: {} };
    if (body !== undefined) { opt.headers["Content-Type"] = "application/json"; opt.body = JSON.stringify(body); }
    return fetch(path, opt).then(function (r) {
      return r.json().then(function (p) {
        if (!r.ok) throw new Error((p && p.error) || ("the tool answered " + r.status));
        return p;
      });
    });
  }
  function val(id) { return byId(id).value.trim(); }

  /* ---------- formatting (display only; the server holds the numbers) ---------- */

  function group(d) { return d.replace(/\B(?=(\d{3})+(?!\d))/g, ","); }
  function pesos(c) {
    var neg = c < 0; if (neg) c = -c;
    var s = "₱" + group(String(Math.floor(c / 100))) + "." + String(c % 100).padStart(2, "0");
    return neg ? "-" + s : s;
  }
  function milli(n) {
    var f = String(n % 1000).padStart(3, "0").replace(/0+$/, "");
    return group(String(Math.floor(n / 1000))) + (f ? "." + f : "");
  }
  function plain3(n) { var f = String(n % 1000).padStart(3, "0").replace(/0+$/, ""); return Math.floor(n / 1000) + (f ? "." + f : ""); }
  function plain2(c) { return Math.floor(c / 100) + "." + String(c % 100).padStart(2, "0"); }
  function dt(s) { return (s || "").replace("T", " "); }

  var STATUS = {
    booked: ["Booked", ""], received: ["At the pier", "amber"], sailed: ["At sea", "amber"],
    arrived: ["Waiting for pickup", "amber"], pickedup: ["Picked up", "green"], cancelled: ["Cancelled", ""]
  };
  var BASIS = { unit: "per piece", kg: "per kg", cbm: "per cbm", rt: "per revenue ton (W/M)", shipment: "per shipment" };
  var VAT = { incl: "VAT included", excl: "VAT not included", unknown: "VAT not stated" };
  function chip(text, cls) { return el("span", "chip " + (cls || ""), text); }

  function td(tr, label, content, cls) {
    var c = el("td", cls || "");
    c.setAttribute("data-label", label);
    if (content instanceof Node) c.appendChild(content); else c.textContent = content === undefined ? "" : String(content);
    tr.appendChild(c);
    return c;
  }
  function lines(list) {
    var f = document.createDocumentFragment();
    list.forEach(function (l, i) { if (l) f.appendChild(el("span", i === 0 ? "" : "sub2", l)); });
    return f;
  }
  function table(headers, rows, numeric) {
    var wrap = el("div", "tablewrap"); wrap.tabIndex = 0;
    var t = el("table", "breakdown stack"), head = el("thead"), hr = el("tr");
    headers.forEach(function (h, i) { hr.appendChild(el("th", numeric && numeric.indexOf(i) >= 0 ? "num" : "", h)); });
    head.appendChild(hr); t.appendChild(head);
    var body = el("tbody"); rows.forEach(function (r) { body.appendChild(r); }); t.appendChild(body);
    wrap.appendChild(t);
    return wrap;
  }
  function counts(items) {
    var box = el("div", "counts");
    items.forEach(function (it) {
      var c = el("div", "c " + (it[2] || ""));
      c.appendChild(el("div", "n", it[1]));
      c.appendChild(el("div", "l", it[0]));
      box.appendChild(c);
    });
    return box;
  }
  function flagList(flags) {
    var ul = el("ul", "flags");
    (flags || []).forEach(function (f) {
      var li = el("li", f.level);
      li.appendChild(el("strong", "", f.level === "red" ? "Act now: " : "Check: "));
      li.appendChild(document.createTextNode(f.text));
      ul.appendChild(li);
    });
    return ul;
  }
  function field(labelText, input, hint) {
    var f = el("div", "field"), l = el("label", "", labelText);
    if (!input.id) input.id = "f" + Math.random().toString(36).slice(2, 9);
    l.htmlFor = input.id;
    if (hint) { l.appendChild(document.createTextNode(" ")); l.appendChild(el("span", "hint", hint)); }
    f.appendChild(l);
    if (input.tagName === "SELECT") f.appendChild(input);
    else { var w = el("div", "inp"); w.appendChild(input); f.appendChild(w); }
    return f;
  }
  function input(type, value, attrs) {
    var i = el("input"); i.type = type;
    if (value !== undefined && value !== null) i.value = value;
    Object.keys(attrs || {}).forEach(function (k) { i.setAttribute(k, attrs[k]); });
    return i;
  }

  /* ---------- state ---------- */

  var state = null, openID = "";

  function nameOf(list, id) { var n = (list || []).filter(function (x) { return x.id === id; })[0]; return n ? n.name : id; }
  function lineName(id) { return nameOf(state.lines, id); }
  function portName(id) { return nameOf(state.ports, id); }
  function ship(id) { return state.shipments.filter(function (s) { return s.id === id; })[0]; }
  function fillSelect(sel, list, placeholder) {
    var was = sel.value;
    clear(sel);
    var o = el("option", "", placeholder); o.value = ""; sel.appendChild(o);
    list.forEach(function (x) { var op = el("option", "", x.name); op.value = x.id; sel.appendChild(op); });
    if (was && list.some(function (x) { return x.id === was; })) sel.value = was;
  }
  // A date field offers today only at the moment it is shown, and keeps what the person typed.
  function freshDate(id) {
    var i = byId(id);
    if (!i.dataset.touched) i.value = state.today;
  }
  ["b-on"].forEach(function (id) { byId(id).addEventListener("input", function () { this.dataset.touched = "1"; }); });

  function load() {
    return api("GET", "/api/state").then(function (s) {
      state = s;
      renderHealth(); renderSelects(); renderBookings(); renderRates(); renderSetup(); renderSources();
      freshDate("b-on");
      if (openID) renderDetail(openID);
    }).catch(fail);
  }

  function renderHealth() {
    var b = byId("health"), h = state.health;
    clear(b);
    if (h.chain.ok && !h.replayError) { b.hidden = true; return; }
    b.hidden = false;
    b.appendChild(el("strong", "", "This book fails its checks. "));
    b.appendChild(document.createTextNode(h.chain.ok ? "It does not replay under the rules: " + h.replayError + "." :
      "The hash chain breaks: " + h.chain.reason + "."));
    b.appendChild(document.createTextNode(" New entries and the CSV export are refused until the file is restored from a backup. The figures shown may be wrong."));
  }

  function renderSelects() {
    ["b-line", "s-line", "r-line"].forEach(function (id) { fillSelect(byId(id), state.lines, "Choose a line…"); });
    ["b-from", "b-to", "s-from", "s-to", "r-from", "r-to", "r-port"].forEach(function (id) { fillSelect(byId(id), state.ports, "Choose a port…"); });
    var dl = byId("classes"); clear(dl);
    state.classes.forEach(function (c) { var o = el("option"); o.value = c; dl.appendChild(o); });
    var ready = state.lines.length > 0 && state.ports.length > 1;
    byId("book-needs").hidden = ready;
    byId("book-form").hidden = !ready;
  }

  /* ---------- bookings ---------- */

  function costText(s) {
    if (!s.quote) return ["no cost sheet", ""];
    var q = s.quote.sheet;
    if (!q.complete) return [pesos(q.totalC) + " so far", "INCOMPLETE"];
    return [pesos(q.totalC), q.draft ? "DRAFT" : "all-in"];
  }

  function renderBookings() {
    var list = state.shipments;
    byId("asof").textContent = "As of " + dt(state.now) + " Philippine time. Flags are worked out at the moment this page loaded.";
    var red = 0, amber = 0, sea = 0, wait = 0;
    list.forEach(function (s) {
      if (s.flags.some(function (f) { return f.level === "red"; })) red++;
      else if (s.flags.length) amber++;
      if (s.status === "sailed") sea++;
      if (s.status === "arrived") wait++;
    });
    var c = byId("book-counts"); clear(c);
    if (list.length) c.appendChild(counts([["Act now", red, red ? "red" : ""], ["To check", amber, amber ? "amber" : ""],
      ["At sea", sea, ""], ["Waiting for pickup", wait, ""], ["Bookings", list.length + " checked", "green"]]));
    byId("book-empty").hidden = list.length > 0;
    var rows = list.slice().reverse().map(function (s) {
      var b = s.booking, tr = el("tr"), st = STATUS[s.status] || [s.status, ""];
      if (s.id === openID) tr.className = "sel";
      var open = el("button", "small", "Open"); open.type = "button";
      open.addEventListener("click", function () { openID = s.id; renderDetail(s.id); byId("detail").scrollIntoView({ block: "start" }); });
      var idc = td(tr, "Booking", lines([s.id, s.bl ? "BL " + s.bl : "no BL yet"]));
      idc.appendChild(el("br")); idc.appendChild(open);
      td(tr, "Line and vessel", lines([lineName(b.line), b.vessel + (b.voyage ? " · V" + b.voyage : ""), s.rolled ? "rolled " + s.rolled + "×" : ""]));
      td(tr, "Route", lines([portName(b.from) + " → " + portName(b.to), b.consignee]));
      td(tr, "Cutoff · ETD · ETA", lines([dt(b.cutoff), b.etd + " → " + b.eta]));
      td(tr, "Status", chip(st[0], st[1]));
      var ct = costText(s);
      td(tr, "Saved cost", lines([ct[0], ct[1]]), "num");
      td(tr, "Needs attention", s.flags.length ? flagList(s.flags) : el("span", "sub2", "nothing flagged"));
      return tr;
    });
    var box = byId("book-list"); clear(box);
    if (rows.length) box.appendChild(table(["Booking", "Line and vessel", "Route", "Cutoff · ETD · ETA", "Status", "Saved cost", "Needs attention"], rows, [5]));
  }

  // The next steps a booking can take, and the fields each needs.
  function actions(s) {
    var b = s.booking, out = [];
    var on = function () { return input("date", state.today, { required: "" }); };
    if (s.status === "booked") out.push({ kind: "received", label: "Cargo received at the pier", fields: [["on", "Date", on()], ["time", "Time (Philippine time)", input("time", "", { required: "" })]] });
    if (s.status === "received") out.push({ kind: "sailed", label: "Sailed", fields: [["on", "Sailing date", on()]] });
    if (s.status === "sailed") out.push({ kind: "arrived", label: "Arrived, ready for the consignee", fields: [["on", "Arrival date", on()]] });
    if (s.status === "arrived") out.push({ kind: "pickedup", label: "Picked up by the consignee", fields: [["on", "Date", on()], ["receiver", "Taken by", input("text", "", { required: "", maxlength: "200" })]] });
    if (s.status !== "cancelled") out.push({ kind: "bl", label: s.bl ? "Correct the BL number" : "Record the BL number", fields: [["on", "Date", on()], ["bl", "BL number", input("text", "", { required: "", maxlength: "200" })]].concat(s.bl ? [["note", "Why it changes", input("text", "", { required: "", maxlength: "200" })]] : []) });
    if (s.status === "booked" || s.status === "received") {
      out.push({ kind: "roll", label: "Moved to another voyage", fields: [["on", "Date", on()], ["vessel", "Vessel", input("text", b.vessel, { required: "", maxlength: "200" })],
        ["voyage", "Voyage", input("text", b.voyage, { maxlength: "200" })], ["cutoff", "New cutoff", input("datetime-local", "", { required: "" })],
        ["etd", "New sailing date", input("date", "", { required: "" })], ["eta", "New arrival date", input("date", "", { required: "" })],
        ["note", "Why (shut out, rolled over, rescheduled)", input("text", "", { required: "", maxlength: "200" })]] });
      out.push({ kind: "cancel", label: "Cancel the booking", fields: [["on", "Date", on()], ["note", "Why", input("text", "", { required: "", maxlength: "200" })]] });
    }
    if (s.status !== "cancelled" && s.status !== "pickedup") {
      out.push({ kind: "correct", label: "Correct the parties or cargo", fields: [["on", "Date", on()],
        ["shipper", "Shipper", input("text", b.shipper, { required: "", maxlength: "200" })], ["consignee", "Consignee", input("text", b.consignee, { required: "", maxlength: "200" })],
        ["goods", "Goods", input("text", b.goods, { maxlength: "200" })], ["class", "Cargo class", input("text", b.class, { required: "", maxlength: "200", list: "classes" })],
        ["count", "Pieces", input("number", b.count, { required: "", min: "1", max: "100000", step: "1" })],
        ["weight", "Weight (kg)", input("text", b.weightG ? plain3(b.weightG) : "", { inputmode: "decimal" })],
        ["volume", "Volume (cbm)", input("text", b.volumeL ? plain3(b.volumeL) : "", { inputmode: "decimal" })],
        ["note", "What was wrong", input("text", "", { required: "", maxlength: "200" })]] });
    }
    return out;
  }

  function sendAction(s, a, values) {
    var b = s.booking, body = { kind: a.kind, on: values.on, ref: s.id, note: values.note || "" };
    if (a.kind === "received") body.time = values.time;
    if (a.kind === "pickedup") body.receiver = values.receiver;
    if (a.kind === "bl") body.bl = values.bl;
    if (a.kind === "roll") body.voyage = { vessel: values.vessel, voyage: values.voyage, cutoff: values.cutoff, etd: values.etd, eta: values.eta };
    if (a.kind === "correct") body.booking = { line: b.line, vessel: b.vessel, voyage: b.voyage, from: b.from, to: b.to, cutoff: b.cutoff, etd: b.etd, eta: b.eta,
      shipper: values.shipper, consignee: values.consignee, goods: values.goods, class: values.class, count: parseInt(values.count, 10) || 0,
      weight: values.weight, volume: values.volume };
    return api("POST", "/api/entry", body);
  }

  function renderDetail(id) {
    var box = byId("detail"), s = ship(id);
    clear(box);
    if (!s) return;
    var b = s.booking, d = el("div", "detail");
    d.appendChild(el("h3", "", s.id + " · " + portName(b.from) + " → " + portName(b.to)));
    var facts = el("dl", "facts");
    [["Line", lineName(b.line)], ["Vessel / voyage", b.vessel + (b.voyage ? " / " + b.voyage : "")], ["Cutoff", dt(b.cutoff)], ["ETD → ETA", b.etd + " → " + b.eta],
      ["BL number", s.bl || "not yet recorded"], ["Status", (STATUS[s.status] || [s.status])[0]], ["Shipper", b.shipper], ["Consignee", b.consignee],
      ["Goods", b.goods || "not described"], ["Cargo", b.count + " × " + b.class], ["Weight", b.weightG ? milli(b.weightG) + " kg" : "not given"],
      ["Volume", b.volumeL ? milli(b.volumeL) + " cbm" : "not given"], ["Booked on", s.bookedOn], ["Recorded", dt(s.recordedAt).slice(0, 16)]].forEach(function (f) {
      var w = el("div"); w.appendChild(el("dt", "", f[0])); w.appendChild(el("dd", "", f[1])); facts.appendChild(w);
    });
    d.appendChild(facts);
    if (s.corrected) d.appendChild(el("p", "warnline", "Corrected since booking: the history below shows what changed. As first booked: " + s.original.count + " × " + s.original.class + ", consignee " + s.original.consignee + "."));
    if (s.flags.length) d.appendChild(flagList(s.flags));
    d.appendChild(el("h4", "", "History"));
    var ol = el("ol", "history");
    s.history.forEach(function (h) { ol.appendChild(el("li", "", h.on + " · " + h.text)); });
    d.appendChild(ol);
    var bar = el("div", "btnrow"), area = el("div");
    var sheetBtn = el("button", "btn ghost", s.quote ? "Open its cost sheet" : "Price it on the cost sheet"); sheetBtn.type = "button";
    sheetBtn.addEventListener("click", function () { showTab("sheet"); byId("s-source").value = s.id; sourceChanged(); runSheet(); });
    if (s.status !== "cancelled") bar.appendChild(sheetBtn);
    actions(s).forEach(function (a) {
      var btn = el("button", "btn ghost", a.label); btn.type = "button";
      btn.addEventListener("click", function () {
        clear(area);
        var f = el("form", "act"); f.autocomplete = "off";
        f.appendChild(el("h4", "", a.label));
        a.fields.forEach(function (x) { f.appendChild(field(x[1], x[2])); });
        var go = el("button", "btn primary", "Record it"); go.type = "submit"; f.appendChild(go);
        f.addEventListener("submit", function (ev) {
          ev.preventDefault();
          var v = {}; a.fields.forEach(function (x) { v[x[0]] = x[2].value.trim(); });
          sendAction(s, a, v).then(function () { flash(s.id + ": " + a.label.toLowerCase() + " recorded.", "ok"); return load(); }).catch(fail);
        });
        area.appendChild(f);
        f.querySelector("input").focus();
      });
      bar.appendChild(btn);
    });
    d.appendChild(bar); d.appendChild(area);
    box.appendChild(d);
    renderBookings();
  }

  /* ---------- new booking ---------- */

  byId("book-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var body = { kind: "book", on: val("b-on"), booking: {
      line: val("b-line"), from: val("b-from"), to: val("b-to"), vessel: val("b-vessel"), voyage: val("b-voyage"),
      cutoff: val("b-cutoff"), etd: val("b-etd"), eta: val("b-eta"), shipper: val("b-shipper"), consignee: val("b-consignee"),
      goods: val("b-goods"), class: val("b-class"), count: parseInt(val("b-count"), 10) || 0, weight: val("b-weight"), volume: val("b-volume") } };
    api("POST", "/api/entry", body).then(function (e) {
      flash("Booked as " + e.ref + ". Price it on the cost sheet before you quote your customer.", "ok");
      byId("book-form").reset(); delete byId("b-on").dataset.touched;
      openID = e.ref;
      return load().then(function () { showTab("bookings"); });
    }).catch(fail);
  });

  /* ---------- cost sheet ---------- */

  var choiceRows = {};

  function buildChoices() {
    var box = byId("s-choices"); clear(box);
    choiceRows = {};
    state.sheetKeys.forEach(function (k) {
      var row = el("div", "choice");
      var sel = el("select");
      [["card", "from the rate card"], ["amount", "a one-off amount"], ["none", "not charged on this shipment"]].forEach(function (o) {
        var op = el("option", "", o[1]); op.value = o[0]; sel.appendChild(op);
      });
      var amt = input("text", "", { inputmode: "decimal", placeholder: "0.00" });
      var note = input("text", "", { maxlength: "200", placeholder: "who quoted it, or why it is not charged" });
      var amtField = field("Amount (₱)", amt), noteField = field("Note", note);
      sel.addEventListener("change", function () { amtField.hidden = sel.value !== "amount"; noteField.hidden = sel.value === "card"; });
      amtField.hidden = true; noteField.hidden = true;
      row.appendChild(field(k.label, sel)); row.appendChild(amtField); row.appendChild(noteField);
      box.appendChild(row);
      choiceRows[k.key] = { sel: sel, amt: amt, note: note, sync: function () { sel.dispatchEvent(new Event("change")); } };
    });
  }
  function setChoices(saved) {
    Object.keys(choiceRows).forEach(function (k) {
      var r = choiceRows[k], c = (saved || {})[k];
      r.sel.value = c && c.how ? c.how : "card";
      r.amt.value = c && c.how === "amount" ? plain2(c.amountC) : "";
      r.note.value = c ? c.note || "" : "";
      r.sync();
    });
  }
  function getChoices() {
    var out = {};
    Object.keys(choiceRows).forEach(function (k) {
      var r = choiceRows[k];
      if (r.sel.value !== "card") out[k] = { how: r.sel.value, amount: r.amt.value.trim(), note: r.note.value.trim() };
    });
    return out;
  }

  function renderSources() {
    var sel = byId("s-source"), was = sel.value;
    clear(sel);
    var o = el("option", "", "A shipment not yet booked"); o.value = ""; sel.appendChild(o);
    state.shipments.filter(function (s) { return s.status !== "cancelled"; }).forEach(function (s) {
      var op = el("option", "", s.id + " · " + portName(s.booking.from) + " → " + portName(s.booking.to) + " · " + s.booking.consignee);
      op.value = s.id; sel.appendChild(op);
    });
    if (!Object.keys(choiceRows).length) buildChoices();
    if (was && ship(was) && ship(was).status !== "cancelled") sel.value = was;
    else if (was) { sel.value = ""; sourceChanged(); }
  }

  // Choices belong to one shipment: a different shipment starts from the card again.
  function sourceChanged() {
    var id = byId("s-source").value, s = id ? ship(id) : null, facts = byId("s-booking-facts");
    clear(facts); clear(byId("s-result"));
    byId("s-adhoc").hidden = !!s;
    byId("s-save").hidden = !s; byId("s-print").hidden = true;
    setChoices(s && s.quote ? s.quote.choices : null);
    if (s) {
      var b = s.booking;
      facts.appendChild(el("p", "hint", lineName(b.line) + " · " + b.vessel + " · " + portName(b.from) + " → " + portName(b.to) + " · sails " + b.etd + ", arrives " + b.eta +
        " · " + b.count + " × " + b.class + (b.weightG ? " · " + milli(b.weightG) + " kg" : " · no weight") + (b.volumeL ? " · " + milli(b.volumeL) + " cbm" : " · no volume")));
      if (s.quote) facts.appendChild(el("p", "hint", "Its saved cost sheet's choices are loaded below."));
    }
  }
  byId("s-source").addEventListener("change", sourceChanged);
  ["s-line", "s-from", "s-to", "s-class"].forEach(function (id) {
    byId(id).addEventListener("change", function () { setChoices(null); clear(byId("s-result")); byId("s-print").hidden = true; });
  });

  function sheetBody() {
    var id = byId("s-source").value, body = { choices: getChoices() };
    if (id) body.booking = id;
    else body.shipment = { line: val("s-line"), from: val("s-from"), to: val("s-to"), class: val("s-class"), count: parseInt(val("s-count"), 10) || 0,
      weight: val("s-weight"), volume: val("s-volume"), etd: val("s-etd"), eta: val("s-eta") };
    return body;
  }

  function runSheet(keepFlash) {
    return api("POST", "/api/sheet", sheetBody()).then(function (r) { if (keepFlash !== true) flash(""); renderSheet(r.sheet, r.saved); }).catch(fail);
  }
  byId("s-run").addEventListener("click", runSheet);
  byId("s-print").addEventListener("click", function () { window.print(); });
  byId("s-save").addEventListener("click", function () {
    var id = byId("s-source").value;
    api("POST", "/api/entry", { kind: "quote", on: state.today, ref: id, choices: getChoices() }).then(function (e) {
      flash("Cost sheet saved to " + id + ": " + pesos(e.sheet.totalC) + (e.sheet.complete ? "" : " (INCOMPLETE)") + ".", e.sheet.complete ? "ok" : "bad");
      return load().then(function () { return runSheet(true); });
    }).catch(fail);
  });

  var HOW = { card: "rate card", amount: "one-off amount", none: "not charged", missing: "NOT PRICED" };

  function renderSheet(sh, saved) {
    var box = byId("s-result"); clear(box);
    var id = byId("s-source").value;
    var head = el("div", "result-primary sheet-head" + (sh.complete ? "" : " incomplete"));
    head.appendChild(el("div", "k", (id ? id + " · " : "") + lineName(sh.line) + " · " + portName(sh.from) + " → " + portName(sh.to) + " · " + sh.count + " × " + sh.class));
    if (sh.complete) {
      head.appendChild(el("div", "k", "All-in cost" + (sh.draft ? ", DRAFT: uses rates not yet checked" : "")));
      head.appendChild(el("div", "v", pesos(sh.totalC)));
      head.appendChild(el("div", "sub", "That is " + pesos(sh.perPieceC) + " per piece (rounded to the centavo)."));
    } else {
      head.appendChild(el("div", "k bad", "INCOMPLETE: not an all-in cost"));
      head.appendChild(el("div", "v", pesos(sh.totalC) + " so far"));
      head.appendChild(el("div", "sub", "Not priced: " + sh.missing.join(", ") + ". Add the rate to the card, type a one-off amount, or mark the line not charged with a reason."));
    }
    if (sh.draft) head.appendChild(el("p", "stamp", "DRAFT"));
    box.appendChild(head);
    var rows = sh.components.map(function (c) {
      var tr = el("tr", c.how === "missing" ? "missing" : "");
      td(tr, "Line", lines([state.sheetKeys.filter(function (k) { return k.key === c.key; })[0].label, c.port ? portName(c.port) : "", c.on && (c.how === "card" || c.how === "missing") ? "rate read at " + c.on : ""]));
      var how = [HOW[c.how] || c.how];
      if (c.rateId) how.push(c.rateId + ", " + BASIS[c.basis] + ", from " + c.effective + (c.checked ? ", checked" : ", NOT CHECKED"));
      if (c.vat) how.push(VAT[c.vat]);
      td(tr, "Priced from", lines(how));
      var calc = [c.qty || c.problem || c.note || ""];
      if (c.how === "card" && c.minC) calc.push("minimum " + pesos(c.minC));
      (c.flags || []).forEach(function (f) { calc.push("▲ " + f); });
      if (c.how === "card" || c.how === "missing") calc.push(c.source ? "source: " + c.source : "");
      if (c.how === "amount") calc.push("added as typed");
      td(tr, "Arithmetic", lines(calc));
      td(tr, "Amount", c.how === "missing" ? "—" : pesos(c.amountC), "num");
      return tr;
    });
    var total = el("tr", "total");
    td(total, "", sh.complete ? "All-in total" : "Total so far (incomplete)"); td(total, "", ""); td(total, "", "");
    td(total, "Total", pesos(sh.totalC), "num");
    rows.push(total);
    box.appendChild(table(["Line", "Priced from", "Arithmetic", "Amount"], rows, [3]));
    sh.notes.forEach(function (n) { box.appendChild(el("p", "warnline", n)); });
    if (saved) {
      var same = saved.sheet.totalC === sh.totalC && saved.sheet.complete === sh.complete && saved.sheet.draft === sh.draft;
      box.appendChild(el("p", same ? "hint" : "warnline", "Saved on " + saved.on + ": " + pesos(saved.sheet.totalC) + (saved.sheet.complete ? "" : " (incomplete)") +
        (same ? ". The card still gives the same." : ". The card and choices above now give " + pesos(sh.totalC) + ": save again if they apply.")));
    }
    box.appendChild(el("p", "layout-note", "This cost sheet is this tool's own working layout. Amounts are added as typed on the rate card, rounded half up to the centavo; it is not an invoice, an official receipt or a tariff."));
    byId("s-print").hidden = false;
  }

  /* ---------- rate card ---------- */

  var fixing = "";

  function chargeChanged() {
    var freight = byId("r-charge").value === "freight";
    document.querySelectorAll(".r-freight").forEach(function (n) { n.hidden = !freight; });
    document.querySelectorAll(".r-port").forEach(function (n) { n.hidden = freight; });
  }
  byId("r-charge").addEventListener("change", chargeChanged);

  function stopFixing() {
    fixing = "";
    byId("r-fixing").hidden = true; byId("r-note-field").hidden = true; byId("r-cancel").hidden = true;
    byId("r-submit").textContent = "Add to the card"; byId("r-charge").disabled = false;
  }
  byId("r-cancel").addEventListener("click", function () { stopFixing(); byId("rate-form").reset(); chargeChanged(); });

  function usedByText(r) {
    return r.usedBy.length ? "Saved cost sheets that used " + r.id + ": " + r.usedBy.join(", ") + ". They keep their saved figures and will be flagged until saved again." :
      "No saved cost sheet used " + r.id + ".";
  }

  function startFix(r) {
    fixing = r.id;
    byId("r-charge").value = r.charge; byId("r-charge").disabled = true; chargeChanged();
    byId("r-line").value = r.line || ""; byId("r-from").value = r.from || ""; byId("r-to").value = r.to || ""; byId("r-port").value = r.port || "";
    byId("r-class").value = r.class; byId("r-basis").value = r.basis; byId("r-effective").value = r.effective;
    byId("r-rate").value = plain2(r.rateC); byId("r-min").value = r.minC ? plain2(r.minC) : ""; byId("r-vat").value = r.vat;
    byId("r-source").value = r.source; byId("r-checked").checked = r.checked; byId("r-note").value = "";
    var w = byId("r-fixing"); w.hidden = false;
    w.textContent = "Correcting " + r.id + ": the new row replaces it entirely, and " + r.id + " stays on the card marked as corrected. " + usedByText(r);
    byId("r-note-field").hidden = false; byId("r-cancel").hidden = false;
    byId("r-submit").textContent = "Save the correction";
    byId("rate-form").scrollIntoView({ block: "start" });
  }

  byId("rate-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var charge = byId("r-charge").value, freight = charge === "freight";
    var body = { kind: fixing ? "ratefix" : "rate", on: state.today, ref: fixing, note: fixing ? val("r-note") : "", rate: {
      charge: charge, line: freight ? val("r-line") : "", from: freight ? val("r-from") : "", to: freight ? val("r-to") : "", port: freight ? "" : val("r-port"),
      class: val("r-class"), basis: val("r-basis"), rate: val("r-rate"), min: val("r-min"), effective: val("r-effective"), source: val("r-source"),
      checked: byId("r-checked").checked, vat: val("r-vat") } };
    api("POST", "/api/entry", body).then(function (e) {
      flash((fixing ? fixing + " corrected by " : "Added ") + e.rate.id + ".", "ok");
      stopFixing(); byId("rate-form").reset(); chargeChanged();
      return load();
    }).catch(fail);
  });

  function rateWhere(r) {
    return r.charge === "freight" ? lineName(r.line) + ", " + portName(r.from) + " → " + portName(r.to) : portName(r.port);
  }

  function rateAction(r, kind) {
    var box = byId("rate-act"); clear(box);
    var f = el("form", "act"); f.autocomplete = "off";
    f.appendChild(el("h4", "", (kind === "confirm" ? "Mark " + r.id + " checked" : "Withdraw " + r.id) + " · " + r.charge + " at " + rateWhere(r)));
    if (kind === "withdraw") f.appendChild(el("p", "warnline", usedByText(r)));
    var on = input("date", state.today, { required: "" });
    var note = input("text", "", { required: "", maxlength: "200" });
    f.appendChild(field(kind === "confirm" ? "Checked on" : "No longer applies from", on, kind === "withdraw" ? "may be a future date the line announced" : ""));
    f.appendChild(field(kind === "confirm" ? "Checked against" : "Why it stops", note, kind === "confirm" ? "the line's or port's own document and its date" : ""));
    var go = el("button", "btn primary", "Record it"); go.type = "submit"; f.appendChild(go);
    f.addEventListener("submit", function (ev) {
      ev.preventDefault();
      api("POST", "/api/entry", { kind: kind, on: on.value, ref: r.id, note: note.value.trim() }).then(function () {
        flash(r.id + (kind === "confirm" ? " marked checked." : " withdrawn from " + on.value + "."), "ok"); clear(box); return load();
      }).catch(fail);
    });
    box.appendChild(f);
    box.scrollIntoView({ block: "nearest" });
  }

  function renderRates() {
    var box = byId("rate-list"); clear(box);
    if (!state.rates.length) { box.appendChild(el("p", "empty", "The card is empty. Nothing is priced until you add the rates you were quoted.")); return; }
    var rows = state.rates.slice().reverse().map(function (r) {
      var tr = el("tr", r.supersededBy ? "gone" : "");
      td(tr, "Rate", lines([r.id, r.supersedes ? "corrects " + r.supersedes : ""]));
      td(tr, "Charge", lines([r.charge, rateWhere(r)]));
      td(tr, "Cargo class", r.class);
      td(tr, "Rate", lines([pesos(r.rateC) + " " + BASIS[r.basis], r.minC ? "minimum " + pesos(r.minC) : "", VAT[r.vat]]), "num");
      td(tr, "Effective", lines([r.effective, r.withdrawnFrom ? "withdrawn from " + r.withdrawnFrom : ""]));
      var status = r.supersededBy ? chip("corrected by " + r.supersededBy) : r.withdrawnFrom ? chip("withdrawn", "amber") :
        r.checked ? chip("checked", "green") : chip("not checked", "amber");
      var sc = td(tr, "Status", status);
      sc.appendChild(el("span", "sub2", "source: " + r.source));
      if (r.confirmNote) sc.appendChild(el("span", "sub2", "checked " + r.confirmedOn + ": " + r.confirmNote));
      if (r.fixNote) sc.appendChild(el("span", "sub2", "why corrected: " + r.fixNote));
      if (r.usedBy.length) sc.appendChild(el("span", "sub2", "used by saved sheets: " + r.usedBy.join(", ")));
      var act = td(tr, "Actions", "");
      if (!r.supersededBy && !r.withdrawnFrom) {
        if (!r.checked) { var c = el("button", "small", "Mark checked"); c.type = "button"; c.addEventListener("click", function () { rateAction(r, "confirm"); }); act.appendChild(c); }
        var fx = el("button", "small", "Correct"); fx.type = "button"; fx.addEventListener("click", function () { startFix(r); }); act.appendChild(fx);
        var wd = el("button", "small", "Withdraw"); wd.type = "button"; wd.addEventListener("click", function () { rateAction(r, "withdraw"); }); act.appendChild(wd);
      }
      return tr;
    });
    box.appendChild(table(["Rate", "Charge", "Cargo class", "Rate", "Effective", "Status", "Actions"], rows, [3]));
  }

  /* ---------- lines, ports & data ---------- */

  function named(kind, inputId) {
    return function (ev) {
      ev.preventDefault();
      api("POST", "/api/entry", { kind: kind, on: state.today, name: val(inputId) }).then(function (e) {
        flash("Added " + e.named.name + ".", "ok"); byId(inputId).value = ""; return load();
      }).catch(fail);
    };
  }
  byId("line-form").addEventListener("submit", named("line", "l-name"));
  byId("port-form").addEventListener("submit", named("port", "p-name"));

  function renderSetup() {
    [["line-list", state.lines], ["port-list", state.ports]].forEach(function (x) {
      var ul = byId(x[0]); clear(ul);
      x[1].forEach(function (n) { ul.appendChild(el("li", "", n.id + " · " + n.name)); });
    });
    var dl = byId("book-facts"); clear(dl);
    [["Data file", state.dataFile], ["Entries", state.entries], ["Hash chain", state.health.chain.ok ? "verifies, " + state.health.chain.entries + " entries" : "BROKEN: " + state.health.chain.reason],
      ["Time zone", "Philippine time (UTC+8)"]].forEach(function (f) {
      var w = el("div"); w.appendChild(el("dt", "", f[0])); w.appendChild(el("dd", "", f[1])); dl.appendChild(w);
    });
  }

  /* ---------- tabs ---------- */

  function showTab(name) {
    document.querySelectorAll(".tabs button").forEach(function (b) { b.setAttribute("aria-pressed", String(b.dataset.tab === name)); });
    document.querySelectorAll(".panel").forEach(function (p) { p.hidden = p.id !== "panel-" + name; });
    if (name === "book" && state) freshDate("b-on");
  }
  document.querySelectorAll(".tabs button").forEach(function (b) { b.addEventListener("click", function () { flash(""); showTab(b.dataset.tab); }); });

  chargeChanged();
  load();
})();
