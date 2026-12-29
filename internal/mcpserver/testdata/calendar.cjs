// Run with Node and Playwright installed. Uses synthetic fixtures and a sandboxed frame.
const { chromium } = require("playwright");
const fs = require("node:fs"),
  path = require("node:path"),
  assert = require("node:assert/strict");
const html = fs.readFileSync(path.join(__dirname, "../calendar.html"), "utf8");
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
async function run(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 700 } });
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.setContent(
    '<style>body{margin:0}iframe{border:0;width:100%;height:650px}</style><iframe sandbox="allow-scripts"></iframe>',
  );
  await page.evaluate(
    ({ html, input, agenda }) => {
      const frame = document.querySelector("iframe");
      window.sent = [];
      window.send = (method, params) =>
        frame.contentWindow.postMessage(
          { jsonrpc: "2.0", method, params },
          "*",
        );
      window.show = (data) =>
        send("ui/notifications/tool-result", { structuredContent: data });
      addEventListener("message", ({ data: m }) => {
        sent.push(m);
        if (m.method === "ui/notifications/initialized") {
          send("ui/notifications/tool-input", { arguments: input });
          show(agenda);
        }
        if (!m.id) return;
        let result = {};
        if (m.method === "ui/initialize")
          result = {
            hostCapabilities: { updateModelContext: {}, message: {} },
            hostContext: { theme: "light" },
          };
        if (m.method === "tools/call")
          result = {
            structuredContent: {
              time_zone: input.time_zone,
              events: [],
              unreadable: [],
            },
          };
        frame.contentWindow.postMessage(
          { jsonrpc: "2.0", id: m.id, result },
          "*",
        );
      });
      frame.srcdoc = html;
    },
    { html, input, agenda },
  );
  const f = page.frameLocator("iframe"),
    click = (name) => f.getByRole("button", { name }).click({ timeout: 3000 });
  await f
    .getByRole("button", { name: /Swim practice/ })
    .waitFor({ timeout: 4000 });
  assert(await f.locator("body").evaluate((e) => e.scrollWidth <= innerWidth));
  if (process.env.PREVIEW_DIR)
    await f.locator("main").screenshot({
      path: path.join(process.env.PREVIEW_DIR, "week-" + width + ".png"),
    });
  await click(/Swim practice/);
  await f.getByText("Part of a repeating event").waitFor();
  if (process.env.PREVIEW_DIR)
    await f.locator("main").screenshot({
      path: path.join(process.env.PREVIEW_DIR, "detail-" + width + ".png"),
    });
  await click("Open in Sneat");
  await click("‹ Week");
  await click(/Fri 1 Jan/);
  assert.equal(await f.locator(".item i").count(), 0);
  await f.getByText("<i>Holiday</i>").waitFor();
  await click("Plan event");
  await f.getByLabel("Event title").fill("Picnic");
  await click("Review in chat");
  await f.getByText(/Draft sent/).waitFor();
  await f.getByRole("button", { name: "Next week" }).press("Enter");
  await f.getByText("No events scheduled.").waitFor();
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
  await click("View week");
  await f.getByText("No events scheduled.").waitFor();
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
  assert(
    calls.some(
      (m) =>
        m.method === "ui/message" &&
        m.params.content[0].text.includes("2027-01-01T10:00"),
    ),
  );
  assert.deepEqual(
    calls
      .filter((m) => m.method === "tools/call")
      .map((m) => [m.params.name, m.params.arguments.from]),
    [
      ["events_list", "2027-01-04"],
      ["events_list", "2026-12-28"],
    ],
  );
  assert.deepEqual(errors, []);
  await page.close();
}
(async () => {
  const browser = await chromium.launch();
  try {
    for (const width of [360, 630]) await run(browser, width);
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
