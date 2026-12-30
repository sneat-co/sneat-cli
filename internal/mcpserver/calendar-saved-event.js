const maxSavedEventPeople = 50;
const setupCurrencies = ["EUR", "GBP", "USD"];

function setupFor(event, space = args.space_id) {
  return savedEventSetups.get(JSON.stringify([space, event?.event_id]));
}

function beginSavedEventSetup(result, event) {
  const init = result?._meta?.sneat_saved_event,
    space = init?.space_id || args.space_id;
  if (!event?.event_id || !space || !init || (args.space_id && args.space_id !== space)) return;
  const previous = setupFor(event, space);
  if (previous && (!init.create_token || previous.key.create_token === init.create_token)) return;
  const state = {
    key: { event_id: event.event_id, space_id: space, create_token: init.create_token },
    mode: "loading", selected: new Set(), amount: "", currency: "", note: "",
  };
  savedEventSetups.set(JSON.stringify([space, event.event_id]), state);
  if (!caps.serverTools || !init.create_token) {
    state.mode = "plain";
    state.note = init.warning || "Optional details are unavailable in this chat. Open this saved event in Sneat to add them.";
  } else if (init.view) {
    applySavedEventView(state, init.view, "edit");
    state.originalView = true;
  } else if (init.warning) {
    state.mode = "unavailable";
    state.note = init.warning;
  } else {
    queueMicrotask(() => loadSavedEventSetup(state));
  }
}

function setupIsCurrent(state) {
  return state && setupFor(picked) === state;
}

async function setupCall(operation, args) {
  const result = await ask("tools/call", { name: "saved_event_setup_" + operation, arguments: args });
  const view = result?._meta?.sneat_saved_event;
  if (!view) throw Error("Missing setup result");
  return view;
}

function refreshSavedEventSetup(state, target) {
  if (!setupIsCurrent(state)) return;
  const section = root.querySelector(".saved-event-setup");
  if (!section) return;
  const hadFocus = section.contains(document.activeElement);
  updateEventHeading(root.querySelector(".detail"), picked, state);
  updateSavedEventSetup(section, state);
  if (target || (hadFocus && !section.contains(document.activeElement)))
    (section.querySelector(target || "h2") || section.querySelector("h2")).focus({ preventScroll: true });
  for (const control of root.querySelectorAll("[data-setup-leave]")) control.disabled = Boolean(state.pending);
}

function applySavedEventView(state, view, mode) {
  const removed = (state.view?.participants || []).filter((p) => state.selected.has(p.contact_id));
  state.view = view;
  const eligible = new Set((view.participants || []).filter((p) => !p.already_participating).map((p) => p.contact_id));
  state.selected = new Set([...state.selected].filter((id) => eligible.has(id)));
  const costUnavailable = !canAddSetupCost(view),
    costCleared = mode === "edit" && costUnavailable && (state.amount.trim() || state.currency);
  if (costUnavailable) {
    state.amount = "";
    state.currency = "";
    state.currencyPinned = false;
  }
  if (costUnavailable || view.suggested_currency) {
    state.countryCurrency = state.countryNote = "";
    state.countryOpen = false;
  }
  state.mode = mode;
  state.canReload = false;
  state.originalView = false;
  state.invalid = "";
  state.costError = "";
  state.memberStale = false;
  const missing = removed.filter((p) => !eligible.has(p.contact_id)).map((p) => p.display_name);
  state.note = [costCleared && "The expected cost was removed from this draft. Open the event in Sneat to check it.",
    missing.length && "Removed from this draft: " + missing.join(", ") + "."].filter(Boolean).join(" ");
}

