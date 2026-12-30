function beginSavedEventSetup(result, event) {
  const token = result?._meta?.sneat_saved_event?.create_token;
  if (!event?.event_id || !args.space_id || !caps.serverTools || !token) {
    savedEventSetup = null;
    return;
  }
  if (setupIsCurrent(savedEventSetup) && savedEventSetup.key.create_token === token) return;
  const state = {
    key: { event_id: event.event_id, space_id: args.space_id, create_token: token },
    mode: "loading", selected: new Set(), amount: "", currency: "", note: "",
  };
  savedEventSetup = state;
  queueMicrotask(() => loadSavedEventSetup(state));
}

function setupIsCurrent(state) {
  return state && state === savedEventSetup && created &&
    picked?.event_id === state.key.event_id && args.space_id === state.key.space_id;
}

async function setupCall(operation, args) {
  const result = await ask("tools/call", { name: "saved_event_setup_" + operation, arguments: args });
  const view = result?._meta?.sneat_saved_event;
  if (!view) throw Error("Missing setup result");
  return view;
}

function refreshSavedEventSetup(state, focus) {
  if (!setupIsCurrent(state)) return;
  const old = root.querySelector(".saved-event-setup"),
    next = renderSavedEventSetup(state);
  old?.replaceWith(next);
  if (focus) next.querySelector(focus)?.focus({ preventScroll: true });
}

async function loadSavedEventSetup(state, done = false, focus = false) {
  if (!setupIsCurrent(state) || state.pending) return;
  state.pending = true;
  if (!done) state.mode = "loading";
  refreshSavedEventSetup(state);
  try {
    const view = await setupCall("open", state.key);
    if (!setupIsCurrent(state)) return;
    state.view = view;
    const eligible = new Set((view.participants || []).filter((p) => !p.already_participating).map((p) => p.contact_id));
    state.selected = new Set([...state.selected].filter((id) => eligible.has(id)));
    if (!view.can_add_expected_cost || view.series) {
      state.amount = "";
      state.currency = "";
    }
    state.mode = done ? "done" : "edit";
    state.note = "";
  } catch {
    if (!done) state.mode = "unavailable";
  } finally {
    state.pending = false;
    refreshSavedEventSetup(state, focus ? "h2" : "");
  }
}

function setupMoney(value) {
  const minor = String(value.amount_minor).padStart(3, "0");
  return value.currency + " " + minor.slice(0, -2) + "." + minor.slice(-2);
}

function setupCost(state) {
  if (!state.amount.trim() && !state.currency) return;
  const match = /^(\d+)(?:[.,](\d{1,2}))?$/.exec(state.amount.trim()),
    minor = match ? Number(match[1] + (match[2] || "").padEnd(2, "0")) : 0;
  if (minor <= 0 || !Number.isSafeInteger(minor) || !["EUR", "GBP", "USD"].includes(state.currency))
    throw Error("Enter a positive total with up to two decimals and choose its currency.");
  return { amount_minor: minor, currency: state.currency };
}

function settingField(label, field) {
  const node = el("label", "", label);
  node.append(field);
  return node;
}

function savedEventForm(section, actions, state) {
  const people = state.view.participants || [];
  let review;
  const update = () => { review.disabled = !state.selected.size && !state.amount.trim() && !state.currency; };
  if (people.length) {
    section.append(el("h3", "", "Participants"));
    for (const p of people) {
      const input = el("input");
      input.type = "checkbox";
      input.checked = Boolean(p.already_participating) || state.selected.has(p.contact_id);
      input.disabled = Boolean(p.already_participating);
      input.onchange = () => {
        if (input.checked) state.selected.add(p.contact_id);
        else state.selected.delete(p.contact_id);
        update();
      };
      const label = el("label", "setup-person");
      label.append(input, el("span", "", p.display_name));
      section.append(label);
    }
  }
  if (state.view.can_add_expected_cost && !state.view.series) {
    section.append(el("h3", "", "Expected cost"), el("p", "hint", "Optional total for this occurrence."));
    const pair = el("div", "setup-cost"),
      amount = el("input"), currency = el("select");
    amount.inputMode = "decimal";
    amount.maxLength = 21;
    amount.value = state.amount;
    currency.setAttribute("aria-label", "Currency");
    for (const code of ["", "EUR", "GBP", "USD"]) {
      const option = el("option", "", code || "Choose currency");
      option.value = code;
      currency.append(option);
    }
    currency.value = state.currency;
    amount.oninput = () => { state.amount = amount.value; update(); };
    currency.onchange = () => { state.currency = currency.value; update(); };
    pair.append(settingField("Total amount", amount), settingField("Currency", currency));
    section.append(pair);
  }
  actions.append(btn("Skip", () => { state.mode = "skipped"; refreshSavedEventSetup(state, "h2"); }));
  if (people.some((p) => !p.already_participating) || state.view.can_add_expected_cost && !state.view.series) {
    review = btn("Review details", () => reviewSavedEventSetup(state), "primary");
    actions.append(review);
    update();
  }
}

