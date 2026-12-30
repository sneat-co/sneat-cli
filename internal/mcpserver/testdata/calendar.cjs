// Run with Node and Playwright installed. Uses synthetic fixtures and a sandboxed frame.
const { chromium } = require("playwright");
const fs = require("node:fs"),
  path = require("node:path"),
  assert = require("node:assert/strict");
const html = fs.readFileSync(path.join(__dirname, "../calendar.html"), "utf8")
  .replace("/* calendarUpcoming */", fs.readFileSync(path.join(__dirname, "../calendar-upcoming.js"), "utf8"))
  .replace("/* calendarSavedEvent */", fs.readFileSync(path.join(__dirname, "../calendar-saved-event.js"), "utf8"))
  .replace("/* currencyCountries */", fs.readFileSync(path.join(__dirname, "../currency-countries.js"), "utf8"))
  .replace("/* calendarCompose */", fs.readFileSync(path.join(__dirname, "../calendar-compose.js"), "utf8"));
const input = {
  space_id: "sample",
  from: "2026-12-28",
  to: "2027-01-03",
  time_zone: "Europe/Dublin",
};
const sample = {
  title: "Swim practice",
  event_id: "event",
  start: "2026-12-30T09:00:00+00:00",
  end: "2026-12-30T10:00:00+00:00",
  repeats: true,
  link: "https://sneat.app/space/group/sample/happening/event",
};
const agenda = {
  access: "write",
  space_title: "Harbor Runners",
  time_zone: input.time_zone,
  events: [
    sample,
    {
      ...sample,
      event_id: "other",
      title: "Lunch at the pier",
      start: "2026-12-30T12:30:00+00:00",
      end: "2026-12-30T13:30:00+00:00",
      repeats: false,
    },
    {
      ...sample,
      title: "<i>Holiday</i>",
      start: "2027-01-01",
      end: "2027-01-01",
      all_day: true,
      repeats: false,
    },
  ],
  unreadable: [],
};
async function mount(browser, width, theme, capabilities = { updateModelContext: {}, serverTools: {} }, initial = agenda,
  { query = input, frozenTime, queuedPages = [] } = {}) {
  const page = await browser.newPage({ viewport: { width, height: 700 } });
  if (frozenTime) await page.clock.setFixedTime(new Date(frozenTime));
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.setContent(
    '<style>body{margin:0}iframe{display:block;border:0;width:100%;height:60px}</style><input aria-label="Chat message"><iframe sandbox="allow-scripts"></iframe>',
  );
  await page.evaluate(
    ({ html, input, initial, theme, capabilities, queuedPages }) => {
      const frame = document.querySelector("iframe");
      window.sent = [];
      window.agendaPages = queuedPages;
      window.send = (method, params) =>
        frame.contentWindow.postMessage(
          { jsonrpc: "2.0", method, params },
          "*",
        );
      window.show = (data, meta) =>
        send("ui/notifications/tool-result", { structuredContent: data, _meta: meta });
      window.reply = (id, fields) => frame.contentWindow.postMessage({ jsonrpc: "2.0", id, ...fields }, "*");
      addEventListener("message", ({ data: m }) => {
        sent.push(m);
        if (m.method === "ui/notifications/initialized") {
          send("ui/notifications/tool-input", { arguments: input });
          show(initial);
        }
        if (m.method === "ui/notifications/size-changed")
          frame.style.height = m.params.height + "px";
        if (!m.id) return;
        let result = {};
        if (m.method === "ui/initialize")
          result = {
            hostCapabilities: capabilities,
            hostContext: { theme },
          };
        if (m.method === "tools/call" && m.params.name === "event_create") return;
        if (m.method === "tools/call" && m.params.name.startsWith("saved_event_setup_")) return;
        if (m.method === "tools/call") {
          if (window.holdCalendar) return;
          const next = window.agendaPages?.shift();
          if (next?.isError) return reply(m.id, { result: next });
          result = {
            structuredContent: next || {
              time_zone: input.time_zone,
              access: initial.access,
              space_title: initial.space_title,
              events: [],
              unreadable: [],
            },
          };
        }
        reply(m.id, { result });
      });
      frame.srcdoc = html;
    },
    { html, input: query, initial, theme, capabilities, queuedPages },
  );
  const f = page.frameLocator("iframe"),
    click = (name) => f.getByRole("button", { name }).click({ timeout: 3000 }),
    shot = async (scene) => {
      await page.frames()[1].waitForFunction(
        () => Math.ceil(document.querySelector("main").getBoundingClientRect().height) === innerHeight,
      );
      if (process.env.PREVIEW_DIR)
        await page.locator("iframe").screenshot({
          path: path.join(process.env.PREVIEW_DIR, `${scene}-${width}-${theme}.png`),
        });
    };
  if (initial.events) await f.locator(".week-header").waitFor({ timeout: 4000 });
  else await f.getByText("Saved to Sneat").waitFor({ timeout: 4000 });
  return { page, f, click, shot, errors };
}