async function loadSavedEventSetup(state, mode = "edit") {
  if (!setupIsCurrent(state) || state.pending) return;
  state.pending = true;
  if (mode === "edit") state.mode = "loading";
  refreshSavedEventSetup(state);
  try {
    const request = mode === "done" ? { ...state.key, saved_confirmation: state.appliedConfirmation } : state.key;
    const view = await setupCall("open", request);
    if (!setupIsCurrent(state)) return;
    applySavedEventView(state, view, mode);
  } catch {
    if (mode === "edit") state.mode = "unavailable";
  } finally {
    state.pending = false;
    refreshSavedEventSetup(state);
  }
}

function setupMoney(value) {
  const minor = String(value.amount_minor).padStart(3, "0");
  return value.currency + " " + minor.slice(0, -2) + "." + minor.slice(-2);
}

function setupCost(state) {
  if (!state.amount.trim()) return;
  const match = /^(\d+)(?:[.,](\d{1,2}))?$/.exec(state.amount.trim()),
    minor = match ? Number(match[1] + (match[2] || "").padEnd(2, "0")) : 0;
  if (minor <= 0 || !Number.isSafeInteger(minor)) {
    state.invalid = "amount";
    throw Error("Enter a positive total with up to two decimals.");
  }
  if (!setupCurrencies.includes(state.currency)) {
    state.invalid = "currency";
    throw Error("Choose its currency.");
  }
  return { amount_minor: minor, currency: state.currency };
}

function settingField(label, field) {
  const node = el("label", "", label);
  node.append(field);
  return node;
}

function canAddSetupCost(view) {
  return view?.can_add_expected_cost && !view.series;
}

function hasSetupOptions(view) {
  return canAddSetupCost(view) || (view?.participants || []).some((p) => !p.already_participating);
}

function editingSetup(state, field, target, update) {
  state[field] = target.value;
  if (field === "currency") state.currencyPinned = true;
  if (field === "amount" && state.amount.trim() && !state.currencyPinned) {
    state.currency = displayedSetupCurrency(state);
    state.currencyPinned = true;
  }
  if (state.invalid) {
    const section = target.closest(".saved-event-setup"),
      invalid = section.querySelector("[aria-invalid=true]");
    validateSetupCost(state);
    invalid?.removeAttribute("aria-invalid");
    invalid?.removeAttribute("aria-describedby");
    if (state.invalid) {
      const field = section.querySelector(`[data-setup-field="${state.invalid}"]`);
      field?.setAttribute("aria-invalid", "true");
      field?.setAttribute("aria-describedby", "saved-event-setup-status");
    }
    section.querySelector("[role=status]").textContent = setupEditStatus(state);
  }
  update();
}

function setupEditStatus(state) {
  return [state.note, state.costError, state.countryNote].filter(Boolean).join(" ");
}

function validateSetupCost(state) {
  state.invalid = state.costError = "";
  try { return setupCost(state); } catch (error) { state.costError = error.message; }
}

function displayedSetupCurrency(state) {
  if (state.currencyPinned) return state.currency;
  const { currency_source: source, suggested_currency: suggestion } = state.view;
  return source?.endsWith("_primary") && setupCurrencies.includes(suggestion) ? suggestion : "";
}

function renderSetupCurrencyHint(fields, state) {
  const { currency_source: source, suggested_currency: suggestion } = state.view;
  const code = state.countryCurrency || suggestion;
  if (code && !setupCurrencies.includes(code)) {
    const choice = displayedSetupCurrency(state);
    fields.append(el("p", "hint", code + " is unavailable here. " + (choice
      ? "You chose " + choice + "." : "Choose EUR, GBP or USD, or leave the cost blank.")));
  } else if (code && (!state.currencyPinned || !state.currency || state.countryCurrency && code !== state.currency)) {
    if (source?.endsWith("_primary") && !state.countryCurrency && !state.currencyPinned) {
      fields.append(el("p", "hint", code + (source === "space_primary" ? " is this Space’s default." : " is your default.")));
    } else {
      const row = el("div", "row");
      const use = btn("Use " + code, () => {
        state.currency = code;
        state.currencyPinned = true;
        if (state.invalid) validateSetupCost(state);
        refreshSavedEventSetup(state, '[data-setup-field="amount"]');
      });
      use.dataset.setupField = "use-currency";
      const basis = state.countryCurrency ? "the country you chose" : {
        space_country: "this Space’s country", user_country: "your country", space_primary: "this Space’s default", user_primary: "your default",
      }[source];
      row.append(el("span", "hint", "Suggested from " + basis + "."), use);
      fields.append(row);
    }
  }
}