function renderSavedEventSetup(state) {
  const section = el("section", "saved-event-setup"),
    heading = el("h2", "", state.mode === "review" ? "Review event details" : "Optional event details"),
    actions = el("div", "row setup-actions");
  heading.tabIndex = -1;
  section.append(heading);
  if (state.view?.estimate)
    section.append(el("p", "note", "Expected cost · " + setupMoney(state.view.estimate)));
  if (state.mode === "edit") {
    savedEventForm(section, actions, state);
  } else if (state.mode === "review") {
    const review = state.review,
      cost = review.confirmation.expected_cost;
    if (review.names?.length)
      section.append(el("h3", "", "Add participants"), el("p", "", review.names.join(", ")));
    if (cost)
      section.append(el("h3", "", "Expected total"), el("p", "", setupMoney(cost)));
    actions.append(btn("Edit", () => {
      state.mode = "edit";
      refreshSavedEventSetup(state, "h2");
    }), btn("Save details", () => saveSavedEventSetup(state), "primary"));
  } else if (state.mode === "uncertain") {
    actions.append(btn("Check save", () => checkSavedEventSetup(state)));
    if (state.receiptMissing && Date.now() < Date.parse(state.review.confirmation.review.expires_at))
      actions.append(btn("Retry save", () => saveSavedEventSetup(state), "primary"));
    else if (state.receiptMissing)
      actions.append(btn("Review again", () => loadSavedEventSetup(state, false, true), "primary"));
  } else if (state.mode === "stale" || state.mode === "unavailable") {
    actions.append(btn("Reload details", () => loadSavedEventSetup(state, false, true)));
  } else if (state.mode === "skipped") {
    actions.append(btn("Add event details", () => loadSavedEventSetup(state, false, true)));
  }
  const messages = {
    loading: "Loading options…",
    stale: "The event details changed. Reload the options and review them again.",
    unavailable: "Optional details are unavailable. Your event is saved.",
    done: "Event details saved.",
  };
  const status = state.note || messages[state.mode];
  if (status) {
    const p = el("p", "note", status);
    p.role = "status";
    section.append(p);
  }
  if (state.pending) for (const control of section.querySelectorAll("input,select")) control.disabled = true;
  if (actions.childElementCount) {
    if (state.pending) for (const control of actions.children) control.disabled = true;
    section.append(actions);
  }
  return section;
}

async function reviewSavedEventSetup(state) {
  if (!setupIsCurrent(state) || state.pending) return;
  let cost;
  try {
    cost = setupCost(state);
  } catch (error) {
    state.note = error.message;
    refreshSavedEventSetup(state, "[inputmode=decimal]");
    return;
  }
  state.pending = true;
  state.note = "Reviewing details…";
  refreshSavedEventSetup(state);
  try {
    const request = { ...state.key, review: state.view.review, request_id: draftOperationID(), contact_ids: [...state.selected] };
    if (cost) request.expected_cost = cost;
    const review = await setupCall("review", request);
    state.review = review;
    state.mode = review.stale ? "stale" : "review";
    state.note = "";
  } catch {
    state.note = "Could not review these details. Check your choices or reload the card.";
  } finally {
    state.pending = false;
    refreshSavedEventSetup(state, "h2");
  }
}

async function saveSavedEventSetup(state) {
  if (!setupIsCurrent(state) || state.pending) return;
  if (Date.now() >= Date.parse(state.review.confirmation.review.expires_at)) {
    state.mode = "stale";
    state.note = "This review expired. Reload the options and review them again.";
    refreshSavedEventSetup(state, "h2");
    return;
  }
  await finishSavedEventSetup(state, "save");
}

async function checkSavedEventSetup(state) {
  if (!setupIsCurrent(state) || state.pending) return;
  await finishSavedEventSetup(state, "result");
}

async function finishSavedEventSetup(state, operation) {
  state.pending = true;
  state.receiptMissing = false;
  state.note = operation === "save" ? "Saving event details…" : "Checking the save…";
  refreshSavedEventSetup(state);
  try {
    const result = await setupCall(operation, state.review.confirmation);
    if (result.applied) {
      state.mode = "done";
      state.note = "";
    } else if (result.stale) {
      state.mode = "stale";
      state.note = "";
    } else if (operation === "result") {
      state.receiptMissing = true;
      state.note = Date.now() < Date.parse(state.review.confirmation.review.expires_at)
        ? "No saved change was found. You can retry these reviewed details."
        : "No saved change was found and this review expired. Review the current options again.";
    } else {
      throw Error("Unconfirmed save");
    }
  } catch {
    state.mode = "uncertain";
    state.note = "The details save is unconfirmed. Check the save before retrying. Your event is saved.";
  } finally {
    state.pending = false;
    refreshSavedEventSetup(state, "h2");
  }
  if (state.mode === "done") await loadSavedEventSetup(state, true);
}