async function run(browser, width, theme) {
  const { page, f, click, shot, errors } = await mount(browser, width, theme);
  await shot("week");
  assert.deepEqual(await f.locator("main").evaluate((main) => {
    const header = main.querySelector("header"),
      label = header.querySelector(".label").getBoundingClientRect(),
      dates = header.querySelector("h1").getBoundingClientRect(),
      [prev, next, plan] = [...header.querySelectorAll("button")].map((e) => e.getBoundingClientRect()),
      last = main.lastElementChild.getBoundingClientRect();
    return {
      overflow: document.body.scrollWidth > innerWidth,
      theme: document.documentElement.style.colorScheme,
      compact: Math.abs(dates.top + dates.height / 2 - label.top - label.height / 2) < 1,
      arrowsTogether: prev.top === next.top && next.left - prev.right <= 8,
      planAtRight: plan.left >= next.right && Math.abs(plan.top + plan.height / 2 - next.top - next.height / 2) < 1,
      roomyTop: header.getBoundingClientRect().top === main.getBoundingClientRect().top && prev.top >= 12,
      roomyBottom: last.bottom === main.getBoundingClientRect().bottom &&
        last.bottom - Math.max(...[...main.lastElementChild.children].map((e) => e.getBoundingClientRect().bottom)) >= 12,
      phoneTarget: plan.width >= 44 && plan.height >= 44,
      iconOnly: getComputedStyle(header.querySelector(".plan-label")).display === "none",
    };
  }), {
    overflow: false, theme, compact: width === 768,
    arrowsTogether: true, planAtRight: true, roomyTop: true, roomyBottom: true,
    phoneTarget: width <= 420, iconOnly: width <= 420,
  });
  await f.getByRole("heading", { name: "28 Dec 2026 – 3 Jan 2027" }).waitFor();
  await f.getByRole("heading", { name: "Monday 28 Dec", exact: true }).waitFor();
  assert.equal(await f.locator("footer").count(), 0);
  await click(/Swim practice/);
  await f.getByText("Part of a repeating event").waitFor();
  await shot("detail");
  await click("Open in Sneat");
  await click("‹ Week");
  await f.getByRole("heading", { name: "Monday 28 Dec", exact: true }).waitFor();
  assert(await f.getByRole("button", { name: /Swim practice/ }).evaluate((e) => e === document.activeElement));
  await click(/Fri 1 Jan/);
  assert.equal(await f.locator(".item i").count(), 0);
  await f.getByText("<i>Holiday</i>").waitFor();
  await click("Plan event");
  assert.equal(await f.getByRole("button", { name: /back/i }).count(), 0);
  assert(await f.getByLabel("Event title").evaluate((e) => e === document.activeElement));
  await f.getByLabel("Event title").fill("Discard this");
  await shot("compose");
  const cancel = await f.getByRole("button", { name: "Cancel" }).boundingBox(),
    review = await f.getByRole("button", { name: "Review event" }).boundingBox();
  assert(cancel.y === review.y && cancel.x + cancel.width <= review.x);
  await click("Cancel");
  assert(await f.getByRole("button", { name: "Plan event" }).evaluate((e) => e === document.activeElement));
  assert.equal(await page.evaluate(() => sent.filter((m) => m.method === "ui/message").length), 0);
  await click("Plan event");
  await f.getByLabel("Event title").fill("Picnic <team>");
  await f.getByLabel("Date", { exact: true }).fill("2027-01-15");
  await f.getByLabel("Start").fill("23:30");
  await page.evaluate(({ input, agenda }) => {
    send("ui/notifications/tool-input", { arguments: { ...input, from: "2027-01-01" } });
    show(agenda);
  }, { input, agenda });
  assert.equal(await f.getByLabel("Event title").inputValue(), "Picnic <team>");
  assert(await f.getByLabel("Start").evaluate((e) => e === document.activeElement));
  await click("Review event");
  const heading = f.getByRole("heading", { name: "Picnic <team>" });
  await heading.waitFor();
  assert(await heading.evaluate((e) => e === document.activeElement));
  await f.getByText("Friday, 15 January 2027", { exact: true }).waitFor();
  await f.getByText("23:30 – Saturday, 16 January 2027, 00:30").waitFor();
  await f.getByText("Harbor Runners · Europe/Dublin").waitFor();
  await f.getByText("Nothing has been saved yet.").waitFor();
  await shot("review");
  const createCalls = () => page.evaluate(() => sent.filter((m) => m.params?.name === "event_create"));
  const countCreates = (count) => page.waitForFunction((count) =>
    sent.filter((m) => m.params?.name === "event_create").length === count, count);
  assert.equal((await createCalls()).length, 0);
  await click("Edit");
  assert.equal(await f.getByLabel("Event title").inputValue(), "Picnic <team>");
  assert.equal(await f.getByLabel("Date", { exact: true }).inputValue(), "2027-01-15");
  assert.equal(await f.getByLabel("Start").inputValue(), "23:30");
  await click("Review event");
  await click("Save event");
  await countCreates(1);
  const [rejected] = await createCalls();
  await page.evaluate((id) => reply(id, { result: {
    isError: true,
    _meta: { sneat_event_create_error: "invalid" },
    content: [{ type: "text", text: "Choose a time outside the clock change." }],
  } }), rejected.id);
  await f.getByText("Choose a time outside the clock change.").waitFor();
  await click("Edit");
  assert.equal(await f.getByLabel("Start").inputValue(), "23:30");
  await f.getByText("Choose a time outside the clock change.").waitFor();
  await click("Review event");
  await f.getByRole("button", { name: "Save event" }).evaluate((e) => { e.click(); e.click(); });
  await countCreates(2);
  const [, uncertain] = await createCalls();
  await page.evaluate((id) => reply(id, { error: { code: -32603, message: "Lost reply" } }), uncertain.id);
  await f.getByText(/hasn’t confirmed the save/).waitFor();
  await shot("retry");
  assert.equal(await f.getByRole("button", { name: "Edit" }).count(), 0);
  await click("Retry save");
  await countCreates(3);
  const [, , retry] = await createCalls();
  assert.deepEqual(retry.params.arguments, uncertain.params.arguments);
  assert.notEqual(retry.params.arguments.operation_id, rejected.params.arguments.operation_id);
  assert.deepEqual(retry.params.arguments, {
    operation_id: retry.params.arguments.operation_id, title: "Picnic <team>",
    space_id: "sample", time_zone: "Europe/Dublin", start: "2027-01-15T23:30", end: "2027-01-16T00:30",
  });
  assert.match(retry.params.arguments.operation_id, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  const saved = { ...retry.params.arguments, event_id: "created", link: sample.link };
  await page.evaluate(({ id, saved }) => reply(id, { result: { structuredContent: saved } }), { id: retry.id, saved });
  await f.getByText("Saved to Sneat").waitFor();
  assert(await heading.evaluate((e) => e === document.activeElement));
  await shot("saved");
  await page.evaluate(({ agenda, saved }) => {
    window.agendaPages = [
      { ...agenda, events: [], next_cursor: "saved-second-page" },
      { ...agenda, events: [saved] },
    ];
  }, { agenda, saved });
  await click("View week");
  await f.getByText(/confirmed the save.*Load more events/).waitFor();
  await f.getByText("Partial results", { exact: true }).waitFor();
  await f.getByRole("heading", { name: "Friday 15 Jan" }).waitFor();
  await click("Load more events");
  await f.getByRole("button", { name: /Picnic <team>/ }).waitFor();
  assert.equal(await f.getByText("Partial results", { exact: true }).count(), 0);
  const followingMonday = { ...saved, event_id: "following", title: "Next Monday swim",
    start: "2027-01-25T10:00", end: "2027-01-25T11:00" };
  await page.evaluate(({ agenda, followingMonday }) => {
    window.agendaPages = [{ ...agenda, events: [followingMonday] }];
  }, { agenda, followingMonday });
  await f.getByRole("button", { name: "Next week" }).press("Enter");
  await f.getByText("No events scheduled.").waitFor();
  await click(/Sun 24 Jan/);
  await f.locator(".upcoming").getByRole("button", { name: /Next Monday swim/ }).waitFor();
  await f.getByText("Dates loaded through Sunday 31 Jan.").waitFor();
  assert.equal(await f.getByText("0 scheduled").count(), 0);
  await shot("empty");
  assert(
    await f
      .locator("[aria-pressed=true]")
      .evaluate((e) => e === document.activeElement),
  );
  await page.evaluate(
    (sample) =>
      show({
        ...sample,
        time_zone: "Europe/Dublin",
        repeats_weekly_on: ["we", "fr"],
      }),
    sample,
  );
  await f.getByText("Every Wed, Fri").waitFor();
  await page.evaluate(() =>
    show({
      time_zone: "Europe/Dublin",
      events: [],
      unreadable: [],
      access: "read",
    }),
  );
  await f.getByText("Read only").waitFor({ timeout: 3000 });
  assert.equal(await f.getByRole("button", { name: /Plan event/ }).count(), 0);
  await shot("read-only");
  const calls = await page.evaluate(() => sent);
  assert(
    calls.some(
      (m) =>
        m.method === "ui/update-model-context" &&
        m.params.structuredContent.sneat_calendar_selection.event_id ===
          "event",
    ),
  );
  assert(
    calls.some(
      (m) => m.method === "ui/open-link" && m.params.url === sample.link,
    ),
  );
  assert(!calls.some((m) => m.method === "ui/message"));
  assert.deepEqual(
    calls
      .filter((m) => m.params?.name === "events_list")
      .map((m) => {
        const { from, to, cursor } = m.params.arguments;
        return [from, to, cursor];
      }),
    [
      ["2027-01-04", "2027-01-08", undefined],
      ["2027-01-11", "2027-01-22", undefined],
      ["2027-01-11", "2027-01-22", "saved-second-page"],
      ["2027-01-18", "2027-01-29", undefined],
      ["2027-01-30", "2027-01-31", undefined],
    ],
  );
  assert.deepEqual(errors, []);
  await page.close();
}

async function fallback(browser) {
  const { page, f, click, errors } = await mount(browser, 320, "light", { message: {} }, { ...agenda, access: undefined });
  await click("Plan event");
  await f.getByLabel("Event title").fill("Local draft");
  await click("Review event");
  assert.equal(await f.getByRole("button", { name: "Save event" }).count(), 0);
  await click("Send draft to chat");
  await f.getByText("Draft sent. Confirm in chat to save the event.").waitFor();
  await f.getByRole("heading", { name: "Local draft" }).waitFor();
  const calls = await page.evaluate(() => sent);
  assert(!calls.some((m) => m.method === "tools/call"));
  assert.equal(calls.filter((m) => m.method === "ui/message").length, 1);
  assert(!calls.find((m) => m.method === "ui/message").params.content[0].text.includes("operation_id"));
  await click("Back to calendar");
  assert.deepEqual(errors, []);
  await page.close();
}

async function expiry(browser) {
  const { page, f, click, errors } = await mount(browser, 390, "dark");
  await page.clock.install();
  await click("Plan event");
  await f.getByLabel("Event title").fill("Check this later");
  await f.getByLabel("Date", { exact: true }).fill("2027-01-15");
  await click("Review event");
  await click("Save event");
  await page.waitForFunction(() => sent.some((m) => m.params?.name === "event_create"));
  await page.evaluate(() => {
    const request = sent.find((m) => m.params?.name === "event_create");
    reply(request.id, { error: { code: -32603, message: "Lost reply" } });
  });
  await f.getByText(/hasn’t confirmed the save/).waitFor();
  await page.clock.fastForward(10 * 60 * 1000 + 100);
  await f.getByText(/safe retry window has ended/).waitFor();
  await f.getByRole("heading", { name: "Check this later" }).waitFor();
  await click("Back to calendar");
  await f.getByRole("heading", { name: "Friday 15 Jan" }).waitFor();
  assert.deepEqual(await page.evaluate(() => sent.filter((m) => m.params?.name === "events_list")
    .map(({ params }) => [params.arguments.from, params.arguments.to])), [["2027-01-15", "2027-01-15"]]);
  assert.equal(await page.evaluate(() => sent.filter((m) => m.params?.name === "event_create").length), 1);
  assert.deepEqual(errors, []);
  await page.close();
}

async function uncertainSave(browser) {
  const { page, f, click, errors } = await mount(browser, 390, "light");
  const writes = () => page.evaluate(() => sent.filter((m) => m.params?.name === "event_create"));
  await click("Plan event");
  await f.getByLabel("Event title").fill("Confirmed earlier");
  await click("Review event");
  await click("Save event");
  await page.waitForFunction(() => sent.some((m) => m.params?.name === "event_create"));
  const [earlier] = await writes();
  await page.evaluate((earlier) => reply(earlier.id, { result: {
    structuredContent: { ...earlier.params.arguments, event_id: "confirmed-first" },
  } }), earlier);
  await f.getByText("Saved to Sneat").waitFor();
  await click("Plan another event");
  const title = f.getByLabel("Event title");
  await title.fill("Keep this draft");
  await f.getByLabel("Date", { exact: true }).fill("2027-01-15");
  await page.evaluate(({ input, agenda }) => {
    send("ui/notifications/tool-input", { arguments: { ...input, space_id: "other-space" } });
    show({ ...agenda, space_title: "Other Space", access: "read" });
  }, { input, agenda });
  assert.equal(await title.inputValue(), "Keep this draft");
  await title.press("Enter");
  await f.getByRole("heading", { name: "Keep this draft" }).waitFor();
  await f.getByText("Harbor Runners · Europe/Dublin").waitFor();
  await click("Save event");
  await page.waitForFunction(() => sent.filter((m) => m.params?.name === "event_create").length === 2);
  const [, first] = await writes();
  await page.evaluate(({ first, input, agenda }) => {
    reply(first.id, { error: { code: -32603, message: "Lost reply" } });
    send("ui/notifications/tool-input", { arguments: input });
    show({ ...agenda, access: "read" });
    window.holdCalendar = true;
    window.agendaPages = [{ ...agenda, access: "read", events: [] }];
  }, { first, input, agenda });
  await f.getByText(/no longer allows event creation/).waitFor();
  assert(await f.getByRole("button", { name: "Retry save" }).isDisabled());
  await click("Back to calendar");
  await page.waitForFunction(() => sent.some((m) => m.params?.name === "events_list"));
  const chat = page.getByRole("textbox", { name: "Chat message" });
  await chat.focus();
  await page.evaluate(() => {
    window.holdCalendar = false;
    const read = sent.find((m) => m.params?.name === "events_list");
    reply(read.id, { result: { isError: true } });
  });
  await f.getByText(/Could not refresh the event’s date/).waitFor();
  assert(await chat.evaluate((e) => e === document.activeElement));
  assert(await f.getByRole("button", { name: "Resume event draft" }).isVisible());
  assert.equal(await f.getByText(/confirmed the save/).count(), 0);
  assert.equal(await f.getByRole("heading", { name: "Confirmed earlier" }).count(), 0);
  await click("Retry calendar check");
  await f.getByRole("heading", { name: "Friday 15 Jan" }).waitFor();
  assert.equal(await f.getByText(/confirmed the save/).count(), 0);
  assert.equal((await writes()).length, 2);
  await click("Resume event draft");
  assert(await f.getByRole("button", { name: "Retry save" }).isDisabled());
  await page.evaluate((agenda) => show({ ...agenda, access: "write" }), agenda);
  await click("Retry save");
  await page.waitForFunction(() => sent.filter((m) => m.params?.name === "event_create").length === 3);
  const [, , retry] = await writes();
  assert.deepEqual(retry.params.arguments, first.params.arguments);
  await page.evaluate((retry) => reply(retry.id, { error: { code: -32603, message: "Lost reply again" } }), retry);
  await f.getByText("This event may already be saved. Discarding the draft keeps any saved event in the calendar.").waitFor();
  await page.evaluate((agenda) => { window.agendaPages = [{ ...agenda, events: [] }]; }, agenda);
  await click("Discard draft");
  await f.getByRole("heading", { name: "Friday 15 Jan" }).waitFor();
  await f.getByRole("button", { name: "Plan event" }).waitFor();
  assert.equal((await writes()).length, 3);
  assert.deepEqual(errors, []);
  await page.close();
}

async function uncertainAfterTextSave(browser) {
  const earlier = { ...sample, access: "write", space_title: agenda.space_title, time_zone: input.time_zone };
  const { page, f, click, errors } = await mount(browser, 390, "light", { serverTools: {} }, earlier, {
    query: { space_id: input.space_id, time_zone: input.time_zone },
    queuedPages: [{ isError: true }, { ...agenda, events: [] }],
  });
  await click("Plan another event");
  await f.getByLabel("Event title").fill("Draft after a chat save");
  await f.getByLabel("Date", { exact: true }).fill("2027-01-15");
  await click("Review event");
  await click("Save event");
  await page.waitForFunction(() => sent.some((m) => m.params?.name === "event_create"));
  await page.evaluate(() => {
    window.holdCalendar = true;
    const request = sent.find((m) => m.params?.name === "event_create");
    reply(request.id, { error: { code: -32603, message: "Lost reply" } });
  });
  await f.getByText(/hasn’t confirmed the save/).waitFor();
  await click("Back to calendar");
  const recoveryHeading = f.getByRole("heading", { name: "Check the calendar" });
  await recoveryHeading.waitFor();
  assert(await recoveryHeading.evaluate((e) => e === document.activeElement));
  await page.waitForFunction(() => sent.some((m) => m.params?.name === "events_list"));
  await page.evaluate(() => {
    window.holdCalendar = false;
    const read = sent.find((m) => m.params?.name === "events_list");
    reply(read.id, { result: { isError: true } });
  });
  await f.getByText(/Could not refresh the event’s date/).waitFor();
  assert.equal(await f.getByText("Saved to Sneat").count(), 0);
  const retryCheck = f.getByRole("button", { name: "Retry calendar check" });
  assert(await retryCheck.evaluate((e) => !e.disabled && e === document.activeElement));
  await click("Resume event draft");
  await f.getByRole("heading", { name: "Draft after a chat save" }).waitFor();
  await click("Back to calendar");
  await f.getByText(/Could not refresh the event’s date/).waitFor();
  await click("Retry calendar check");
  await f.getByRole("heading", { name: "Friday 15 Jan", exact: true }).waitFor();
  assert(await f.locator("[aria-pressed=true]").evaluate((e) => e === document.activeElement));
  assert(await f.getByRole("button", { name: "Resume event draft" }).isEnabled());
  assert.equal(await f.getByText(/confirmed the save/).count(), 0);
  const calls = await page.evaluate(() => sent.filter((m) => m.method === "tools/call").map((m) => m.params.name));
  assert.deepEqual(calls, ["event_create", "events_list", "events_list", "events_list"]);
  assert.deepEqual(errors, []);
  await page.close();
}

async function selectedDuringUpcomingRead(browser, openDetail = false) {
  const sunday = { ...sample, event_id: "sunday", title: "Sunday rehearsal", start: "2027-01-03T10:00", end: "2027-01-03T11:00" };
  const { page, f, click, errors } = await mount(browser, 390, "light", { serverTools: {} },
    { ...agenda, events: openDetail ? [sunday] : [] },
    { query: { ...input, from: input.to } });
  await page.evaluate(() => { window.holdCalendar = true; });
  await click(/Sun 3 Jan/);
  await page.waitForFunction(() => sent.some((m) => m.params?.name === "events_list"));
  await click(/Sat 2 Jan/);
  assert.equal(await page.evaluate(() => sent.filter((m) => m.params?.name === "events_list").length), 1);
  const nextWeek = f.getByRole("button", { name: "Next week" });
  if (openDetail) await click(/Sunday rehearsal/);
  else await nextWeek.focus();
  await page.evaluate((agenda) => {
    window.holdCalendar = false;
    const next = { ...agenda, events: [] };
    window.agendaPages = [{ ...next, events: [{
      event_id: "saturday", title: "Saturday club", start: "2027-01-02T10:00", end: "2027-01-02T11:00",
    }] }];
    const read = sent.find((m) => m.params?.name === "events_list");
    reply(read.id, { result: { isError: true } });
  }, agenda);
  if (openDetail) {
    await page.frames()[1].waitForFunction(() => !upcoming.pending);
    assert.equal(await page.evaluate(() => sent.filter((m) => m.params?.name === "events_list").length), 1);
    await click("‹ Week");
  }
  await f.locator(".day-agenda").getByRole("button", { name: /Saturday club/ }).waitFor();
  if (!openDetail) assert(await nextWeek.evaluate((e) => e === document.activeElement));
  const ranges = await page.evaluate(() => sent.filter((m) => m.params?.name === "events_list")
    .map(({ params }) => [params.arguments.from, params.arguments.to]));
  assert.deepEqual(ranges, [["2027-01-04", "2027-01-10"], ["2027-01-02", "2027-01-02"]]);
  assert.deepEqual(errors, []);
  await page.close();
}

async function olderPageKeepsDateCheck(browser) {
  const { page, f, click, errors } = await mount(browser, 390, "light", { serverTools: {} },
    { ...agenda, next_cursor: "old-week-page" });
  const found = { ...sample, event_id: "found-on-refresh", title: "Found on the date check",
    start: "2027-01-01T10:00", end: "2027-01-01T11:00" };
  await click("Plan event");
  await f.getByLabel("Event title").fill(found.title);
  await f.getByLabel("Date", { exact: true }).fill("2027-01-01");
  await click("Review event");
  await click("Save event");
  await page.waitForFunction(() => sent.some((m) => m.params?.name === "event_create"));
  await page.evaluate(({ agenda, found }) => {
    window.agendaPages = [{ ...agenda, events: [found] }, { ...agenda, events: [] }];
    const request = sent.find((m) => m.params?.name === "event_create");
    reply(request.id, { error: { code: -32603, message: "Lost reply" } });
  }, { agenda, found });
  await f.getByText(/hasn’t confirmed the save/).waitFor();
  await click("Back to calendar");
  await f.locator(".day-agenda").getByRole("button", { name: /Found on the date check/ }).waitFor();
  await click("Show more upcoming happenings");
  await page.waitForFunction(() => sent.some((m) => m.params?.arguments?.cursor === "old-week-page"));
  await f.getByRole("button", { name: "Show next dates" }).waitFor();
  assert.equal(await f.locator(".day-agenda").getByRole("button", { name: /Found on the date check/ }).count(), 1);
  assert.deepEqual(errors, []);
  await page.close();
}

async function saveInvalidatesCachedDates(browser) {
  const stale = { ...sample, title: "Stale next week", start: "2027-01-05T10:00", end: "2027-01-05T11:00" };
  const { page, f, click, errors } = await mount(browser, 390, "light", { serverTools: {} },
    { ...agenda, events: [] }, { query: { ...input, from: input.to },
      queuedPages: [{ ...agenda, events: [stale] }] });
  await click(/Sun 3 Jan/);
  await f.getByRole("button", { name: /Stale next week/ }).waitFor();
  await click("Plan event");
  await f.getByLabel("Event title").fill("Confirmed Sunday event");
  await click("Review event");
  await click("Save event");
  await page.waitForFunction(() => sent.some((m) => m.params?.name === "event_create"));
  await page.evaluate((agenda) => {
    const request = sent.find((m) => m.params?.name === "event_create");
    const event = { ...request.params.arguments, event_id: "confirmed-sunday" };
    const tuesday = { event_id: "fresh", title: "Fresh Tuesday event", start: "2027-01-05T15:00", end: "2027-01-05T16:00" };
    window.agendaPages = [{ ...agenda, events: [event, tuesday] }];
    reply(request.id, { result: { structuredContent: event } });
  }, agenda);
  await f.getByText("Saved to Sneat").waitFor();
  await click("View week");
  await f.locator(".day-agenda").getByRole("button", { name: /Confirmed Sunday event/ }).waitFor();
  assert.equal(await f.getByRole("button", { name: /Stale next week/ }).count(), 0);
  await f.getByRole("button", { name: /Fresh Tuesday event/ }).waitFor();
  const ranges = await page.evaluate(() => sent.filter((m) => m.params?.name === "events_list")
    .map(({ params }) => [params.arguments.from, params.arguments.to, params.arguments.cursor]));
  assert.deepEqual(ranges, [
    ["2027-01-04", "2027-01-10", undefined],
    ["2026-12-28", "2027-01-10", undefined],
  ]);
  assert.deepEqual(errors, []);
  await page.close();
}

async function manualReadResolvesAfterNavigation(browser) {
  const { page, f, click, errors } = await mount(browser, 390, "light", { serverTools: {} },
    { ...agenda, events: [] }, { query: { ...input, from: input.to } });
  await page.evaluate(() => { window.holdCalendar = true; });
  await click("Show next dates");
  await page.waitForFunction(() => sent.some((m) => m.params?.name === "events_list"));
  await page.evaluate(({ input, agenda }) => {
    send("ui/notifications/tool-input", { arguments: { ...input, space_id: "another" } });
    show({ ...agenda, events: [] });
  }, { input, agenda });
  await f.getByRole("heading", { name: "Monday 28 Dec" }).waitFor();
  assert(await f.getByRole("button", { name: "Plan event" }).isDisabled());
  await page.evaluate((agenda) => {
    const request = sent.find((m) => m.params?.name === "events_list");
    reply(request.id, { result: { structuredContent: agenda } });
  }, agenda);
  await f.getByRole("button", { name: "Plan event" }).and(f.locator(":enabled")).waitFor();
  assert.equal(await f.getByRole("button", { name: /Swim practice/ }).count(), 0);
  assert.deepEqual(errors, []);
  await page.close();
}

async function fillUpcoming(browser) {
  const tuesday = { ...sample, event_id: "tuesday", title: "Tuesday club",
    start: "2027-01-05T10:00", end: "2027-01-05T11:00" };
  const withTuesday = { ...agenda, events: [tuesday] };
  const frozenTime = "2027-01-03T12:00:00Z";
  const calls = (page) => page.evaluate(() => sent.filter((m) => m.params?.name === "events_list"));
  const initial = await mount(browser, 390, "light", { serverTools: {} }, agenda,
    { frozenTime, queuedPages: [withTuesday] });
  await initial.f.getByRole("heading", { name: "Sunday 3 Jan" }).waitFor();
  await initial.f.getByRole("button", { name: /Tuesday club/ }).waitFor();
  assert.deepEqual((await calls(initial.page)).map(({ params }) => [params.arguments.from, params.arguments.to]),
    [["2027-01-04", "2027-01-10"]]);
  await initial.click(/Sat 2 Jan/);
  await initial.f.getByRole("button", { name: /Tuesday club/ }).waitFor();
  assert.equal((await calls(initial.page)).length, 1);
  assert.deepEqual(initial.errors, []);
  await initial.page.close();

  const enough = await mount(browser, 390, "light", { serverTools: {} },
    { ...agenda, events: Array.from({ length: 5 }, (_, i) => ({ ...tuesday, event_id: "club-" + i })) },
    { frozenTime, query: { ...input, from: input.to, to: "2027-01-05" } });
  await enough.click(/Sun 3 Jan/);
  assert.equal(await enough.f.locator(".upcoming .item").count(), 5);
  assert.deepEqual(await calls(enough.page), []);
  assert.deepEqual(enough.errors, []);
  await enough.page.close();

  const narrow = await mount(browser, 390, "light", { serverTools: {} }, { ...agenda, events: [] },
    { frozenTime, query: { ...input, from: input.to } });
  await narrow.f.getByRole("button", { name: "Show next dates" }).waitFor();
  assert.deepEqual(await calls(narrow.page), []);
  await narrow.page.evaluate(() => { window.holdCalendar = true; });
  await narrow.click(/Sun 3 Jan/);
  await narrow.page.waitForFunction(() => sent.some((m) => m.params?.name === "events_list"));
  await narrow.click("Plan event");
  await narrow.f.getByLabel("Event title").fill("Keep typing while loading");
  const [pending] = await calls(narrow.page);
  await narrow.page.evaluate(({ pending, withTuesday }) => {
    reply(pending.id, { result: { structuredContent: withTuesday } });
  }, { pending, withTuesday });
  assert.equal(await narrow.f.getByLabel("Event title").inputValue(), "Keep typing while loading");
  await narrow.click("Cancel");
  await narrow.f.getByRole("button", { name: /Tuesday club/ }).waitFor();
  assert.equal((await calls(narrow.page)).length, 1);
  assert.deepEqual(narrow.errors, []);
  await narrow.page.close();

  const cached = await mount(browser, 390, "light", { serverTools: {} }, withTuesday,
    { query: { ...input, from: "2027-01-01", to: "2027-01-08" }, queuedPages: [{ ...agenda, events: [] }] });
  await cached.click(/Thu 31 Dec/);
  await cached.f.getByRole("button", { name: /Tuesday club/ }).waitFor();
  await cached.click(/Fri 1 Jan/);
  await cached.f.getByRole("button", { name: /Tuesday club/ }).waitFor();
  assert.deepEqual((await calls(cached.page)).map(({ params }) => [params.arguments.from, params.arguments.to]),
    [["2026-12-31", "2026-12-31"]]);
  await cached.page.evaluate(() => { window.holdCalendar = true; });
  await cached.click(/Sun 3 Jan/);
  await cached.page.waitForFunction(() => sent.filter((m) => m.params?.name === "events_list").length === 2);
  await cached.click(/Fri 1 Jan/);
  const [, stale] = await calls(cached.page);
  await cached.page.evaluate(({ input, agenda, stale, withTuesday }) => {
    send("ui/notifications/tool-input", { arguments: { ...input, space_id: "another" } });
    show({ ...agenda, space_title: "Another Space", events: [] });
    reply(stale.id, { result: { structuredContent: withTuesday } });
  }, { input, agenda, stale, withTuesday });
  await cached.f.getByRole("heading", { name: "Monday 28 Dec" }).waitFor();
  assert.equal(await cached.f.getByRole("button", { name: /Tuesday club/ }).count(), 0);
  assert.equal((await calls(cached.page)).length, 2);
  assert.deepEqual(cached.errors, []);
  await cached.page.close();
}

async function upcoming(browser, width) {
  const event = (id, title, start, end, extra = {}) => ({
    ...sample, event_id: id, title, start, end, repeats: false, ...extra,
  });
  const firstSlot = event("visit", "Library visit", "2027-01-02T09:00:00+00:00", "2027-01-02T10:00:00+00:00", { slot_id: "moved", repeats: true }),
    secondSlot = { ...firstSlot, start: "2027-01-02T10:00:00+00:00", end: "2027-01-02T11:00:00+00:00" },
    overnight = event("overnight", "Overnight watch", "2026-12-29T23:30:00+00:00", "2026-12-30T01:00:00+00:00"),
    cancelled = event("cancelled", "Market", "2026-12-30T18:00:00+00:00", "2026-12-30T19:00:00+00:00", { status: "cancelled" }),
    extra = event("future", "Garden visit", "2027-01-04T10:00:00+00:00", "2027-01-04T11:00:00+00:00");
  const { page, f, click, shot, errors } = await mount(browser, width, "light", { serverTools: {} }, {
    ...agenda, events: [firstSlot, cancelled, ...agenda.events, overnight, secondSlot, firstSlot], next_cursor: "this-week",
  });
  const titles = () => f.locator(".upcoming .item-title").allTextContents();
  await f.getByText("No events shown for this day yet.").waitFor();
  assert.deepEqual(await titles(), ["Overnight watch", "Swim practice", "Lunch at the pier", "<i>Holiday</i>", "Library visit"]);
  await shot("upcoming");
  await click(/Overnight watch/);
  await click("‹ Week");
  assert(await f.getByRole("button", { name: /Overnight watch/ }).evaluate((e) => e === document.activeElement));
  const more = "Show more upcoming happenings";
  await click(more);
  assert.deepEqual((await titles()).slice(-2), ["Library visit", "Library visit"]);
  const listCalls = () => page.evaluate(() => sent.filter((m) => m.params?.name === "events_list").map((m) => m.params.arguments));
  assert.deepEqual(await listCalls(), []);
  await page.evaluate(({ agenda, firstSlot, extra }) => {
    window.agendaPages = [
      { ...agenda, events: [firstSlot] },
      { isError: true },
      { ...agenda, events: [extra], next_cursor: "next-week" },
      { ...agenda, events: [{ ...extra, event_id: "other future", title: "Morning hike" }] },
    ];
  }, { agenda, firstSlot, extra });
  await click(more);
  await f.getByRole("button", { name: "Show next dates" }).waitFor();
  assert.equal((await titles()).length, 6);
  await click("Show next dates");
  await f.getByText(/Could not load upcoming dates/).waitFor();
  await click("Show next dates");
  await f.getByText("Partial upcoming results").waitFor();
  await f.getByRole("button", { name: /Garden visit/ }).waitFor();
  await click(more);
  await f.getByRole("button", { name: /Morning hike/ }).waitFor();
  assert.equal(await f.getByText("Partial upcoming results").count(), 0);
  assert.deepEqual((await listCalls()).map(({ from, to, cursor }) => [from, to, cursor]), [
    ["2026-12-28", "2027-01-03", "this-week"],
    ["2027-01-04", "2027-01-10", undefined],
    ["2027-01-04", "2027-01-10", undefined],
    ["2027-01-04", "2027-01-10", "next-week"],
  ]);
  await click(/Wed 30 Dec/);
  await f.getByRole("heading", { name: "Wednesday 30 Dec", exact: true }).waitFor();
  const overnightTime = f.locator(".day-agenda").getByRole("button", { name: /Overnight watch/ }).locator(".item-time");
  await overnightTime.waitFor();
  assert(await overnightTime.evaluate((e) => {
    const text = e.firstChild, label = document.createRange();
    label.selectNode(text);
    return text.textContent === "Ongoing" && label.getClientRects().length === 1;
  }));
  assert(await f.locator(".day-agenda .cancelled .item-title").evaluate((e) => getComputedStyle(e).textDecorationLine === "line-through"));
  assert(!(await titles()).includes("Overnight watch"));
  assert(!(await titles()).includes("Market"));
  await shot("selected-and-upcoming");
  assert.deepEqual(errors, []);
  await page.close();
}

async function savedSetup(browser, width, fromWidget) {
  const { page, f, click, shot, errors } = await mount(browser, width, width === 768 ? "dark" : "light");
  const event = { event_id: "saved", title: "Swimming lesson", start: "2027-01-03T10:00", end: "2027-01-03T11:00", time_zone: input.time_zone, access: "write" },
    view = {
      title: event.title, local_start_date: "2027-01-03", can_add_expected_cost: true,
      participants: [{ contact_id: "one", display_name: "Casey Lane" }, { contact_id: "two", display_name: "Robin Lee", already_participating: true }],
      review: { version: 3, price_revision: 0, state_fingerprint: "synthetic-state", expires_at: new Date(Date.now() + 600000).toISOString() },
    },
    meta = { sneat_saved_event: { create_token: "synthetic-grant-bound-token", space_id: "sample", view: fromWidget ? undefined : view } };
  let openCount = 0;
  const call = async (name, count = 1) => {
    await page.waitForFunction(({ name, count }) => sent.filter((m) => m.params?.name === name).length >= count, { name, count });
    return page.evaluate(({ name, count }) => sent.filter((m) => m.params?.name === name)[count - 1], { name, count });
  };
  const privateReply = (id, value) => page.evaluate(({ id, value }) => reply(id, { result: { _meta: { sneat_saved_event: value } } }), { id, value });
  if (fromWidget) {
    await click("Plan event");
    await f.getByLabel("Event title").fill(event.title);
    await f.getByLabel("Date", { exact: true }).fill("2027-01-03");
    await click("Review event");
    await click("Save event");
    const request = await call("event_create");
    await page.evaluate(({ id, event, meta }) => reply(id, { result: { structuredContent: event, _meta: meta } }), { id: request.id, event, meta });
  } else {
    await page.evaluate(({ event, meta }) => {
      send("ui/notifications/tool-input", { arguments: {} });
      show(event, meta);
    }, { event, meta });
  }
  await f.getByText("Saved to Sneat").waitFor();
  if (fromWidget) {
    const first = await call("saved_event_setup_open", ++openCount);
    assert.deepEqual(first.params.arguments, { event_id: "saved", space_id: "sample", create_token: "synthetic-grant-bound-token" });
    await privateReply(first.id, view);
  }
  await f.getByRole("checkbox", { name: "Casey Lane" }).waitFor();
  assert(await f.getByRole("checkbox", { name: /Robin Lee.*Already participating/ }).isDisabled());
  assert.equal(await page.evaluate(() => sent.filter((m) => m.params?.name === "saved_event_setup_open").length), openCount);
  if (!fromWidget) await f.getByText(/suggestions from when the event was created/i).waitFor();
  await shot("setup-options");
  await click("Skip");
  await f.getByText("Saved to Sneat").waitFor();
  await click("Add event details");
  const renamed = { ...view, title: "Swimming lesson with Coach" };
  await privateReply((await call("saved_event_setup_open", ++openCount)).id, renamed);
  await f.getByRole("heading", { name: renamed.title, exact: true }).waitFor();
  await f.getByRole("checkbox", { name: "Casey Lane" }).check();
  await f.getByLabel("Total amount").fill("19,95");
  await click("Review details");
  await f.getByText(/choose its currency/i).waitFor();
  const currency = f.getByLabel("Currency", { exact: true });
  assert(await currency.evaluate((e) => e === document.activeElement && e.getAttribute("aria-invalid") === "true" && e.getAttribute("aria-describedby") === "saved-event-setup-status"));
  await page.evaluate(({ agenda, event }) => { window.agendaPages = [{ ...agenda, events: [event] }]; }, { agenda, event });
  await click("View week");
  await f.getByText(/These details are not saved yet/i).waitFor();
  await click("Leave details");
  await click(/Swimming lesson/);
  assert(await f.getByRole("checkbox", { name: "Casey Lane" }).isChecked());
  assert.equal(await f.getByLabel("Total amount").inputValue(), "19,95");
  await f.getByLabel("Currency", { exact: true }).selectOption("EUR");
  await f.getByRole("button", { name: "Review details" }).press("Enter");
  const unavailable = await call("saved_event_setup_review");
  const focusHeading = () => f.locator(".saved-event-setup h2").evaluate((e) => e === document.activeElement);
  assert(await focusHeading());
  await privateReply(unavailable.id, { member_stale: true });
  await f.getByText(/selected family member is no longer eligible/i).waitFor();
  assert.equal(await f.getByLabel("Total amount").inputValue(), "19,95");
  await f.getByRole("button", { name: "Reload details" }).waitFor();
  await f.getByRole("button", { name: "Review details" }).press("Enter");
  const review = await call("saved_event_setup_review", 2);
  assert.deepEqual(review.params.arguments.contact_ids, ["one"]);
  assert.deepEqual(review.params.arguments.expected_cost, { amount_minor: 1995, currency: "EUR" });
  const signed = { ...review.params.arguments, proof: "synthetic-proof" };
  await privateReply(review.id, { confirmation: signed, names: ["Casey Lane"], title: renamed.title, local_start_date: renamed.local_start_date });
  await f.getByText("EUR 19.95", { exact: true }).waitFor();
  await f.getByRole("heading", { name: renamed.title, exact: true }).waitFor();
  assert.match(await f.locator(".event-when").innerText(), /^3 January 2027/);
  assert(await focusHeading());
  await shot("setup-review");
  assert.equal(await page.evaluate(() => sent.some((m) => m.params?.name === "saved_event_setup_save")), false);
  await f.locator("body").evaluate(() => { Date.now = () => Number.MAX_SAFE_INTEGER; });
  await f.getByRole("button", { name: "Save details" }).press("Enter");
  let saveCount = 1,
    save = await call("saved_event_setup_save", saveCount);
  assert(await f.getByRole("button", { name: "‹ Week" }).isDisabled());
  assert(await focusHeading());
  if (fromWidget) {
    await privateReply(save.id, { member_stale: true });
    await f.getByText(/selected family member is no longer eligible/i).waitFor();
    assert.equal(await f.getByRole("button", { name: "Check save" }).count(), 0);
    assert.equal(await f.getByLabel("Total amount").inputValue(), "19,95");
    await f.getByRole("checkbox", { name: "Casey Lane" }).uncheck();
    assert.equal(await f.getByText(/selected family member is no longer eligible/i).count(), 0);
    await click("Review details");
    const costOnly = await call("saved_event_setup_review", 3);
    assert.deepEqual(costOnly.params.arguments.contact_ids, []);
    await privateReply(costOnly.id, { confirmation: { ...costOnly.params.arguments, proof: "cost-only-proof" }, title: renamed.title, local_start_date: renamed.local_start_date });
    await click("Save details");
    save = await call("saved_event_setup_save", ++saveCount);
  }
  await page.evaluate((id) => reply(id, { error: { code: -32603, message: "Lost reply" } }), save.id);
  await f.getByText(/save is unconfirmed/).waitFor();
  assert(await focusHeading());
  await f.getByText("Saved to Sneat").waitFor();
  assert.equal(await f.getByRole("button", { name: "Retry save" }).count(), 0);
  assert.equal(await f.getByRole("button", { name: "Reload details" }).count(), 0);
  await page.evaluate((event) => show(event, { sneat_saved_event: { space_id: "sample", warning: "Setup unavailable on replay" } }), event);
  await click("‹ Week");
  await f.getByText(/The optional details save is unconfirmed/i).waitFor();
  await click("Stay here");
  await f.getByRole("button", { name: "Check save" }).waitFor();
  await click("‹ Week");
  await f.getByText(/The optional details save is unconfirmed/i).waitFor();
  await click("Leave details");
  await click(/Swimming lesson/);
  await f.getByText(/save is unconfirmed/).waitFor();
  await click("Close details");
  await f.getByText(/save is unconfirmed/).waitFor();
  await click("Resume checking");
  await click("Check save");
  const check = await call("saved_event_setup_result");
  assert.deepEqual(check.params.arguments, save.params.arguments);
  if (fromWidget) {
    const updated = { ...renamed, review: { ...renamed.review, state_fingerprint: "updated-after-receipt-miss" } };
    await privateReply(check.id, { stale: true, view: { ...updated, participants: [] } });
    await f.getByText(/eligible participants changed/i).waitFor();
    assert.equal(await f.getByRole("button", { name: "Retry save" }).count(), 0);
    assert.equal(await f.getByRole("button", { name: "Review details" }).count(), 0);
    assert.equal(await page.evaluate(() => sent.filter((m) => m.params?.name === "saved_event_setup_open").length), openCount);
    await click("Reload details");
    await privateReply((await call("saved_event_setup_open", ++openCount)).id, updated);
    await f.getByRole("checkbox", { name: "Casey Lane" }).waitFor();
    assert.equal(await f.getByLabel("Total amount").inputValue(), "19,95");
    await click("Review details");
    const latestReview = await call("saved_event_setup_review", 4);
    assert.equal(latestReview.params.arguments.review.state_fingerprint, updated.review.state_fingerprint);
    assert.notEqual(latestReview.params.arguments.request_id, save.params.arguments.request_id);
    await privateReply(latestReview.id, { confirmation: { ...latestReview.params.arguments, proof: "current-review" }, title: updated.title, local_start_date: updated.local_start_date });
    await click("Save details");
  } else {
    await privateReply(check.id, { applied: false, can_retry: true });
    await click("Retry save");
  }
  const retry = await call("saved_event_setup_save", ++saveCount);
  if (!fromWidget) {
    assert.deepEqual(retry.params.arguments, save.params.arguments);
    await privateReply(retry.id, { expired: true, save_not_started: true, applied: false, can_retry: false });
    await f.getByText(/expired before the details save could be confirmed/i).waitFor();
    assert.equal(await f.getByRole("button", { name: "Retry save" }).count(), 0);
    assert.equal(await f.getByRole("button", { name: "Review again" }).count(), 0);
    assert.equal(await f.getByRole("button", { name: "Reload details" }).count(), 0);
    await click("Check save");
    const miss = await call("saved_event_setup_result", 2);
    assert.deepEqual(miss.params.arguments, retry.params.arguments);
    await privateReply(miss.id, { expired: true, applied: false, can_retry: false });
    await click("Check save");
    const late = await call("saved_event_setup_result", 3);
    assert.deepEqual(late.params.arguments, retry.params.arguments);
    assert.equal(await page.evaluate(() => sent.filter((m) => m.params?.name === "saved_event_setup_save").length), saveCount);
    await privateReply(late.id, { applied: true });
  } else {
    await privateReply(retry.id, { applied: true });
  }
  const estimate = await call("saved_event_setup_open", ++openCount);
  assert.deepEqual(estimate.params.arguments.saved_confirmation, retry.params.arguments);
  assert(await focusHeading());
  if (fromWidget) {
    await page.evaluate((id) => reply(id, { error: { code: -32603, message: "Projection unavailable" } }), estimate.id);
    await f.getByText("Expected cost saved · EUR 19.95").waitFor();
  } else {
    await privateReply(estimate.id, { ...view, can_add_expected_cost: false, estimate: { amount_minor: 1995, currency: "EUR", local_start_date: view.local_start_date } });
    await f.getByText("Expected cost · EUR 19.95").waitFor();
    await f.getByText("Participants added").waitFor();
  }
  await f.getByText("Event details saved.").waitFor();
  assert(await focusHeading());
  const context = await page.evaluate(() => sent.find((m) => m.method === "ui/update-model-context" && m.params.structuredContent.sneat_saved_event_setup));
  assert.deepEqual(context.params.structuredContent.sneat_saved_event_setup, { event_id: "saved", status: "saved" });
  assert(!JSON.stringify(context).includes("Casey Lane") && !JSON.stringify(context).includes("1995"));
  await click("‹ Week");
  await f.getByRole("heading", { name: "Sunday 3 Jan" }).waitFor();
  const last = await page.evaluate(() => sent.filter((m) => m.method === "ui/update-model-context").at(-1));
  assert.deepEqual(last.params.structuredContent.sneat_saved_event_setup, { event_id: "saved", status: "saved" });
  assert.equal(await page.evaluate(() => sent.filter((m) => m.params?.name === "event_create").length), fromWidget ? 1 : 0);
  assert.deepEqual(errors, []);
  await page.close();
  if (!fromWidget) {
    const remount = await mount(browser, width, "light");
    await remount.page.evaluate(({ event, meta }) => show(event, meta), { event, meta });
    await remount.f.getByText(/suggestions from when the event was created/i).waitFor();
    assert.equal(await remount.page.evaluate(() => sent.filter((m) => m.params?.name === "saved_event_setup_open").length), 0);
    await remount.f.getByLabel("Total amount").fill("12,00");
    await remount.click("Reload details");
    await remount.page.waitForFunction(() => sent.some((m) => m.params?.name === "saved_event_setup_open"));
    await remount.page.evaluate((view) => {
      const request = sent.find((m) => m.params?.name === "saved_event_setup_open");
      const current = { ...view, can_add_expected_cost: false, participants: view.participants.map((p) => ({ ...p, already_participating: true })) };
      reply(request.id, { result: { _meta: { sneat_saved_event: current } } });
    }, renamed);
    await remount.f.getByRole("checkbox", { name: "Casey Lane Already participating", exact: true }).waitFor();
    assert(await remount.f.getByRole("checkbox", { name: "Casey Lane Already participating", exact: true }).isDisabled());
    assert.equal(await remount.f.getByLabel("Total amount").count(), 0);
    await remount.f.getByText(/The expected cost was removed from this draft/i).waitFor();
    await remount.f.getByRole("heading", { name: renamed.title, exact: true }).waitFor();
    assert.deepEqual(remount.errors, []);
    await remount.page.close();
  }
}

async function oldSavedEventHost(browser) {
  const { page, f, errors } = await mount(browser, 320, "light", { message: {} });
  await page.evaluate((sample) => show({ ...sample, time_zone: "Europe/Dublin" }, { sneat_saved_event: { create_token: "unsupported-host" } }), sample);
  await f.getByText("Saved to Sneat").waitFor();
  await f.getByText(/optional details are unavailable in this chat/i).waitFor();
  assert.equal(await page.evaluate(() => sent.some((m) => m.params?.name?.startsWith("saved_event_setup_"))), false);
  assert.deepEqual(errors, []);
  await page.close();
}

async function savedSetupFirstAdmissionExpired(browser, failReload = false) {
  const { page, f, click, errors } = await mount(browser, 320, "light");
  const view = { title: "Swim class", can_add_expected_cost: true, participants: [{ contact_id: "casey", display_name: "Casey Lane" }],
    local_start_date: "2027-01-03", review: { version: 3, price_revision: 0, state_fingerprint: "expired-first-review", expires_at: new Date(Date.now() + 600000).toISOString() } };
  const event = { ...sample, event_id: "expired-first", title: view.title, start: "2027-01-03T10:00", end: "2027-01-03T11:00", repeats: false };
  await page.evaluate(({ view, event }) => show(event, {
    sneat_saved_event: { create_token: "synthetic", space_id: "sample", view },
  }), { event, view });
  const getCall = async (name, count = 1) => {
    await page.waitForFunction(({ name, count }) => sent.filter((m) => m.params?.name === name).length >= count, { name, count });
    return page.evaluate(({ name, count }) => sent.filter((m) => m.params?.name === name)[count - 1], { name, count });
  };
  const privateReply = (id, value) => page.evaluate(({ id, value }) => reply(id, { result: { _meta: { sneat_saved_event: value } } }), { id, value });
  const amount = f.getByLabel("Total amount"), currency = f.getByLabel("Currency", { exact: true });
  await f.getByRole("checkbox", { name: "Casey Lane" }).check();
  await amount.fill("17.50");
  await currency.selectOption("GBP");
  const setupStatus = failReload ? /Optional details are unavailable/ : /review expired before the save started/i;
  let firstConfirmation;
  if (failReload) {
    await click("Reload details");
    const failed = await getCall("saved_event_setup_open");
    await page.evaluate((id) => reply(id, { error: { code: -32603, message: "Synthetic reload failure" } }), failed.id);
  } else {
    await click("Review details");
    const firstReview = await getCall("saved_event_setup_review");
    firstConfirmation = { ...firstReview.params.arguments, proof: "synthetic-expired-proof" };
    await privateReply(firstReview.id, { confirmation: firstConfirmation });
    await f.locator("body").evaluate((expiry) => { Date.now = () => Date.parse(expiry) + 1; }, view.review.expires_at);
    await click("Save details");
    const expiredSave = await getCall("saved_event_setup_save");
    await privateReply(expiredSave.id, { expired: true, save_not_started: true, applied: false, can_retry: false });
  }
  await f.getByText(setupStatus).waitFor();
  assert.equal(await f.getByRole("button", { name: "Check save" }).count(), 0);
  const weekCalls = () => page.evaluate(() => sent.filter((m) => m.params?.name === "events_list").length);
  const priorWeekCalls = await weekCalls();
  await click("View week");
  await f.getByText(/These details are not saved yet/i).waitFor();
  assert(await f.locator(".saved-event-setup h2").evaluate((h) => h === document.activeElement));
  await click("Stay here");
  await f.getByText(setupStatus).waitFor();
  assert.equal(await weekCalls(), priorWeekCalls);
  await page.evaluate(({ agenda, event }) => { window.agendaPages = [{ ...agenda, events: [event] }]; }, { agenda, event });
  await click("View week");
  await f.getByText(/These details are not saved yet/i).waitFor();
  await click("Leave details");
  await f.locator(".week-header").waitFor();
  assert((await weekCalls()) > priorWeekCalls);
  await click(/Swim class/);
  await f.getByText(setupStatus).waitFor();
  await click("Reload details");
  const reload = await getCall("saved_event_setup_open", failReload ? 2 : 1);
  const freshReview = { ...view.review, state_fingerprint: "fresh-view", expires_at: new Date(Date.now() + 1200000).toISOString() };
  await privateReply(reload.id, { ...view, suggested_currency: "EUR", currency_source: "space_primary", review: freshReview });
  assert(await f.getByRole("checkbox", { name: "Casey Lane" }).isChecked());
  assert.equal(await amount.inputValue(), "17.50");
  assert.equal(await currency.inputValue(), "GBP");
  await click("Review details");
  const reviewedDraft = (await getCall("saved_event_setup_review", failReload ? 1 : 2)).params.arguments;
  assert.deepEqual(reviewedDraft.expected_cost, { amount_minor: 1750, currency: "GBP" });
  assert.deepEqual(reviewedDraft.contact_ids, ["casey"]);
  if (firstConfirmation) assert.notEqual(reviewedDraft.request_id, firstConfirmation.request_id);
  assert.deepEqual(reviewedDraft.review, freshReview);
  assert.equal(await page.evaluate(() => sent.filter((m) => m.params?.name === "saved_event_setup_save").length), failReload ? 0 : 1);
  assert.deepEqual(errors, []);
  await page.close();
}

async function savedSetupUnavailableWithoutDraft(browser) {
  const { page, f, click, errors } = await mount(browser, 320, "light");
  await page.evaluate((sample) => show(sample, {
    sneat_saved_event: { create_token: "synthetic", space_id: "sample", warning: "Could not load optional details." },
  }), sample);
  await f.getByText("Could not load optional details.").waitFor();
  await click("View week");
  await f.locator(".week-header").waitFor();
  assert.equal(await f.getByRole("button", { name: "Stay here" }).count(), 0);
  assert.deepEqual(errors, []);
  await page.close();
}

async function savedEventSelectionLimit(browser) {
  const { page, f, errors } = await mount(browser, 320, "light");
  await page.evaluate((sample) => {
    const participants = Array.from({ length: 51 }, (_, n) => ({ contact_id: "m" + n, display_name: "Member " + (n + 1) }));
    show({ ...sample, time_zone: "Europe/Dublin" }, {
      sneat_saved_event: { create_token: "synthetic-token", view: { participants } },
    });
  }, sample);
  await f.getByText("Choose up to 50 at a time.").waitFor();
  const boxes = f.getByRole("checkbox");
  await f.locator(".setup-people").evaluate((group) => {
    const members = [...group.querySelectorAll("input")];
    for (const input of members.slice(0, 50)) {
      input.checked = true;
      input.dispatchEvent(new Event("change"));
    }
  });
  assert(await boxes.last().isDisabled());
  await f.getByText("50 selected. Deselect someone to choose another person.").waitFor();
  assert.equal(await f.locator(".setup-people").getAttribute("aria-describedby"), "setup-people-limit");
  await boxes.first().uncheck();
  assert(await boxes.last().isEnabled());
  await boxes.last().check();
  assert(await boxes.first().isDisabled());
  assert.deepEqual(errors, []);
  await page.close();
}

async function savedEventCurrency(browser, width) {
  const { page, f, click, shot, errors } = await mount(browser, width, width === 320 ? "light" : "dark");
  const view = { title: "Swim class", can_add_expected_cost: true, suggested_currency: "GBP", currency_source: "space_primary",
    local_start_date: "2027-01-03", participants: [{ contact_id: "casey", display_name: "Casey Lane" }],
    review: { version: 3, price_revision: 0, state_fingerprint: "currency-test", expires_at: new Date(Date.now() + 600000).toISOString() } };
  const open = async (id, current) => {
    await page.evaluate(({ id, sample, current }) => show({ ...sample, event_id: id, repeats: false }, {
      sneat_saved_event: { create_token: "synthetic", space_id: "sample", view: current },
    }), { id, sample, current });
    await f.getByLabel("Total amount").waitFor();
  };
  const replyTo = async (name, count, value) => {
    await page.waitForFunction(({ name, count }) => sent.filter((m) => m.params?.name === name).length >= count, { name, count });
    return page.evaluate(({ name, count, value }) => {
      const request = sent.filter((m) => m.params?.name === name)[count - 1];
      reply(request.id, { result: { _meta: { sneat_saved_event: value } } });
      return request.params.arguments;
    }, { name, count, value });
  };
  await open("currency-default", view);
  const amount = f.getByLabel("Total amount"), currency = f.getByLabel("Currency", { exact: true });
  assert.equal(await currency.inputValue(), "GBP");
  assert(await f.getByRole("button", { name: "Review details" }).isDisabled());
  await shot("currency-default");
  await f.getByRole("checkbox", { name: "Casey Lane" }).check();
  await click("Review details");
  const participants = await replyTo("saved_event_setup_review", 1, { member_stale: true });
  assert(!Object.hasOwn(participants, "expected_cost"));
  await amount.fill("17.50");
  await click("Reload details");
  await replyTo("saved_event_setup_open", 1, { ...view, suggested_currency: "EUR" });
  assert.equal(await amount.inputValue(), "17.50");
  assert.equal(await currency.inputValue(), "GBP");
  await currency.selectOption("USD");
  await click("Review details");
  const override = await replyTo("saved_event_setup_review", 2, { stale: true });
  assert.deepEqual(override.expected_cost, { amount_minor: 1750, currency: "USD" });
  await click("Reload details");
  await replyTo("saved_event_setup_open", 2, { ...view, suggested_currency: "BRL", currency_source: "user_primary" });
  await f.getByText(/BRL is unavailable here/).waitFor();
  assert.equal(await amount.inputValue(), "17.50");
  assert.equal(await currency.inputValue(), "USD");
  await shot("currency-override");
  await open("currency-country", { ...view, needs_country: true, suggested_currency: undefined, currency_source: undefined });
  assert.equal(await currency.inputValue(), "");
  await amount.fill("20");
  await click("Review details");
  await f.getByText(/choose its currency/i).waitFor();
  assert.equal(await currency.getAttribute("aria-invalid"), "true");
  await click("Suggest from a country");
  const country = f.getByLabel("Country", { exact: true });
  await country.press("ArrowDown");
  await country.press("g");
  await country.press("Enter");
  assert.notEqual(await country.inputValue(), "");
  assert.equal(await page.evaluate(() => sent.filter((m) => m.params?.arguments?.country).length), 0);
  assert(await f.locator("html").evaluate((e) => e.scrollWidth <= e.clientWidth));
  await shot("currency-picker");
  await country.selectOption({ label: "Germany" });
  await click("Suggest currency");
  const lookup = await replyTo("saved_event_setup_open", 3, { suggested_currency: "" });
  assert.equal(lookup.country, "DE");
  assert.equal(lookup.event_id, "currency-country");
  await f.getByText(/currency could not be suggested/i).waitFor();
  await click("Suggest currency");
  const retryCountry = await replyTo("saved_event_setup_open", 4, { suggested_currency: "EUR" });
  assert.deepEqual(retryCountry, lookup);
  await click("Change country");
  await country.selectOption("IE");
  await click("Suggest currency");
  const changedCountry = await replyTo("saved_event_setup_open", 5, { suggested_currency: "EUR" });
  assert.equal(changedCountry.country, "IE");
  assert.equal(await currency.inputValue(), "");
  await shot("currency-country");
  await click("Use EUR");
  assert.equal(await currency.inputValue(), "EUR");
  assert.equal(await currency.getAttribute("aria-invalid"), null);
  assert.equal(await f.getByText(/choose its currency/i).count(), 0);
  await click("Change country");
  await country.selectOption("IE");
  await click("Suggest currency");
  await replyTo("saved_event_setup_open", 6, { suggested_currency: "EUR" });
  await f.locator('[data-setup-field="currency"]:focus').waitFor();
  assert.equal(await f.getByRole("button", { name: "Use EUR", exact: true }).count(), 0);
  await click("Change country");
  await country.selectOption("BR");
  await click("Suggest currency");
  await replyTo("saved_event_setup_open", 7, { suggested_currency: "BRL" });
  await f.locator('[data-setup-field="currency"]:focus').waitFor();
  assert.equal(await currency.inputValue(), "EUR");
  await click("Clear estimate");
  assert.equal(await amount.inputValue(), "");
  await f.getByRole("checkbox", { name: "Casey Lane" }).check();
  await click("Review details");
  const countryNoAmount = await replyTo("saved_event_setup_review", 3, { stale: true });
  assert(!Object.hasOwn(countryNoAmount, "expected_cost"));
  assert.equal(await page.evaluate(() => sent.some((m) => m.params?.name === "saved_event_setup_save")), false);
  assert.deepEqual(errors, []);
  await page.close();
}
(async () => {
  const browser = await chromium.launch();
  try {
    for (const theme of ["light", "dark"])
      for (const width of [320, 390, 630, 768]) {
        await run(browser, width, theme);
        console.log(`Calendar passed at ${width}px in ${theme} mode`);
      }
    await fallback(browser);
    console.log("Local chat fallback passed");
    await expiry(browser);
    console.log("Expired retry kept the draft and sent no write");
    await uncertainSave(browser);
    console.log("Uncertain save preserved the request and refreshed the selected date, including lost access and failed refresh");
    await uncertainAfterTextSave(browser);
    console.log("Draft recovery remains available without an agenda");
    await fillUpcoming(browser);
    console.log("Bounded upcoming reads preserve explicit ranges, cached days, drafts, and navigation");
    await selectedDuringUpcomingRead(browser);
    await selectedDuringUpcomingRead(browser, true);
    console.log("A delayed upcoming read rechecks the latest selected day");
    await olderPageKeepsDateCheck(browser);
    await saveInvalidatesCachedDates(browser);
    await manualReadResolvesAfterNavigation(browser);
    console.log("Paging preserves fresh dates, confirmed saves invalidate stale dates, and new calendars unlock");
    await upcoming(browser, 320);
    await upcoming(browser, 390);
    console.log("Upcoming order, exact deduplication, and paging passed");
    await savedSetup(browser, 320, false);
    await savedSetup(browser, 768, true);
    await savedSetupFirstAdmissionExpired(browser);
    await savedSetupFirstAdmissionExpired(browser, true);
    await savedSetupUnavailableWithoutDraft(browser);
    await oldSavedEventHost(browser);
    await savedEventSelectionLimit(browser);
    await savedEventCurrency(browser, 320);
    await savedEventCurrency(browser, 390);
    await savedEventCurrency(browser, 768);
    console.log("Saved event setup passed for text, widget, and older hosts");
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
