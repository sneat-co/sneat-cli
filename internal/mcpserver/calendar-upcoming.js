const upcomingStep = 5;

function newUpcoming() {
  return { limit: upcomingStep, ranges: [], pending: null, deferredSelection: "" };
}

const coversDay = (range, day) => range.query.from <= day && day <= range.query.to;
const loadedRange = (day) => upcoming.ranges.findLast((range) => coversDay(range, day));
const sameDates = (a, b) => a.from === b.from && a.to === b.to;

function rememberRange(query, result) {
  if (!query.from || !query.to) return;
  const { space_id, from, to, time_zone, cursor } = query;
  const index = upcoming.ranges.findIndex((item) => sameDates(item.query, query));
  const earlier = upcoming.ranges[index];
  const events = new Map((cursor ? earlier?.events || [] : []).map((event) => [occurrenceKey(event), event]));
  for (const event of result.events) events.set(occurrenceKey(event), event);
  const range = {
    query: { space_id, from, to, time_zone },
    events: [...events.values()],
    unreadable: [...new Set([...(cursor ? earlier?.unreadable || [] : []), ...(result.unreadable || []).map((item) => item.event_id)])],
    cursor: result.next_cursor,
  };
  if (cursor && earlier) {
    // Paging extends the original snapshot. A newer date check still wins.
    upcoming.ranges[index] = range;
  } else {
    if (earlier) upcoming.ranges.splice(index, 1);
    upcoming.ranges.push(range);
  }
}

function firstDateGap(from, through) {
  let gap;
  for (let day = from; day <= through; day = shift(day, 1)) {
    if (loadedRange(day)) {
      if (gap) break;
    } else {
      if (!gap) gap = { from: day, to: day };
      gap.to = day;
    }
  }
  return gap;
}

function nextUnloadedDate() {
  let day = shift(focusDay, 1);
  let ranges = upcoming.ranges.filter((range) => coversDay(range, day));
  while (ranges.length) {
    day = shift(ranges.reduce((end, { query }) => query.to > end ? query.to : end, day), 1);
    ranges = upcoming.ranges.filter((range) => coversDay(range, day));
  }
  return day;
}

function upcomingCursor() {
  const end = nextUnloadedDate();
  return upcoming.ranges
    .filter(({ cursor, query }) => cursor && query.to > focusDay && query.from < end)
    .sort((a, b) => a.query.from.localeCompare(b.query.from))[0];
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
  const edge = nextUnloadedDate();
  for (const range of upcoming.ranges) {
    for (const event of range.events) {
      const day = dateOf(event.start);
      if (day > focusDay && day < edge && loadedRange(day) === range)
        rows.set(occurrenceKey(event), event);
    }
  }
  return [...rows.values()]
    .filter((event) => event.status !== "cancelled")
    .sort((a, b) => dateOf(a.start).localeCompare(dateOf(b.start)) ||
      Number(b.all_day || false) - Number(a.all_day || false) ||
      Date.parse(a.start) - Date.parse(b.start) || a.start.localeCompare(b.start));
}

function renderUpcoming() {
  const section = el("section", "upcoming"),
    rows = upcomingEvents(),
    cursor = upcomingCursor(),
    edge = nextUnloadedDate(),
    unreadable = new Set(upcoming.ranges.filter(({ query }) => query.to > focusDay && query.from < edge)
      .flatMap((range) => range.unreadable));
  section.append(el("h2", "", "Upcoming"));
  if (!rows.length) {
    const partial = upcoming.pending || cursor || unreadable.size;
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
  if (upcoming.pending)
    section.append(el("p", "hint", "Loading upcoming dates…"));
  if (cursor && !sameDates(cursor.query, args))
    section.append(el("p", "hint", "Partial upcoming results"));
  if (unreadable.size)
    section.append(el("p", "warn", unreadable.size + " upcoming events could not be placed on the calendar."));
  if (rows.length > upcoming.limit || (caps.serverTools && cursor)) {
    const more = btn("Show more", showMoreUpcoming, "show-upcoming", "Show more upcoming happenings");
    more.disabled ||= !!upcoming.pending;
    section.append(more);
  } else if (caps.serverTools) {
    const through = shift(edge, -1) > focusDay ? shift(edge, -1) : loadedRange(focusDay)?.query.to;
    if (through) section.append(el("p", "note", "Dates loaded through " + fmt(through, { weekday: "long", day: "numeric", month: "short" }) + "."));
    const next = btn(loadedRange(focusDay) ? "Show next dates" : "Load selected date", showMoreUpcoming, "show-upcoming");
    next.disabled ||= !!upcoming.pending;
    section.append(next);
  }
  return section;
}

async function showMoreUpcoming() {
  if (busy || upcoming.pending) return;
  const current = upcoming,
    count = upcomingEvents().length,
    oldLimit = current.limit,
    restore = root.contains(document.activeElement),
    cursor = upcomingCursor();
  current.limit = Math.min(count, oldLimit) + upcomingStep;
  if (count > oldLimit) {
    render();
  } else if (cursor && sameDates(cursor.query, args)) {
    await loadDay(focusDay, { more: true });
  } else {
    const from = loadedRange(focusDay) ? nextUnloadedDate() : focusDay;
    await loadUpcomingDates(cursor ? { ...cursor.query, cursor: cursor.cursor }
      : { space_id: args.space_id, ...firstDateGap(from, shift(from, 6)), time_zone: zone() }, false);
  }
  if (restore && upcoming === current && document.hasFocus())
    root.querySelector(".show-upcoming")?.focus({ preventScroll: true });
}

function fillSelection(day) {
  if (!caps.serverTools || busy) return;
  if (upcoming.pending) {
    upcoming.deferredSelection = day === upcoming.pending.selected ? "" : day;
    return;
  }
  upcoming.deferredSelection = "";
  const through = shift(day, 7);
  const last = upcomingEvents().filter((event) => dateOf(event.start) <= through).length < upcomingStep ? through : day;
  const gap = firstDateGap(day, last);
  if (gap) {
    loadUpcomingDates({
      space_id: args.space_id, ...gap, time_zone: zone(),
    }, true);
  }
}

function resumeAgendaSelection() {
  if (upcoming.deferredSelection === focusDay && page?.events && !picked && !draft && !editorActive)
    fillSelection(focusDay);
}

async function loadUpcomingDates(query, automatic) {
  const current = upcoming, original = args, selected = focusDay, attempt = { selected };
  const focused = root.contains(document.activeElement) ? document.activeElement.getAttribute("aria-label") : "";
  if (automatic) current.pending = attempt;
  else busy = true;
  message = "";
  render(true);
  try {
    const response = await ask("tools/call", {
      name: "events_list",
      arguments: query,
    });
    if (upcoming !== current || args !== original || !page || (automatic && current.pending !== attempt)) return;
    const next = response.structuredContent;
    if (!Array.isArray(next?.events)) throw Error("Missing calendar");
    rememberRange(query, next);
    if (next.access !== undefined && focusDay === selected && !draft && !editorActive && !picked)
      page.access = next.access;
  } catch {
    if ((!automatic || current.pending === attempt) &&
      upcoming === current && args === original && focusDay === selected && !draft && !editorActive && !picked)
      message = "Could not load upcoming dates. Try again.";
  } finally {
    const active = !automatic || current.pending === attempt;
    if (!automatic) busy = false;
    else if (active) current.pending = null;
    const sameView = upcoming === current && args === original;
    if (active && !busy && (!automatic || (sameView && !picked)) && page && !draft && !editorActive) {
      render(true, sameView && !automatic ? focused : "");
      if (automatic) resumeAgendaSelection();
    }
  }
}
