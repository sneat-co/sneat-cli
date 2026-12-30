function showSneatEditor(container, ask, initial, result, backToCalendar) {
  function element(tag, text = "") {
    const node = document.createElement(tag);
    node.textContent = text;
    return node;
  }
  function button(label, action, primary = false) {
    const node = element("button", label);
    node.type = "button";
    if (primary) node.className = "primary";
    node.onclick = action;
    return node;
  }
  function grouping(...children) {
    const row = element("div");
    row.className = "sneat-actions";
    row.append(...children);
    return row;
  }

  const root = element("section");
  root.className = "sneat-editor";
  container.replaceChildren(root);
  let card = result._meta.sneat_card;
  let listed = card.kind === "contacts" ? result.structuredContent : null;
  let search = initial.query || "";
  let draft, review, awaitingReload = false, saved = false, initialRender = true;
  const report = element("p");
  report.role = "status";
  report.setAttribute("aria-atomic", "true");
  report.tabIndex = -1;

  function header(title, notice) {
    const heading = element("h1", title);
    heading.tabIndex = -1;
    const context = element("p", [card.space || "Sneat", card.title !== title ? card.title : "", card.time_zone].filter(Boolean).join(" · "));
    context.className = "sneat-context";
    root.replaceChildren(heading, context);
    if (notice) root.append(element("p", notice));
    root.append(report);
    if (!initialRender || backToCalendar) heading.focus({ preventScroll: true });
    initialRender = false;
  }
  async function invoke(name, values, pending, unavailable) {
    const controls = [...root.querySelectorAll("button, input, textarea")];
    controls.forEach((control) => { control.disabled = true; });
    report.textContent = pending;
    try {
      const response = await ask("tools/call", {
        name, arguments: { space_id: initial.space_id, ...values },
      });
      if (!response?._meta?.sneat_card) throw Error("Unavailable");
      report.textContent = "";
      return response;
    } catch {
      report.textContent = unavailable;
      return null;
    } finally {
      controls.forEach((control) => { control.disabled = false; });
    }
  }
  function searchPage() {
    const autofocus = !initialRender;
    header("Contacts");
    const form = element("div");
    form.className = "sneat-search";
    form.role = "search";
    const field = element("input");
    field.type = "search";
    field.value = search;
    field.maxLength = 100;
    field.setAttribute("aria-label", "Search names");
    field.placeholder = "Search names";
    async function runSearch() {
      search = field.value;
      const response = await invoke("contacts_search", { query: search }, "Searching contacts…", "Search unavailable. Try again.");
      if (response) {
        listed = response.structuredContent;
        searchPage();
      } else {
        field.focus({ preventScroll: true });
      }
    }
    const submit = button("Search", runSearch);
    field.onkeydown = (event) => {
      if (event.key === "Enter" && !event.isComposing) {
        event.preventDefault();
        runSearch();
      }
    };
    form.append(field, submit);
    root.append(form);
    const contacts = listed?.contacts || [];
    if (!contacts.length) root.append(element("p", "No matching contacts."));
    for (const contact of contacts) {
      const open = button(contact.title || "Contact", () => openCard(contact.id));
      open.className = "sneat-contact";
      root.append(open);
    }
    if (listed?.truncated) root.append(element("p", "More matches are available. Narrow your search."));
    if (autofocus) field.focus({ preventScroll: true });
  }
  function entity() {
    return card.kind === "happening" ? { happening_id: card.target } : { contact_id: card.target };
  }
  async function openCard(id) {
    const happening = card.kind === "happening";
    const target = id ? { contact_id: id } : entity();
    const focus = document.activeElement;
    const response = await invoke(happening ? "happening_open" : "contact_open", target, "Opening details…", "This item is unavailable. Try again.");
    if (!response) focus?.focus({ preventScroll: true });
    if (!response) return;
    card = response._meta.sneat_card;
    awaitingReload = false;
    draft = review = null;
    details();
  }
  function details(focus) {
    header(card.title || "Details", card.reason);
    if (card.scope === "series") root.append(element("p", "Recurring happening"));
    const values = element("dl");
    for (const field of card.fields || []) {
      if (field.value) values.append(element("dt", field.label), element("dd", field.value));
    }
    root.append(values);
    const actions = grouping();
    if (listed) actions.append(button("Back to contacts", () => {
      report.textContent = "";
      searchPage();
    }));
    if (backToCalendar) actions.append(button("Back to calendar", () => backToCalendar(saved)));
    if (awaitingReload) actions.append(button("Reload", () => openCard(), true));
    else if (card.can_edit) actions.append(button("Edit", () => edit(), true));
    if (actions.children.length) root.append(actions);
    if (focus === "edit" || focus === "reload") actions.lastElementChild?.focus({ preventScroll: true });
    if (focus === "status") report.focus({ preventScroll: true });
  }
  function cancel() {
    draft = review = null;
    report.textContent = "";
    details("edit");
  }
  function edit() {
    header("Edit " + (card.kind === "contact" ? "contact" : "happening"), card.reason);
    const form = element("div");
    const fields = element("fieldset");
    const controls = new Map();
    const scheduleKeys = ["start_date", "start_time", "end_date", "end_time"];
    for (const field of card.fields.filter((value) => value.input)) {
      const label = element("label", field.label);
      const input = element(field.input === "textarea" ? "textarea" : "input");
      if (field.input !== "textarea") input.type = field.input;
      input.value = draft?.schedule?.[field.key] ?? draft?.[field.key] ?? field.value;
      if (card.kind === "contact") input.maxLength = 100;
      controls.set(field.key, input);
      label.append(input);
      fields.append(label);
    }
    let series;
    if (card.scope === "series") {
      series = element("input");
      series.type = "checkbox";
      series.required = true;
      series.checked = draft?.scope === "series";
      const choice = element("label");
      choice.append(series, "Apply changes to the entire series");
      fields.append(choice);
    }
    form.append(fields);
    const title = controls.get("title");
    if (title) {
      title.required = true;
      title.oninput = () => title.setCustomValidity("");
    }
    async function runReview() {
      if (series && !series.reportValidity()) return;
      if (title && !title.value.trim()) {
        title.setCustomValidity("Enter a title.");
        title.reportValidity();
        return;
      }
      const patch = { ...entity(), revision: card.revision };
      if (card.scope) patch.scope = card.scope;
      const schedule = {};
      let scheduleChanged = false;
      for (const field of card.fields) {
        if (!controls.has(field.key)) continue;
        const input = controls.get(field.key);
        if (scheduleKeys.includes(field.key)) {
          schedule[field.key] = input.value;
          scheduleChanged ||= input.value !== field.value;
        } else if (input.value !== field.value) patch[field.key] = input.value;
      }
      if (scheduleChanged) patch.schedule = schedule;
      const changed = card.fields.some((field) => field.key in patch) || scheduleChanged;
      if (!changed) {
        report.textContent = "Change a field to review it.";
        controls.values().next().value?.focus({ preventScroll: true });
        return;
      }
      draft = patch;
      const response = await invoke(card.kind + "_edit_preview", draft, "Preparing review…", "Could not review the changes. Check the fields and try again.");
      if (!response) {
        focusField();
        return;
      }
      review = response._meta.sneat_card;
      if (review.stale) {
        reloadNotice("This item changed. Reload it and review again.");
      } else {
        confirm();
      }
    }
    form.onkeydown = (event) => {
      if (event.target.tagName === "INPUT" && event.key === "Enter" && !event.isComposing) {
        event.preventDefault();
        runReview();
      }
    };
    form.append(grouping(button("Cancel", cancel), button("Review changes", runReview, true)));
    function focusField() {
      const field = [...controls].find(([key]) => key in (draft || {}) || key in (draft?.schedule || {}));
      (field?.[1] || controls.values().next().value)?.focus({ preventScroll: true });
    }
    root.append(form);
    focusField();
  }
  function reloadNotice(message) {
    report.textContent = message;
    awaitingReload = true;
    draft = review = null;
    details("reload");
  }
  function confirm() {
    header("Review changes", review.after.reason);
    if (review.after.scope === "series") root.append(element("p", "These changes apply to the entire series."));
    const display = review.after.fields.find((field) => field.key === "full_name");
    if (display?.value) {
      const unchanged = element("dl");
      unchanged.append(element("dt", "Unchanged display name"), element("dd", display.value));
      root.append(unchanged);
    }
    const previous = new Map(review.before.fields.map((field) => [field.key, field.value]));
    let differences = 0;
    for (const field of review.after.fields) {
      const before = previous.get(field.key) || "";
      if (before === field.value) continue;
      differences++;
      const line = element("div");
      line.className = "sneat-difference";
      line.append(element("h2", field.label));
      const comparison = element("div");
      comparison.className = "sneat-comparison";
      comparison.append(element("p", "Before\n" + (before || "Empty")),
        element("p", "After\n" + (field.value || "Empty")));
      line.append(comparison);
      root.append(line);
    }
    const actions = grouping(button("Cancel", cancel), button("Back to edit", () => {
      review = null;
      edit();
    }));
    if (differences) {
      actions.append(button("Save changes", async () => {
        const response = await invoke(card.kind + "_edit_save", { ...draft, proof: review.proof }, "Saving changes…", "Could not verify the save.");
        if (!response) {
          reloadNotice("Could not verify the save. Reload to check the current values.");
          return;
        }
        const updated = response._meta.sneat_card;
        if (updated.stale) {
          reloadNotice("This item changed. Reload it and review again.");
          return;
        }
        card = updated;
        draft = review = null;
        saved = true;
        report.textContent = card.kind === "contact" ? "Contact saved." : "Happening saved.";
        details("status");
      }, true));
    } else {
      root.append(element("p", "No values changed."));
    }
    root.append(actions);
  }
  if (listed) searchPage();
  else details();
}
