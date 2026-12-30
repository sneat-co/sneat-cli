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
async function run(browser, width, theme) {
  const page = await browser.newPage({ viewport: { width, height: 700 } });
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.setContent(
    '<style>body{margin:0}iframe{display:block;border:0;width:100%;height:60px}</style><iframe sandbox="allow-scripts"></iframe>',
  );
  await page.evaluate(
    ({ html, input, agenda, theme }) => {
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
        if (m.method === "ui/notifications/size-changed")
          frame.style.height = m.params.height + "px";
        if (!m.id) return;
        let result = {};
        if (m.method === "ui/initialize")
          result = {
            hostCapabilities: { updateModelContext: {}, message: {} },
            hostContext: { theme },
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
    { html, input, agenda, theme },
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
  await f
    .getByRole("button", { name: /Swim practice/ })
    .waitFor({ timeout: 4000 });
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
  assert.equal(await f.locator("footer").count(), 0);
  await click(/Swim practice/);
  await f.getByText("Part of a repeating event").waitFor();
  await shot("detail");
  await click("Open in Sneat");
  await click("‹ Week");
  await click(/Fri 1 Jan/);
  assert.equal(await f.locator(".item i").count(), 0);
  await f.getByText("<i>Holiday</i>").waitFor();
  await click("Plan event");
  assert.equal(await f.getByRole("button", { name: /back/i }).count(), 0);
  assert(await f.getByLabel("Event title").evaluate((e) => e === document.activeElement));
  await f.getByLabel("Event title").fill("Discard this");
  await shot("compose");
  const cancel = await f.getByRole("button", { name: "Cancel" }).boundingBox(),
    review = await f.getByRole("button", { name: "Review in chat" }).boundingBox();
  assert(cancel.y === review.y && cancel.x + cancel.width <= review.x);
  await click("Cancel");
  assert(await f.getByRole("button", { name: "Plan event" }).evaluate((e) => e === document.activeElement));
  assert.equal(await page.evaluate(() => sent.filter((m) => m.method === "ui/message").length), 0);
  await click("Plan event");
  await f.getByLabel("Event title").fill("Picnic");
  await click("Review in chat");
  await f.getByText(/Draft sent/).waitFor();
  await f.getByRole("button", { name: "Next week" }).press("Enter");
  await f.getByText("No events scheduled.").waitFor();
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
    for (const theme of ["light", "dark"])
      for (const width of [320, 390, 630, 768]) {
        await run(browser, width, theme);
        console.log(`Calendar passed at ${width}px in ${theme} mode`);
      }
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