function renderSetupCountry(fields, state) {
  if (!state.view.needs_country || state.countrySkipped) return;
  if (!state.countryOpen) {
    fields.append(btn(state.countryCurrency ? "Change country" : "Suggest from a country", () => {
      state.countryOpen = true;
      refreshSavedEventSetup(state, '[data-setup-field="country"]');
    }));
    return;
  }
  const picker = el("select");
  picker.dataset.setupField = "country";
  picker.setAttribute("aria-label", "Country");
  populateCurrencyCountries(picker);
  picker.value = state.currencyCountry || "";
  const suggest = btn("Suggest currency", async () => {
    if (!picker.value) return;
    state.currencyCountry = picker.value;
    state.pending = true;
    state.countryCurrency = state.countryNote = "";
    refreshSavedEventSetup(state);
    try {
      const result = await setupCall("open", { ...state.key, country: state.currencyCountry });
      state.countryCurrency = result.suggested_currency || "";
      state.countryOpen = !state.countryCurrency;
      if (state.countryOpen) state.countryNote = "A currency could not be suggested for that country. Choose another country or enter a currency.";
    } catch {
      state.countryNote = "Could not look up a currency. Try again or choose a currency manually.";
    } finally {
      state.pending = false;
      const canUseSuggestion = setupCurrencies.includes(state.countryCurrency) &&
        (!state.currencyPinned || state.currency !== state.countryCurrency);
      const focus = state.countryOpen ? "country" : canUseSuggestion ? "use-currency" : "currency";
      refreshSavedEventSetup(state, `[data-setup-field="${focus}"]`);
    }
  });
  picker.onchange = () => {
    state.currencyCountry = picker.value;
    suggest.disabled = !picker.value;
  };
  suggest.disabled = !picker.value;
  const row = el("div", "row setup-country");
  row.append(settingField("Country", picker), suggest, btn("Skip country", () => {
    state.countrySkipped = true;
    state.countryCurrency = state.countryNote = "";
    refreshSavedEventSetup(state, '[data-setup-field="currency"]');
  }));
  fields.append(row);
}

