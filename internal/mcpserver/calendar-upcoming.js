const upcomingStep = 5;

function newUpcoming() {
  return { limit: upcomingStep, events: [], unreadable: [], query: null, cursor: "" };
}

function occurrenceKey(event) {
  return JSON.stringify([event.event_id, event.slot_id || "", event.start]);
}

function eventRow(event, day) {
  const cancelled = event.status === "cancelled",
    title = event.title || "Untitled event",
    tags = [cancelled ? "Cancelled" : "", event.repeats ? "Repeats" : ""].filter(Boolean),
    classes = ["item", event.repeats && "recurring", cancelled && "cancelled"].filter(Boolean),
    row = btn("", () => selectEvent(event), classes.join(" "), [title, when(event), ...tags].join(", ")),
    time = el("span", "item-time", event.all_day ? "All day" : dateOf(event.start) < day ? "Ongoing" : clock(event.start)),
    detail = el("span");
  if (!event.all_day)
    time.append(el("small", "", dateOf(event.end) > day ? short(event.end) + " " + clock(event.end) : clock(event.end)));
  detail.append(el("span", "item-title", title));
  if (tags.length)
    detail.append(el("small", "", tags.map((tag) => tag === "Repeats" ? "↻ Repeats" : tag).join(" · ")));
  row.append(time, detail, el("b", "", "›"));
  row.dataset.occurrence = occurrenceKey(event);
  return row;
}

function upcomingEvents() {
  const rows = new Map();
  for (const event of [...page.events, ...upcoming.events]) {
    if (dateOf(event.start) > focusDay)
      rows.set(occurrenceKey(event), event);
  }
  return [...rows.values()]
    .filter((event) => event.status !== "cancelled")
    .sort((a, b) => dateOf(a.start).localeCompare(dateOf(b.start)) ||
      Number(b.all_day || false) - Number(a.all_day || false) ||
      Date.parse(a.start) - Date.parse(b.start) || a.start.localeCompare(b.start));
}

function renderUpcoming() {
  const section = el("section", "upcoming"),
    rows = upcomingEvents();
  section.append(el("h2", "", "Upcoming"));
  if (!rows.length) {
    const partial = page.next_cursor || upcoming.cursor || page.unreadable?.length || upcoming.unreadable.length;
    section.append(el("p", "note", partial ? "No upcoming happenings shown yet." : "No upcoming happenings in these dates."));
  }
  let date, group;
  for (const row of rows.slice(0, upcoming.limit)) {
    const start = dateOf(row.start);
    if (start !== date) {
      date = start;
      group = el("div", "upcoming-group");
      group.append(el("h3", "", fmt(date, { weekday: "long", day: "numeric", month: "short" })));
      section.append(group);
    }
    group.append(eventRow(row, date));
  }
  if (upcoming.cursor)
    section.append(el("p", "hint", "Partial upcoming results"));
  if (upcoming.unreadable.length)
    section.append(el("p", "warn", upcoming.unreadable.length + " upcoming events could not be placed on the calendar."));
  if (rows.length > upcoming.limit || (caps.serverTools && (page.next_cursor || upcoming.cursor))) {
    section.append(btn("Show more", showMoreUpcoming, "show-upcoming", "Show more upcoming happenings"));
  } else if (caps.serverTools) {
    const through = upcoming.query?.to || args.to;
    if (through) section.append(el("p", "note", "Dates loaded through " + fmt(through, { weekday: "long", day: "numeric", month: "short" }) + "."));
    section.append(btn("Show next dates", showMoreUpcoming, "show-upcoming"));
  }
  return section;
}

async function showMoreUpcoming() {
  if (busy) return;
  const current = upcoming,
    count = upcomingEvents().length,
    oldLimit = current.limit,
    restore = root.contains(document.activeElement);
  current.limit = Math.min(count, oldLimit) + upcomingStep;
  if (count > oldLimit) {
    render();
  } else if (page.next_cursor) {
    await loadDay(focusDay, { more: true });
  } else {
    await loadUpcomingDates(current);
  }
  if (restore && upcoming === current && document.hasFocus())
    root.querySelector(".show-upcoming")?.focus({ preventScroll: true });
}

async function loadUpcomingDates(current) {
  const original = args,
    from = shift(current.query?.to || original.to, 1),
    query = current.cursor ? current.query : {
      space_id: original.space_id, from, to: shift(from, 6), time_zone: zone(),
    };
  busy = true;
  message = "";
  render();
  try {
    const response = await ask("tools/call", {
      name: "events_list",
      arguments: current.cursor ? { ...query, cursor: current.cursor } : query,
    });
    if (upcoming !== current || args !== original || !page) return;
    const next = response.structuredContent;
    if (!Array.isArray(next?.events)) throw Error("Missing calendar");
    current.query = query;
    current.cursor = next.next_cursor;
    current.events.push(...next.events);
    current.unreadable = [...new Set([...current.unreadable, ...(next.unreadable || []).map((item) => item.event_id)])];
    if (next.access !== undefined) page.access = next.access;
  } catch {
    if (upcoming === current && args === original)
      message = "Could not load upcoming dates. Try again.";
  } finally {
    busy = false;
    if (page && !draft && !editorActive) render();
  }
}
