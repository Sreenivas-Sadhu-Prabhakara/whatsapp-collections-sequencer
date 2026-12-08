/* WhatsApp Collections Sequencer — the local interface.
 *
 * Every rule lives in the Go package behind /api: which step an invoice is
 * owed, on which day, in what words, what a promise does to the schedule.
 * This file reads those answers and draws them. It works nothing out for
 * itself, so there is no second copy of the ladder logic to drift out of step
 * with the one that is tested.
 *
 * Money arrives as integer paise and is only ever formatted here, never added
 * up: no amount in this tool passes through a binary float.
 *
 * Everything is built with createElement and textContent rather than
 * innerHTML: a customer's name or a message's wording is whatever the owner
 * typed, and it goes into the page as text and never as markup.
 */
(function () {
  "use strict";

  /* ---------- small helpers ---------- */

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message;
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }

  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function query(params) {
    var parts = [];
    Object.keys(params).forEach(function (key) {
      var value = params[key];
      if (value === undefined || value === null || value === "") return;
      parts.push(encodeURIComponent(key) + "=" + encodeURIComponent(value));
    });
    return parts.length ? "?" + parts.join("&") : "";
  }

  function api(method, path, body, raw) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = raw ? "text/csv" : "application/json";
      options.body = raw ? body : JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      var type = response.headers.get("Content-Type") || "";
      if (type.indexOf("application/json") < 0) {
        if (!response.ok) throw new Error("the tool returned " + response.status);
        return response.text();
      }
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }

  /* Indian digit grouping on an integer number of paise: 12345650 -> 1,23,456.50.
     The paise are dropped when there are none, as an invoice is usually quoted. */
  function rupees(paise) {
    var negative = paise < 0;
    var value = negative ? -paise : paise;
    var whole = String(Math.floor(value / 100));
    var fraction = value % 100;
    var out = whole;
    if (whole.length > 3) {
      out = whole.slice(-3);
      var rest = whole.slice(0, -3);
      while (rest) {
        var cut = Math.max(rest.length - 2, 0);
        out = rest.slice(cut) + "," + out;
        rest = rest.slice(0, cut);
      }
    }
    if (fraction !== 0) out += "." + (fraction < 10 ? "0" : "") + fraction;
    return (negative ? "-₹" : "₹") + out;
  }

  var MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

  /* An ISO date read as text, never through Date(): a date-only string is
     parsed as UTC and would shift a day west of Greenwich. */
  function human(iso) {
    if (!iso) return "—";
    var parts = String(iso).split("-");
    if (parts.length !== 3) return String(iso);
    return Number(parts[2]) + " " + MONTHS[Number(parts[1]) - 1] + " " + parts[0];
  }

  /* ---------- state the page keeps ---------- */

  var state = null;     // the last /api/state payload
  var ladder = [];      // the ladder being edited, before it is saved
  var openInvoice = ""; // the invoice opened out under the table

  function asOf() { return byId("asof").value || ""; }

  function customerName(id) {
    for (var i = 0; i < state.customers.length; i++) {
      if (state.customers[i].id === id) return state.customers[i].name;
    }
    return "";
  }

  function invoiceById(id) {
    for (var i = 0; i < state.invoices.length; i++) {
      if (state.invoices[i].id === id) return state.invoices[i];
    }
    return null;
  }

  /* ---------- tabs ---------- */

  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));

  function show(name) {
    tabs.forEach(function (button) {
      var on = button.getAttribute("data-tab") === name;
      button.setAttribute("aria-pressed", on ? "true" : "false");
      var panel = byId("panel-" + button.getAttribute("data-tab"));
      if (panel) panel.hidden = !on;
    });
    flash("");
  }

  tabs.forEach(function (button) {
    button.addEventListener("click", function () { show(button.getAttribute("data-tab")); });
  });

  /* ---------- loading and redrawing ---------- */

  function load() {
    return api("GET", "api/state" + query({ asOf: asOf() })).then(apply).catch(fail);
  }

  function apply(payload) {
    state = payload;
    byId("data-file").textContent = payload.dataFile.replace(/^.*\//, "");
    byId("data-file-full").textContent = payload.dataFile;
    byId("todayline").textContent = human(payload.today);
    byId("queue-export").setAttribute("href", "api/queue.csv" + query({ asOf: asOf() }));
    drawSummary();
    drawQueue();
    drawInvoices();
    drawCustomers();
    fillCustomerPicker();
    if (!dirtyLadder) { ladder = JSON.parse(JSON.stringify(state.ladder)); drawLadder(); }
    if (!dirtySettings) drawSettings();
    drawPlaceholders();
  }

  /* An edit in progress is not thrown away by a redraw the owner did not ask
     for: the ladder and the settings forms redraw only when they are clean. */
  var dirtyLadder = false, dirtySettings = false;

  /* ---------- the summary strip ---------- */

  var STATUS = {
    due: { label: "Due today", tone: "red" },
    exhausted: { label: "Ladder exhausted", tone: "red" },
    promised: { label: "Promised", tone: "amber" },
    waiting: { label: "Waiting", tone: "amber" },
    hold: { label: "On hold", tone: "" },
    blocked: { label: "Do not contact", tone: "" },
    not_due: { label: "Not yet due", tone: "green" },
    paid: { label: "Paid", tone: "green" }
  };

  function count(node, label, value, tone) {
    var box = el("div", "c" + (tone ? " " + tone : ""));
    box.appendChild(el("div", "n", value));
    box.appendChild(el("div", "l", label));
    node.appendChild(box);
  }

  function drawSummary() {
    var node = byId("summary");
    clear(node);
    var s = state.summary;
    count(node, "Due today", (s.counts.due || 0), "red");
    count(node, "Overdue money", rupees(s.overduePaise), "red");
    count(node, "Outstanding", rupees(s.outstandingPaise), "tool");
    count(node, "Promised to come", rupees(s.promisedPaise), "amber");
    count(node, "Ladder exhausted", (s.counts.exhausted || 0), (s.counts.exhausted ? "red" : ""));
  }

  /* ---------- today's messages ---------- */

  function drawQueue() {
    var node = byId("queue");
    clear(node);
    byId("queue-empty").hidden = state.queue.length > 0;
    state.queue.forEach(function (item) { node.appendChild(messageCard(item)); });
  }

  function messageCard(item) {
    var card = el("div", "msg");

    var head = el("div", "head");
    head.appendChild(el("span", "who2", item.customer));
    head.appendChild(el("span", "inv", item.number));
    head.appendChild(el("span", "chip tone " + (item.step.tone === "final" ? "red" : item.step.tone === "firm" ? "amber" : ""),
      item.step.name + " · " + item.step.tone));
    head.appendChild(el("span", "sp2"));
    head.appendChild(el("span", "chip", item.channel === "sms" ? "SMS" : "WhatsApp"));
    card.appendChild(head);

    card.appendChild(el("p", "why", item.state.why));

    var facts = el("dl");
    [["Balance", rupees(item.state.balancePaise)],
     ["Overdue", item.state.daysOverdue + (item.state.daysOverdue === 1 ? " day" : " days")],
     ["Step", (item.step.index + 1) + " of " + item.state.stepsTotal],
     ["To", item.to ? "+" + item.to : "no number on file"]].forEach(function (pair) {
      var cell = el("div");
      cell.appendChild(el("dt", null, pair[0]));
      cell.appendChild(el("dd", null, pair[1]));
      facts.appendChild(cell);
    });
    if (item.sms) {
      var cell = el("div");
      cell.appendChild(el("dt", null, "SMS parts"));
      cell.appendChild(el("dd", null, item.sms.parts + " × " + item.sms.encoding + " (" + item.sms.units + " units)"));
      facts.appendChild(cell);
    }
    if (item.dltTemplateId) {
      var tcell = el("div");
      tcell.appendChild(el("dt", null, "DLT template"));
      tcell.appendChild(el("dd", null, item.dltTemplateId));
      facts.appendChild(tcell);
    }
    card.appendChild(facts);

    card.appendChild(el("p", "text", item.text));

    if (item.warnings.length) {
      var list = el("ul", "warnlist");
      item.warnings.forEach(function (warning) { list.appendChild(el("li", null, warning)); });
      card.appendChild(list);
    }

    var row = el("div", "btnrow acts");
    if (item.sendUrl) {
      var open = el("a", "btn primary", item.channel === "sms" ? "Open in SMS" : "Open in WhatsApp");
      open.setAttribute("href", item.sendUrl);
      open.setAttribute("target", "_blank");
      open.setAttribute("rel", "noopener noreferrer");
      row.appendChild(open);
    } else {
      row.appendChild(el("span", "chip amber", "add a mobile number to send this"));
    }
    var copy = el("button", "btn ghost", "Copy the text");
    copy.type = "button";
    copy.addEventListener("click", function () {
      if (!navigator.clipboard) { flash("This browser will not let a page copy for you; select the text instead.", "bad"); return; }
      navigator.clipboard.writeText(item.text).then(function () { flash("Copied.", "ok"); }, fail);
    });
    row.appendChild(copy);

    var sent = el("button", "btn ghost", "Mark it sent");
    sent.type = "button";
    sent.addEventListener("click", function () {
      sent.disabled = true;
      record(item.invoiceId, { kind: "sent", stepKey: item.step.key, text: item.text },
        item.step.name + " recorded as sent to " + item.customer + ".")
        .then(null, function () { sent.disabled = false; });
    });
    row.appendChild(sent);

    var promise = el("button", "btn ghost", "They promised a date");
    promise.type = "button";
    promise.addEventListener("click", function () { askPromise(item.invoiceId, item.state.balancePaise); });
    row.appendChild(promise);

    var paid = el("button", "btn ghost", "They paid");
    paid.type = "button";
    paid.addEventListener("click", function () { askPayment(item.invoiceId, item.state.balancePaise); });
    row.appendChild(paid);

    card.appendChild(row);
    return card;
  }

  /* ---------- recording an entry ---------- */

  function record(invoiceId, event, success) {
    var body = { invoiceId: invoiceId, kind: event.kind, on: event.on || "", stepKey: event.stepKey || "",
      text: event.text || "", amount: event.amount || "", promiseOn: event.promiseOn || "", note: event.note || "" };
    return api("POST", "api/event", body).then(function (payload) {
      apply(payload);
      flash(success, "ok");
    }).catch(function (err) { fail(err); throw err; });
  }

  function askPromise(invoiceId, balancePaise) {
    var when = window.prompt("What date did they promise to pay by? (YYYY-MM-DD)", state.today);
    if (!when) return;
    var amount = window.prompt("How much did they promise? Leave it as it is for the whole balance.", rupeesPlain(balancePaise));
    if (amount === null) return;
    var note = window.prompt("Who said it, and how? (optional)", "") || "";
    record(invoiceId, { kind: "promise", promiseOn: when.trim(), amount: amount.trim(), note: note },
      "Promise recorded. The ladder waits.");
  }

  function askPayment(invoiceId, balancePaise) {
    var amount = window.prompt("How much came in?", rupeesPlain(balancePaise));
    if (amount === null) return;
    var when = window.prompt("On what date? (YYYY-MM-DD)", state.today);
    if (!when) return;
    var note = window.prompt("Reference, if you have one (optional)", "") || "";
    record(invoiceId, { kind: "payment", amount: amount.trim(), on: when.trim(), note: note }, "Payment recorded.");
  }

  /* The plain form an input wants: 48500.50, no symbol and no grouping. */
  function rupeesPlain(paise) {
    var whole = Math.floor(paise / 100), fraction = paise % 100;
    return fraction ? whole + "." + (fraction < 10 ? "0" : "") + fraction : String(whole);
  }

  /* ---------- the invoice table ---------- */

  function drawInvoices() {
    var body = byId("invoice-table").tBodies[0];
    clear(body);
    byId("invoice-empty").hidden = state.invoices.length > 0;
    byId("invoice-table").hidden = state.invoices.length === 0;
    state.invoices.forEach(function (inv) { body.appendChild(invoiceRow(inv)); });
    drawDetail();
  }

  function invoiceRow(inv) {
    var st = inv.state, meta = STATUS[st.status] || { label: st.status, tone: "" };
    var row = el("tr", (st.status === "due" || st.status === "exhausted") ? "late" : "");
    if (inv.id === openInvoice) row.className += " sel";

    var status = el("td");
    status.appendChild(el("span", "chip " + meta.tone, meta.label));
    row.appendChild(status);

    row.appendChild(el("td", null, inv.customer));

    var number = el("td", "mono", inv.number);
    if (inv.issuedOn) number.appendChild(el("span", "sub2", "issued " + human(inv.issuedOn)));
    row.appendChild(number);

    row.appendChild(el("td", "mono", human(inv.dueOn)));

    var balance = el("td", "num", rupees(st.balancePaise));
    if (st.paidPaise) balance.appendChild(el("span", "sub2", rupees(st.paidPaise) + " received"));
    row.appendChild(balance);

    row.appendChild(el("td", "num", st.daysOverdue > 0 ? st.daysOverdue + "d" : "—"));
    row.appendChild(el("td", "mono", st.stepsSent + "/" + st.stepsTotal));

    var next = el("td");
    if (st.next && st.next.on) {
      next.appendChild(el("span", null, st.next.name));
      next.appendChild(el("span", "sub2", human(st.next.on)));
    } else if (st.next) {
      next.appendChild(el("span", null, st.next.name));
      next.appendChild(el("span", "sub2", "stopped"));
    } else {
      next.appendChild(el("span", "sub2", "nothing left to send"));
    }
    row.appendChild(next);

    var acts = el("td", "acts");
    var open = el("button", null, inv.id === openInvoice ? "Close" : "Open");
    open.type = "button";
    open.addEventListener("click", function () {
      openInvoice = inv.id === openInvoice ? "" : inv.id;
      drawInvoices();
    });
    acts.appendChild(open);
    row.appendChild(acts);
    return row;
  }

  /* ---------- one invoice opened out ---------- */

  function drawDetail() {
    var node = byId("invoice-detail");
    clear(node);
    if (!openInvoice) return;
    var inv = invoiceById(openInvoice);
    if (!inv) { openInvoice = ""; return; }
    var st = inv.state;

    var box = el("div", "detail");
    box.appendChild(el("h3", null, inv.customer + " · " + inv.number + " · " + rupees(inv.amountPaise)));
    box.appendChild(el("p", "why", st.why));

    var facts = el("dl");
    var rows = [["Due", human(inv.dueOn)], ["Balance", rupees(st.balancePaise)],
      ["Received", rupees(st.paidPaise)], ["Messages sent", st.stepsSent + " of " + st.stepsTotal]];
    if (st.promise) {
      rows.push(["Latest promise", rupees(st.promise.amountPaise) + " by " + human(st.promise.promiseOn) + " — " + st.promise.state]);
    }
    if (st.brokenPromises) rows.push(["Promises missed", st.brokenPromises]);
    rows.forEach(function (pair) {
      var cell = el("div");
      cell.appendChild(el("dt", null, pair[0]));
      cell.appendChild(el("dd", null, pair[1]));
      facts.appendChild(cell);
    });
    box.appendChild(facts);

    var acts = el("div", "acts");
    acts.appendChild(action("Record a payment", function () { askPayment(inv.id, st.balancePaise); }));
    acts.appendChild(action("Record a promise", function () { askPromise(inv.id, st.balancePaise); }));
    if (st.status === "hold") {
      acts.appendChild(action("Take it off hold", function () {
        record(inv.id, { kind: "release" }, "Off hold. The ladder carries on.");
      }));
    } else if (st.status !== "paid") {
      acts.appendChild(action("Put it on hold", function () {
        var why = window.prompt("Why is it on hold? Whoever reads this later needs to know.", "");
        if (!why) return;
        record(inv.id, { kind: "hold", note: why }, "On hold. Nothing is scheduled until you release it.");
      }));
    }
    acts.appendChild(action("Add a note", function () {
      var note = window.prompt("What happened?", "");
      if (!note) return;
      record(inv.id, { kind: "note", note: note }, "Noted.");
    }));
    acts.appendChild(action("Correct the invoice", function () { editInvoice(inv); }));
    if (inv.events.length) {
      var undo = action("Undo the last entry", function () {
        if (!window.confirm("Take the last entry off this invoice's history?")) return;
        api("POST", "api/undo" + query({ id: inv.id })).then(function (payload) {
          apply(payload);
          flash("The last entry has been taken off.", "ok");
        }).catch(fail);
      });
      undo.className = "danger";
      acts.appendChild(undo);
    }
    var remove = action("Delete the invoice", function () {
      if (!window.confirm("Delete invoice " + inv.number + " and everything recorded on it? This cannot be undone.")) return;
      api("DELETE", "api/invoice" + query({ id: inv.id })).then(function (payload) {
        openInvoice = "";
        apply(payload);
        flash("Deleted.", "ok");
      }).catch(fail);
    });
    remove.className = "danger";
    acts.appendChild(remove);
    box.appendChild(acts);

    box.appendChild(el("h3", null, "What was said"));
    if (!inv.events.length) {
      box.appendChild(el("p", "empty", "Nothing yet."));
    } else {
      var list = el("ul", "history");
      inv.events.forEach(function (ev) { list.appendChild(historyLine(ev)); });
      box.appendChild(list);
    }
    node.appendChild(box);
  }

  function action(label, onClick) {
    var button = el("button", null, label);
    button.type = "button";
    button.addEventListener("click", onClick);
    return button;
  }

  var KINDS = { sent: "Message sent", payment: "Payment received", promise: "Promised to pay",
    hold: "Put on hold", release: "Taken off hold", note: "Note" };

  function historyLine(ev) {
    var line = el("li");
    line.appendChild(el("span", "when", ev.on));
    line.appendChild(el("span", "kind", KINDS[ev.kind] || ev.kind));
    var detail = [];
    if (ev.stepName) detail.push(ev.stepName + " (" + ev.tone + ", " + (ev.channel === "sms" ? "SMS" : "WhatsApp") + ")");
    if (ev.to) detail.push("to +" + ev.to);
    if (ev.amountPaise) detail.push(rupees(ev.amountPaise));
    if (ev.promiseOn) detail.push("by " + human(ev.promiseOn));
    if (ev.note) detail.push(ev.note);
    if (detail.length) line.appendChild(el("span", null, " — " + detail.join(" · ")));
    if (ev.text) line.appendChild(el("p", "said", ev.text));
    return line;
  }

  /* ---------- customers ---------- */

  function drawCustomers() {
    var table = byId("customer-table"), body = table.tBodies[0];
    clear(body);
    table.hidden = state.customers.length === 0;
    state.customers.forEach(function (customer) {
      var invoices = state.invoices.filter(function (inv) { return inv.customerId === customer.id; }).length;
      var row = el("tr");
      var name = el("td", null, customer.name);
      if (customer.doNotContact) name.appendChild(el("span", "sub2", "has asked not to be messaged"));
      if (customer.notes) name.appendChild(el("span", "sub2", customer.notes));
      row.appendChild(name);
      row.appendChild(el("td", null, customer.contact || "—"));
      row.appendChild(el("td", "mono", customer.mobile ? "+" + customer.mobile : "—"));
      row.appendChild(el("td", null, customer.channel === "sms" ? "SMS" : "WhatsApp"));
      row.appendChild(el("td", "num", invoices));
      var acts = el("td", "acts");
      acts.appendChild(action("Edit", function () { editCustomer(customer); }));
      if (!invoices) {
        var remove = action("Delete", function () {
          if (!window.confirm("Remove " + customer.name + " from the book?")) return;
          api("DELETE", "api/customer" + query({ id: customer.id })).then(function (payload) {
            apply(payload);
            flash("Removed.", "ok");
          }).catch(fail);
        });
        remove.className = "danger";
        acts.appendChild(remove);
      }
      row.appendChild(acts);
      body.appendChild(row);
    });
  }

  function fillCustomerPicker() {
    var picker = byId("i-customer"), chosen = picker.value;
    clear(picker);
    if (!state.customers.length) {
      var none = el("option", null, "add a customer first");
      none.value = "";
      picker.appendChild(none);
      return;
    }
    state.customers.forEach(function (customer) {
      var option = el("option", null, customer.name);
      option.value = customer.id;
      picker.appendChild(option);
    });
    if (chosen) picker.value = chosen;
  }

  function editCustomer(customer) {
    byId("c-id").value = customer.id;
    byId("c-name").value = customer.name;
    byId("c-contact").value = customer.contact;
    byId("c-mobile").value = customer.mobile;
    byId("c-channel").value = customer.channel;
    byId("c-notes").value = customer.notes;
    byId("c-dnc").checked = customer.doNotContact;
    show("entry");
    byId("c-name").focus();
  }

  byId("customer-form").addEventListener("submit", function (event) {
    event.preventDefault();
    api("PUT", "api/customer", {
      id: byId("c-id").value, name: byId("c-name").value, contact: byId("c-contact").value,
      mobile: byId("c-mobile").value, channel: byId("c-channel").value,
      doNotContact: byId("c-dnc").checked, notes: byId("c-notes").value
    }).then(function (payload) {
      apply(payload);
      clearCustomerForm();
      flash("Customer saved.", "ok");
    }).catch(fail);
  });

  function clearCustomerForm() {
    byId("customer-form").reset();
    byId("c-id").value = "";
  }
  byId("c-clear").addEventListener("click", clearCustomerForm);

  function editInvoice(inv) {
    byId("i-id").value = inv.id;
    byId("i-customer").value = inv.customerId;
    byId("i-number").value = inv.number;
    byId("i-issued").value = inv.issuedOn;
    byId("i-due").value = inv.dueOn;
    byId("i-amount").value = rupeesPlain(inv.amountPaise);
    show("entry");
    byId("i-number").focus();
  }

  byId("invoice-form").addEventListener("submit", function (event) {
    event.preventDefault();
    api("PUT", "api/invoice", {
      id: byId("i-id").value, customerId: byId("i-customer").value, number: byId("i-number").value,
      issuedOn: byId("i-issued").value, dueOn: byId("i-due").value, amount: byId("i-amount").value
    }).then(function (payload) {
      apply(payload);
      clearInvoiceForm();
      flash("Invoice saved.", "ok");
    }).catch(fail);
  });

  function clearInvoiceForm() {
    byId("invoice-form").reset();
    byId("i-id").value = "";
    fillCustomerPicker();
  }
  byId("i-clear").addEventListener("click", clearInvoiceForm);

  /* ---------- CSV import ---------- */

  byId("import-run").addEventListener("click", function () {
    var input = byId("import-file"), report = byId("import-report");
    clear(report);
    if (!input.files || !input.files.length) { flash("Choose a CSV file first.", "bad"); return; }
    var reader = new FileReader();
    reader.onerror = function () { flash("That file could not be read.", "bad"); };
    reader.onload = function () {
      api("POST", "api/invoices.csv", reader.result, true).then(function (result) {
        report.appendChild(el("p", null, result.added + (result.added === 1 ? " invoice" : " invoices") + " imported."));
        if (result.warnings.length) {
          report.appendChild(el("p", null, "These rows were not imported:"));
          var list = el("ul", "warn-list");
          result.warnings.forEach(function (warning) { list.appendChild(el("li", null, warning)); });
          report.appendChild(list);
        }
        input.value = "";
        return load();
      }).catch(fail);
    };
    reader.readAsText(input.files[0]);
  });

  /* ---------- the ladder editor ---------- */

  var TONES = [["polite", "Polite"], ["firm", "Firm"], ["final", "Final"]];

  function field(label, hint, control) {
    var box = el("div", "field");
    var caption = el("label", null, label);
    if (hint) caption.appendChild(el("span", "hint", " " + hint));
    box.appendChild(caption);
    if (control.tagName === "TEXTAREA" || control.tagName === "SELECT") {
      box.appendChild(control);
    } else {
      var wrap = el("div", "inp");
      wrap.appendChild(control);
      box.appendChild(wrap);
    }
    caption.setAttribute("for", control.id);
    return box;
  }

  function input(id, type, value) {
    var node = el("input");
    node.id = id;
    node.type = type;
    node.value = value === undefined || value === null ? "" : String(value);
    node.addEventListener("input", function () { dirtyLadder = true; });
    return node;
  }

  function area(id, value, rows) {
    var node = el("textarea", "mono");
    node.id = id;
    node.rows = rows;
    node.value = value || "";
    node.addEventListener("input", function () { dirtyLadder = true; });
    return node;
  }

  function drawLadder() {
    var node = byId("ladder-editor");
    clear(node);
    ladder.forEach(function (step, at) { node.appendChild(stepEditor(step, at)); });
  }

  function stepEditor(step, at) {
    var box = el("div", "step");

    var head = el("div", "head");
    head.appendChild(el("span", "no", "Step " + (at + 1)));
    head.appendChild(el("span", "chip tone " + (step.tone === "final" ? "red" : step.tone === "firm" ? "amber" : ""), step.tone));
    head.appendChild(el("span", "sp2"));
    if (at > 0) head.appendChild(action("Move up", function () { swapSteps(at, at - 1); }));
    if (at < ladder.length - 1) head.appendChild(action("Move down", function () { swapSteps(at, at + 1); }));
    var remove = action("Delete", function () {
      if (!window.confirm("Delete step " + (at + 1) + "? Invoices already sent it keep that history, and the ladder will have one fewer rung.")) return;
      ladder.splice(at, 1);
      dirtyLadder = true;
      drawLadder();
    });
    remove.className = "danger";
    head.appendChild(remove);
    box.appendChild(head);

    var grid = el("div", "grid");
    var name = input("step-name-" + at, "text", step.name);
    name.addEventListener("input", function () { step.name = name.value; });
    grid.appendChild(field("What you call it", null, name));

    var tone = el("select");
    tone.id = "step-tone-" + at;
    TONES.forEach(function (pair) {
      var option = el("option", null, pair[1]);
      option.value = pair[0];
      tone.appendChild(option);
    });
    tone.value = step.tone;
    tone.addEventListener("change", function () { step.tone = tone.value; dirtyLadder = true; drawLadder(); });
    grid.appendChild(field("Tone", "it can only climb", tone));

    var offset = input("step-days-" + at, "number", step.offsetDays);
    offset.min = "-30"; offset.max = "365"; offset.step = "1";
    offset.addEventListener("input", function () { step.offsetDays = Number(offset.value); });
    grid.appendChild(field("Days after the due date", "negative is before it", offset));
    box.appendChild(grid);

    var whatsapp = area("step-wa-" + at, step.whatsapp, 6);
    whatsapp.addEventListener("input", function () { step.whatsapp = whatsapp.value; });
    box.appendChild(field("WhatsApp wording", null, whatsapp));

    var sms = area("step-sms-" + at, step.sms, 3);
    sms.addEventListener("input", function () { step.sms = sms.value; });
    box.appendChild(field("SMS wording", "shorter, plain characters, and this tool keeps links out of it", sms));

    var dlt = input("step-dlt-" + at, "text", step.dltTemplateId);
    dlt.addEventListener("input", function () { step.dltTemplateId = dlt.value; });
    box.appendChild(field("DLT content template ID", "optional; from your operator's portal", dlt));

    var forms = el("div", "forms");
    box.appendChild(forms);
    var row = el("div", "btnrow");
    var preview = el("button", "btn ghost", "Preview it");
    preview.type = "button";
    preview.addEventListener("click", function () { showPreview(step, forms); });
    row.appendChild(preview);
    box.appendChild(row);
    return box;
  }

  function swapSteps(a, b) {
    var held = ladder[a];
    ladder[a] = ladder[b];
    ladder[b] = held;
    dirtyLadder = true;
    drawLadder();
  }

  /* The preview is filled in by the Go package against a sample invoice and
     the owner's real pay details, so what is shown is what would go out. */
  function showPreview(step, into) {
    api("POST", "api/preview", { step: step }).then(function (out) {
      clear(into);
      into.appendChild(el("p", null, "On a sample invoice INV-0042 for ₹48,500, twelve days overdue:"));
      into.appendChild(el("pre", null, out.whatsapp));
      into.appendChild(el("p", null, "As an SMS:"));
      into.appendChild(el("pre", null, out.sms));
      var count = el("p", "smsc" + (out.smsCount.parts > 1 || out.smsCount.encoding !== "GSM-7" ? " bad2" : ""),
        out.smsCount.parts + (out.smsCount.parts === 1 ? " part" : " parts") + " · " + out.smsCount.encoding +
        " · " + out.smsCount.units + " units");
      into.appendChild(count);
      if (out.warnings.length) {
        var list = el("ul", "warnlist");
        out.warnings.forEach(function (warning) { list.appendChild(el("li", null, warning)); });
        into.appendChild(list);
      }
      into.appendChild(el("p", null, "To register this wording as a WhatsApp Business template" +
        (out.whatsappVars.length ? " ({{1}} = " + out.whatsappVars.join(", {{n}} = ") + ")" : "") + ":"));
      into.appendChild(el("pre", null, out.whatsappForm));
      into.appendChild(el("p", null, "To register the SMS wording as a DLT content template:"));
      into.appendChild(el("pre", null, out.dltForm));
    }).catch(fail);
  }

  byId("ladder-add").addEventListener("click", function () {
    var last = ladder.length ? ladder[ladder.length - 1] : null;
    ladder.push({
      key: "", name: "New step", tone: last ? last.tone : "polite",
      offsetDays: last ? last.offsetDays + 7 : 1,
      whatsapp: "Hello {contact}, invoice {invoice} from {business} is {overdue} overdue: {amount} is unpaid.\n\n{pay}",
      sms: "{business}: invoice {invoice} for {amount} is {overdue} overdue. {pay}",
      dltTemplateId: ""
    });
    dirtyLadder = true;
    drawLadder();
  });

  byId("ladder-save").addEventListener("click", function () {
    api("PUT", "api/ladder", { steps: ladder }).then(function (payload) {
      dirtyLadder = false;
      apply(payload);
      flash("The ladder is saved.", "ok");
    }).catch(fail);
  });

  byId("ladder-reset").addEventListener("click", function () {
    if (!window.confirm("Replace the ladder with the default four steps? Your wording will be lost.")) return;
    ladder = JSON.parse(JSON.stringify(state.defaults.ladder));
    dirtyLadder = true;
    drawLadder();
    flash("That is the default ladder, not yet saved. Press Save the ladder to keep it.");
  });

  function drawPlaceholders() {
    var node = byId("placeholders");
    node.className = "placeholders";
    clear(node);
    state.placeholders.forEach(function (placeholder) {
      var box = el("div");
      box.appendChild(el("code", null, "{" + placeholder.name + "}"));
      box.appendChild(el("span", null, " " + placeholder.meaning));
      node.appendChild(box);
    });
  }

  /* ---------- settings ---------- */

  function drawSettings() { fillSettings(state.settings); }

  function fillSettings(s) {
    byId("s-business").value = s.business;
    byId("s-upi").value = s.upiId;
    byId("s-payee").value = s.payeeName;
    byId("s-bank").value = s.bankDetails;
    byId("s-upilimit").value = rupeesPlain(s.upiLimitPaise);
    byId("s-gap").value = s.minGapDays;
    byId("s-grace").value = s.promiseGraceDays;
    byId("s-escalate").checked = s.escalateOnBrokenPromise;
    byId("s-holidays").value = (s.holidays || []).join("\n");
    byId("s-dlt-entity").value = s.dltEntityId;
    byId("s-dlt-header").value = s.dltHeader;
    var days = byId("s-weekdays");
    Array.prototype.forEach.call(days.options, function (option) {
      option.selected = (s.noSendWeekdays || []).indexOf(Number(option.value)) >= 0;
    });
  }

  Array.prototype.forEach.call(byId("panel-data").querySelectorAll("input, textarea, select"), function (node) {
    node.addEventListener("input", function () { dirtySettings = true; });
    node.addEventListener("change", function () { dirtySettings = true; });
  });

  byId("settings-save").addEventListener("click", function () {
    var days = [];
    Array.prototype.forEach.call(byId("s-weekdays").selectedOptions, function (option) { days.push(Number(option.value)); });
    var holidays = byId("s-holidays").value.split("\n").map(function (line) { return line.trim(); })
      .filter(function (line) { return line !== ""; });
    api("PUT", "api/settings", {
      business: byId("s-business").value, upiId: byId("s-upi").value.trim(),
      payeeName: byId("s-payee").value, bankDetails: byId("s-bank").value,
      upiLimit: byId("s-upilimit").value.trim() || "0",
      minGapDays: Number(byId("s-gap").value), promiseGraceDays: Number(byId("s-grace").value),
      escalateOnBrokenPromise: byId("s-escalate").checked,
      noSendWeekdays: days, holidays: holidays,
      dltEntityId: byId("s-dlt-entity").value, dltHeader: byId("s-dlt-header").value
    }).then(function (payload) {
      dirtySettings = false;
      apply(payload);
      flash("Settings saved.", "ok");
    }).catch(fail);
  });

  byId("settings-reset").addEventListener("click", function () {
    fillSettings(state.defaults.settings);
    dirtySettings = true;
    flash("Those are the defaults, not yet saved. Press Save these settings to keep them. Your business name, UPI ID and bank details have been cleared — type them in again before saving.");
  });

  byId("log-export").setAttribute("href", "api/log.csv");

  /* ---------- boot ---------- */

  byId("asof").addEventListener("change", function () { load(); });
  load();
})();