function savedEventForm(fields, actions, state) {
  const people = state.view.participants || [], choices = [];
  let review, reload, capNotice, clearCost;
  const update = () => {
    for (const input of choices) input.disabled = !input.checked && state.selected.size >= maxSavedEventPeople;
    if (capNotice) capNotice.textContent = state.selected.size >= maxSavedEventPeople
      ? "50 selected. Deselect someone to choose another person." : "Choose up to 50 at a time.";
    if (clearCost) clearCost.hidden = !state.amount && !state.currency;
    review.disabled = !state.selected.size && !state.amount.trim();
  };
  if (people.length) {
    const group = el("fieldset", "setup-people");
    group.append(el("legend", "", "Suggested family members"));
    if (people.filter((p) => !p.already_participating).length > maxSavedEventPeople) {
      capNotice = el("p", "hint");
      capNotice.id = "setup-people-limit";
      capNotice.setAttribute("aria-live", "polite");
      group.setAttribute("aria-describedby", capNotice.id);
      group.append(capNotice);
    }
    for (const p of people) {
      const input = el("input");
      input.type = "checkbox";
      input.checked = Boolean(p.already_participating) || state.selected.has(p.contact_id);
      input.disabled = Boolean(p.already_participating);
      if (!input.disabled) choices.push(input);
      input.onchange = () => {
        if (input.checked && !state.selected.has(p.contact_id) && state.selected.size >= maxSavedEventPeople)
          input.checked = false;
        if (input.checked) state.selected.add(p.contact_id);
        else state.selected.delete(p.contact_id);
        if (state.memberStale && !input.checked) {
          state.memberStale = false;
          state.note = "";
          reload?.classList.remove("primary");
          review.classList.add("primary");
          fields.closest(".saved-event-setup").querySelector("[role=status]").textContent = setupEditStatus(state);
        }
        update();
      };
      const label = el("label", "setup-person"), name = el("span", "", p.display_name);
      if (p.already_participating)
        name.append(el("small", "setup-existing", state.originalView ? "Already participating when created" : "Already participating"));
      label.append(input, name);
      group.append(label);
    }
    fields.append(group);
  }
  if (state.view.contacts_required)
    fields.append(el("p", "note", "Reconnect Sneat App from your assistant’s settings and enable Contacts: Read names for this Family Space to add participants."));
  if (canAddSetupCost(state.view)) {
    fields.append(el("h3", "", "Expected cost"), el("p", "hint", "Optional total for this occurrence."));
    const pair = el("div", "setup-cost"),
      amount = el("input"), currency = el("select");
    amount.inputMode = "decimal";
    amount.maxLength = 21;
    amount.value = state.amount;
    amount.dataset.setupField = "amount";
    currency.setAttribute("aria-label", "Currency");
    currency.dataset.setupField = "currency";
    for (const code of ["", ...setupCurrencies]) {
      const option = el("option", "", code || "Choose currency");
      option.value = code;
      currency.append(option);
    }
    currency.value = displayedSetupCurrency(state);
    if (state.invalid) {
      const field = state.invalid === "amount" ? amount : currency;
      field.setAttribute("aria-invalid", "true");
      field.setAttribute("aria-describedby", "saved-event-setup-status");
    }
    amount.oninput = () => editingSetup(state, "amount", amount, update);
    const hint = el("div");
    currency.onchange = () => {
      editingSetup(state, "currency", currency, update);
      hint.replaceChildren();
      renderSetupCurrencyHint(hint, state);
    };
    pair.append(settingField("Total amount", amount), settingField("Currency", currency));
    fields.append(pair);
    renderSetupCurrencyHint(hint, state);
    fields.append(hint);
    renderSetupCountry(fields, state);
    clearCost = btn("Clear estimate", () => {
      state.amount = state.currency = state.invalid = state.costError = "";
      state.currencyPinned = false;
      refreshSavedEventSetup(state, '[data-setup-field="amount"]');
    });
    fields.append(clearCost);
  }
  if (state.canReload || state.originalView) {
    reload = btn("Reload details", () => loadSavedEventSetup(state), state.memberStale ? "primary" : "");
    actions.append(reload);
  }
  if (!hasSetupOptions(state.view)) {
    if (!state.view.contacts_required && !people.length && !state.view.estimate)
      fields.append(el("p", "note", "There are no optional details to add to this saved event."));
    return;
  }
  actions.append(btn("Skip", () => {
    state.mode = "skipped";
    state.invalid = "";
    state.note = "";
    refreshSavedEventSetup(state);
  }));
  review = btn("Review details", () => reviewSavedEventSetup(state), state.memberStale ? "" : "primary");
  actions.append(review);
  update();
}

function setupLeaveButton(label, action, state, cls = "") {
  if (!state) return btn(label, action, cls);
  const button = btn(label, () => {
    if (state.pending) return;
    const hasDraft = setupSaveUnconfirmed(state) || state.mode === "review" ||
      (["edit", "stale", "unavailable"].includes(state.mode) && (state.selected.size || state.amount.trim() || state.currency));
    if (!hasDraft) { action(); return; }
    state.leave = action;
    refreshSavedEventSetup(state, "h2");
  }, cls);
  button.dataset.setupLeave = "";
  button.disabled ||= Boolean(state.pending);
  return button;
}

function setupSaveUnconfirmed(state) {
  return state.mode === "uncertain" || state.mode === "paused";
}

function renderSavedEventSetup(state) {
  const section = el("section", "saved-event-setup"),
    heading = el("h2"), status = el("p", "note");
  heading.tabIndex = -1;
  status.id = "saved-event-setup-status";
  status.role = "status";
  section.append(heading, el("div", "setup-fields"), status, el("div", "row setup-actions"));
  updateSavedEventSetup(section, state);
  return section;
}

function updateSavedEventSetup(section, state) {
  const heading = section.querySelector("h2"), fields = section.querySelector(".setup-fields"),
    status = section.querySelector("[role=status]"), actions = section.querySelector(".setup-actions");
  heading.textContent = state.mode === "review" ? "Review event details" : "Optional event details";
  fields.replaceChildren();
  actions.replaceChildren();
  if (state.appliedConfirmation?.expected_cost && state.view?.estimate)
    fields.append(el("p", "note", "Expected cost · " + setupMoney(state.view.estimate)));
  else if (state.savedCost)
    fields.append(el("p", "note", "Expected cost saved · " + setupMoney(state.savedCost)));
  if (state.originalView && state.mode === "edit")
    fields.append(el("p", "note", "These are suggestions from when the event was created. Reload details to see current participants and available options."));
  if (state.leave) {
    actions.append(btn("Stay here", () => { state.leave = null; refreshSavedEventSetup(state); }), btn("Leave details", () => {
      const go = state.leave;
      state.leave = null;
      go();
    }));
  } else if (state.mode === "edit") {
    savedEventForm(fields, actions, state);
  } else if (state.mode === "review") {
    const review = state.review, cost = review.confirmation.expected_cost;
    if (review.names?.length)
      fields.append(el("h3", "", "Add participants"), el("p", "", review.names.join(", ")));
    if (cost) fields.append(el("h3", "", "Expected total"), el("p", "", setupMoney(cost)));
    actions.append(btn("Edit", () => {
      state.mode = "edit";
      refreshSavedEventSetup(state);
    }), btn("Save details", () => saveSavedEventSetup(state), "primary"));
  } else if (state.mode === "uncertain") {
    actions.append(btn("Check save", () => checkSavedEventSetup(state)),
      btn("Close details", () => { state.mode = "paused"; refreshSavedEventSetup(state); }));
    if (state.canRetry)
      actions.append(btn("Retry save", () => saveSavedEventSetup(state), "primary"));
  } else if (state.mode === "paused") {
    actions.append(btn("Resume checking", () => { state.mode = "uncertain"; refreshSavedEventSetup(state); }));
  } else if (state.mode === "stale" || state.mode === "unavailable") {
    actions.append(btn("Reload details", () => loadSavedEventSetup(state)));
  } else if (state.mode === "skipped") {
    actions.append(btn("Add event details", () => loadSavedEventSetup(state)));
  } else if (state.mode === "done") {
    if (state.savedNames?.length)
      fields.append(el("h3", "", "Participants added"), el("p", "", state.savedNames.join(", ")));
    if (hasSetupOptions(state.view) && !state.pending)
      actions.append(btn("Add more details", () => loadSavedEventSetup(state)));
  }
  const messages = {
    loading: "Loading options…",
    stale: "The event details changed. Reload the options and review them again.",
    unavailable: "Optional details are unavailable. Your event is saved.",
    done: "Event details saved.",
  };
  const leave = setupSaveUnconfirmed(state)
    ? "The event is saved. The optional details save is unconfirmed. Reopen this event to check its save."
    : "The event is saved. These details are not saved yet. Reopen the event in this card to keep editing. Closing the card clears the draft.";
  const text = state.leave ? leave : (state.mode === "edit" ? setupEditStatus(state) : state.note) || messages[state.mode] || "";
  if (status.textContent !== text) status.textContent = text;
  actions.hidden = !actions.childElementCount;
  if (state.pending) for (const control of section.querySelectorAll("input,select,button")) control.disabled = true;
}

async function reviewSavedEventSetup(state) {
  if (!setupIsCurrent(state) || state.pending) return;
  const cost = validateSetupCost(state);
  if (state.invalid) {
    refreshSavedEventSetup(state, `[data-setup-field="${state.invalid}"]`);
    return;
  }
  state.memberStale = false;
  state.pending = true;
  state.note = "Reviewing details…";
  refreshSavedEventSetup(state);
  try {
    const request = { ...state.key, review: state.view.review, request_id: draftOperationID(), contact_ids: [...state.selected] };
    if (cost) request.expected_cost = cost;
    const review = await setupCall("review", request);
    if (review.member_stale) {
      showStaleSetupMember(state);
    } else {
      state.review = review;
      state.mode = review.stale ? "stale" : "review";
      if (!review.stale) {
        state.saveAttempted = false;
        state.view.title = review.title ?? state.view.title;
        state.view.local_start_date = review.local_start_date ?? state.view.local_start_date;
      }
      state.note = "";
    }
  } catch {
    state.canReload = true;
    state.note = "Could not review these details. Check your choices or reload the details.";
  } finally {
    state.pending = false;
    refreshSavedEventSetup(state);
  }
}

function showStaleSetupMember(state) {
  state.mode = "edit";
  state.canReload = true;
  state.memberStale = true;
  state.note = "A selected family member is no longer eligible. Reload details to refresh the list or change your selection.";
}

async function saveSavedEventSetup(state) {
  if (setupIsCurrent(state) && !state.pending) await finishSavedEventSetup(state, "save");
}

async function checkSavedEventSetup(state) {
  if (setupIsCurrent(state) && !state.pending) await finishSavedEventSetup(state, "result");
}

async function finishSavedEventSetup(state, operation) {
  const firstSave = operation === "save" && !state.saveAttempted;
  if (operation === "save") state.saveAttempted = true;
  state.pending = true;
  state.canRetry = false;
  state.note = operation === "save" ? "Saving event details…" : "Checking the save…";
  refreshSavedEventSetup(state);
  try {
    const result = await setupCall(operation, state.review.confirmation);
    if (result.applied) {
      state.savedNames = [...new Set([...(state.savedNames || []), ...(state.review.names || [])])];
      state.appliedConfirmation = state.review.confirmation;
      state.savedCost = state.review.confirmation.expected_cost || state.savedCost;
      state.selected.clear();
      state.amount = state.currency = "";
      state.currencyPinned = false;
      state.mode = "done";
      state.note = "";
      if (setupIsCurrent(state)) showContext({ event_id: state.key.event_id, status: "saved" });
    } else if (result.member_stale) {
      showStaleSetupMember(state);
      state.note = (operation === "result" ? "No details save is confirmed yet." : "The optional details were not applied on this attempt.") +
        " Your event is still saved. " + state.note;
    } else if (result.stale) {
      state.mode = "stale";
      state.note = "The event or eligible participants changed. Reload the full options before reviewing again. Your event is still saved.";
    } else if (result.expired && result.save_not_started && firstSave) {
      state.mode = "stale";
      state.note = "This review expired before the save started. Reload the details to review your draft again. Your event is still saved.";
    } else if (result.expired || operation === "result" && !result.can_retry) {
      state.mode = "uncertain";
      state.note = "The review expired before the details save could be confirmed. Your event is still saved. Check the save again for an update.";
    } else if (operation === "result") {
      state.canRetry = result.can_retry === true;
      state.note = "No details save is confirmed yet. You can retry these same reviewed details.";
    } else {
      throw Error("Unconfirmed save");
    }
  } catch {
    state.mode = "uncertain";
    state.note = "The details save is unconfirmed. Check the save before retrying. Your event is saved.";
  } finally {
    state.pending = false;
    refreshSavedEventSetup(state);
  }
  if (state.mode === "done") await loadSavedEventSetup(state, "done");
}
