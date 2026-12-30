// Run with Node, Playwright and Chromium installed. All host and OAuth responses
// are synthetic, and browser network requests are intercepted.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");

const src = (file) => fs.readFileSync(path.join(__dirname, "..", file), "utf8");
const component = (file) => src(file)
  .replace("/* editorStyles */", src("editor.css"))
  .replace("/* editorScript */", src("editor.js"))
  .replace("/* calendarUpcoming */", src("calendar-upcoming.js"))
  .replace("/* calendarSavedEvent */", src("calendar-saved-event.js"))
  .replace("/* calendarCompose */", src("calendar-compose.js"));
const contact = {
  kind: "contact", title: "Alex Rowan", space: "Home", target: "contact",
  revision: 1, can_edit: true,
  reason: "The separate display name stays the same when you edit these names.",
  fields: [
    { key: "first_name", label: "First name", value: "Alex", input: "text" },
    { key: "last_name", label: "Last name", value: "Rowan", input: "text" },
    { key: "full_name", label: "Display name", value: "Alex Rowan" },
  ],
};
const happening = {
  kind: "happening", title: "Swim practice", space: "Home", target: "swim",
  revision: "r1", scope: "series", can_edit: true, time_zone: "Europe/Dublin",
  fields: [
    { key: "title", label: "Title", value: "Swim practice", input: "text" },
    { key: "description", label: "Description", value: "Line one\r\nLine two", input: "textarea" },
  ],
};
const date = "2026-12-30";
const input = { space_id: "family", from: date, to: date, time_zone: "Europe/Dublin" };
const agenda = {
  access: "none", happening_editor: true, time_zone: input.time_zone, unreadable: [],
  events: [{
    event_id: "swim", title: "Swim practice", start: date + "T09:00:00+00:00",
    end: date + "T10:00:00+00:00", repeats: true, status: "active",
  }],
};
const club = { kind: "contacts", space: "Home" };
const contacts = { contacts: [{ id: "contact", title: "Alex Rowan" }] };
const timeout = { timeout: 5000 };

async function active(locator) {
  const actual = await locator.evaluate((node) => new Promise((resolve) => {
    const start = performance.now();
    function check() {
      const current = node.ownerDocument.activeElement;
      if (node === current) resolve(null);
      else if (performance.now() - start > 1000)
        resolve({ expected: node.outerHTML.slice(0, 180), actual: current?.outerHTML.slice(0, 180) });
      else requestAnimationFrame(check);
    }
    check();
  }));
  assert.equal(actual, null, JSON.stringify(actual));
}
async function withinViewport(locator) {
  const box = await locator.evaluate((node) => {
    const { top, bottom } = node.getBoundingClientRect();
    return { top, bottom, height: node.ownerDocument.defaultView.innerHeight };
  });
  assert.ok(box.top >= 0 && box.bottom <= box.height, JSON.stringify(box));
}
async function wait(locator) {
  await locator.waitFor({ state: "visible", ...timeout });
}
async function noOverflow(locator) {
  assert.equal(await locator.evaluate((node) => node.scrollWidth <= node.clientWidth), true);
}

async function editorPage(browser, width, which) {
  const page = await browser.newPage({ viewport: { width, height: width < 500 ? 620 : 900 } });
  await page.route("**/*", (route) => route.abort());
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.setContent(
    '<style>body{margin:0}iframe{display:block;width:100%;height:70vh;border:0}</style>' +
    '<textarea aria-label="Chat message"></textarea><iframe title="Sneat card" sandbox="allow-scripts"></iframe>',
  );
  await page.getByRole("textbox", { name: "Chat message" }).focus();
  await page.evaluate(({ html, which, input, agenda, contact, happening, club, contacts, width }) => {
    const frame = document.querySelector("iframe");
    let card = which === "contact" ? contact : happening;
    let review;
    window.calls = [];
    window.staleSave = false;
    window.failOpen = "";
    window.unknownSave = false;
    window.failAgenda = false;
    const packet = (p) => frame.contentWindow.postMessage({ jsonrpc: "2.0", ...p }, "*");
    const notify = (method, params) => packet({ method: "ui/notifications/" + method, params });
    const data = (card) => ({ _meta: { sneat_card: card } });
    window.hostNotify = notify;
    addEventListener("message", async ({ source, data: m }) => {
      if (source !== frame.contentWindow) return;
      if (m.method === "ui/notifications/initialized") {
        notify("tool-input", { arguments: input });
        notify("tool-result", which === "contact"
          ? { ...data(club), structuredContent: contacts }
          : { structuredContent: agenda });
        return;
      }
      if (!m.id) return;
      let result = {};
      if (m.method === "ui/initialize") result = {
        hostCapabilities: { updateModelContext: {}, message: {} },
        hostContext: { theme: width < 500 ? "dark" : "light" },
      };
      if (m.method === "tools/call") {
        const { name, arguments: args } = m.params;
        calls.push({ name, args });
        if (name === "contacts_search") result = { ...data(club), structuredContent: {
          contacts: [{ id: card.target, title: card.title }],
        } };
        if (name.endsWith("_open")) {
          result = window.failOpen === "error" ? { isError: true } :
            window.failOpen === "missing" ? {} : data(card);
          window.failOpen = "";
        }
        if (name.endsWith("_preview")) {
          const after = { ...card, fields: card.fields.map((field) => ({
            ...field, value: args[field.key] ?? field.value,
          })) };
          review = { before: card, after, proof: "synthetic-expiring-proof" };
          result = data(review);
        }
        if (name.endsWith("_save")) {
          await new Promise((resolve) => setTimeout(resolve, 220));
          if (window.staleSave) {
            window.staleSave = false;
            card = { ...card, fields: card.fields.map((field, i) => i === 0
              ? { ...field, value: "Changed elsewhere" } : field) };
            result = data({ stale: true });
          } else {
            card = review.after;
            result = window.unknownSave ? { isError: true } : data(card);
            window.unknownSave = false;
          }
        }
        if (name === "events_list") {
          result = window.failAgenda ? { isError: true } : {
            structuredContent: { ...agenda, events: [{ ...agenda.events[0], title: card.fields[0].value }] },
          };
          window.failAgenda = false;
        }
      }
      packet({ id: m.id, result });
    });
    frame.srcdoc = html;
  }, {
    html: component(which === "contact" ? "editor.html" : "calendar.html"),
    which, input, agenda, contact, happening, club, contacts, width,
  });
  return { page, frame: page.frameLocator("iframe"), errors };
}

async function testContacts(browser, width) {
  const { page, frame, errors } = await editorPage(browser, width, "contact");
  const button = (name) => frame.getByRole("button", { name, exact: true });
  const first = frame.getByLabel("First name", { exact: true });
  const search = frame.getByRole("searchbox", { name: "Search names" });
  await wait(search);
  await active(page.getByRole("textbox", { name: "Chat message" }));
  await page.keyboard.press("Tab");
  await active(search);
  await search.fill("Alex");
  await search.press("Enter");
  await page.waitForFunction(() => calls.some(({ name, args }) => name === "contacts_search" && args.query === "Alex"));
  await wait(button("Alex Rowan"));
  await active(frame.getByRole("heading", { name: "1 contact found" }));
  assert.equal(await search.getAttribute("enterkeyhint"), "search");
  assert.equal(await search.evaluate((el) => getComputedStyle(el).fontSize), "16px");
  await page.evaluate(() => hostNotify("host-context-changed", { displayMode: "inline" }));
  assert.equal(await frame.locator("html").evaluate((el) => el.style.colorScheme), width < 500 ? "dark" : "light");
  await button("Alex Rowan").press("Enter");
  await wait(button("Edit"));
  await active(frame.getByRole("heading", { name: "Alex Rowan" }));
  await button("Back to contacts").press("Enter");
  await active(button("Alex Rowan"));
  await button("Alex Rowan").press("Enter");
  await button("Edit").press("Enter");
  await wait(first);
  await active(first);
  await withinViewport(first);
  assert.equal(await first.getAttribute("autocomplete"), "off");
  await button("Review changes").press("Enter");
  await wait(frame.getByText("Change a field to review it."));
  await active(first);
  await first.fill("Avery <b>");
  await button("Review changes").press("Enter");
  await wait(button("Save changes"));
  await active(frame.getByRole("heading", { name: "Review changes" }));
  await withinViewport(frame.getByRole("heading", { name: "Review changes" }));
  await wait(frame.getByText("After Avery <b>"));
  await wait(frame.getByText("Unchanged display name"));
  await wait(frame.locator("dd").getByText("Alex Rowan", { exact: true }));
  await wait(frame.getByText(/Home · Alex Rowan/));
  await noOverflow(frame.locator("html"));
  await button("Back to edit").press("Enter");
  await active(first);
  assert.equal(await first.inputValue(), "Avery <b>");
  await button("Cancel").press("Enter");
  await active(button("Edit"));
  assert.equal((await page.evaluate(() => calls.filter(({ name }) => name.endsWith("_save")))).length, 0);
  await button("Edit").press("Enter");
  assert.equal(await first.inputValue(), "Alex");
  await first.fill("Avery");
  await button("Review changes").press("Enter");
  await page.evaluate(() => { window.staleSave = true; });
  await button("Save changes").press("Enter");
  await wait(frame.getByText("Saving changes…"));
  await wait(button("Reload"));
  await active(button("Reload"));
  await button("Reload").press("Enter");
  await wait(frame.getByText("Changed elsewhere", { exact: true }));
  await button("Edit").press("Enter");
  await first.fill("Avery");
  await button("Review changes").press("Enter");
  await button("Save changes").press("Enter");
  const saved = frame.getByRole("status").filter({ hasText: "Contact saved." });
  await wait(saved);
  await active(saved);
  await button("Back to contacts").press("Enter");
  await active(button("Alex Rowan"));
  assert.equal(await page.evaluate(() => calls.filter(({ name }) => name === "contacts_search").length), 2);
  const saves = await page.evaluate(() => calls.filter(({ name }) => name === "contact_edit_save"));
  assert.equal(saves.length, 2);
  assert.deepEqual(saves[1].args, {
    space_id: "family", contact_id: "contact", revision: 1, first_name: "Avery", proof: "synthetic-expiring-proof",
  });
  assert.deepEqual(errors, []);
  await page.close();
  console.log(`Contacts ${width}px: expected keyboard entry, focus recovery, exact review, stale reload and explicit Save; observed all.`);
}

async function testCalendar(browser, width) {
  const { page, frame, errors } = await editorPage(browser, width, "happening");
  const button = (name) => frame.getByRole("button", { name, exact: true });
  await frame.getByRole("button", { name: /Swim practice/ }).press("Enter");
  for (const fail of ["error", "missing"]) {
    await page.evaluate((kind) => { window.failOpen = kind; }, fail);
    await button("Happening details").press("Enter");
    await page.waitForFunction(() => window.failOpen === "");
    await wait(frame.getByText("Happening details unavailable. Try again."));
    await wait(button("Happening details").and(frame.locator(":focus:enabled")));
  }
  await button("Happening details").press("Enter");
  const heading = frame.locator(".sneat-editor h1");
  await wait(heading);
  await active(heading);
  await button("Back to calendar").press("Enter");
  await wait(button("Happening details"));
  await active(button("Happening details"));
  await button("Happening details").press("Enter");
  await wait(heading);
  await active(heading);
  assert.equal(await button("Plan another event").count(), 0);
  await button("Edit").press("Enter");
  const title = frame.getByLabel("Title", { exact: true });
  const series = frame.getByLabel("Apply changes to the entire series");
  await active(title);
  await title.fill("Swim training");
  await page.evaluate(({ input, agenda }) => {
    hostNotify("tool-input", { arguments: { ...input, space_id: "another" } });
    hostNotify("tool-result", { structuredContent: agenda });
  }, { input, agenda });
  await button("Review changes").press("Enter");
  await active(series);
  assert.equal((await page.evaluate(() => calls.filter(({ name }) => name.endsWith("_preview")))).length, 0);
  await series.check();
  await title.fill(" ");
  await button("Review changes").press("Enter");
  await active(title);
  await title.fill("Swim training");
  await button("Review changes").press("Enter");
  await wait(frame.getByText("These changes apply to the entire series."));
  await withinViewport(frame.getByRole("heading", { name: "Review changes" }));
  const preview = await page.evaluate(() => calls.find(({ name }) => name === "happening_edit_preview"));
  assert.equal("description" in preview.args, false);
  assert.equal(preview.args.space_id, "family");
  await wait(frame.getByText(/Home · Swim practice · Europe\/Dublin/));
  await noOverflow(frame.locator("html"));
  await wait(frame.getByText("Before Swim practice"));
  await wait(frame.getByText("After Swim training"));
  await button("Save changes").press("Enter");
  await wait(frame.getByText("Happening saved."));
  const writes = await page.evaluate(() => calls.filter(({ name }) => name === "happening_edit_save"));
  assert.deepEqual(writes.map(({ args }) => [args.scope, args.title, args.space_id]), [
    ["series", "Swim training", "family"],
  ]);
  await button("Back to calendar").press("Enter");
  await wait(frame.getByRole("button", { name: /Swim training/ }));
  await active(frame.locator('[aria-pressed="true"]'));
  await frame.getByRole("button", { name: /Swim training/ }).press("Enter");
  await button("Happening details").press("Enter");
  await button("Edit").press("Enter");
  await title.fill("Swim finals");
  await series.check();
  await button("Review changes").press("Enter");
  await page.evaluate(() => { window.unknownSave = true; });
  await button("Save changes").press("Enter");
  await wait(frame.getByText("Could not verify the save. Reload to check the current values."));
  await active(button("Reload"));
  await page.evaluate(() => { window.failAgenda = true; });
  await button("Back to calendar").press("Enter");
  await wait(frame.getByText("Could not load those dates. Your previous view is still here."));
  await wait(button("Happening details").and(frame.locator(":focus")));
  await button("Happening details").press("Enter");
  await wait(frame.getByText("Swim finals", { exact: true }));
  await button("Back to calendar").press("Enter");
  await wait(frame.getByRole("button", { name: /Swim finals/ }));
  const refreshes = await page.evaluate(() => calls.filter(({ name }) => name === "events_list")
    .map(({ args }) => [args.from, args.to, args.cursor]));
  assert.deepEqual(refreshes, Array.from({ length: 3 }, () => ["2026-12-28", "2027-01-06", undefined]));
  assert.deepEqual(errors, []);
  await page.close();
  console.log(`Calendar ${width}px: expected editor entry, required series scope, field error focus, exact review and explicit Save; observed all.`);
}

async function testConsent(browser, width) {
  const setupOnly = width === 320,
    calendarLabel = "Calendar",
    calendarAccess = "View & edit calendar";
  const page = await browser.newPage({ viewport: { width, height: 900 } });
  const signIn = src("../../mcpapp/signin/sign-in.js");
  const hash = (script) => "sha256-" + createHash("sha256").update(script).digest("base64");
  const integrity = hash(signIn);
  const consent = src("../../mcpapp/consent.html").replace("__SNEAT_SIGN_IN_INTEGRITY__", integrity)
    .replace("/* currencyCountries */", src("currency-countries.js"));
  const inline = hash(consent.match(/<script type="module">([\s\S]*?)<\/script>/)[1]);
  const csp = "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; " +
    `script-src '${inline}' '${integrity}' https://www.gstatic.com https://apis.google.com; ` +
    "style-src 'unsafe-inline'; frame-src 'self' https://accounts.google.com; " +
    "connect-src 'self' https://identitytoolkit.googleapis.com https://securetoken.googleapis.com https://www.googleapis.com; img-src 'self' data:";
  const spaces = [
    { space_id: "family", type: "family", title: "Home" },
    { space_id: "personal", type: "private", title: "Self" },
    { space_id: "club", type: "group", title: "Family" },
    ...Array.from({ length: 40 }, (_, i) => ({ space_id: "group" + i, type: "group", title: "Group " + i })),
  ];
  let posted, grants = 0, failLoad = false, rejectConsent = false;
  const currencyActions = [];
  const currencyFailures = { open: 0, country: 0, confirm: 0 };
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.text().includes("Content Security Policy")) errors.push(message.text());
  });
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    const req = route.request();
    const text = (body, contentType) => route.fulfill({ contentType, body });
    const json = (body) => route.fulfill({ json: body });
    if (url.pathname === "/mcp/authorize" || url.pathname === "/mcp/connections") {
      return route.fulfill({ contentType: "text/html", body: consent, headers: { "Content-Security-Policy": csp } });
    }
    if (url.pathname === "/mcp/sign-in.js") return text(signIn, "text/javascript");
    if (url.pathname.endsWith("/firebase-app.js")) {
      return route.fulfill({ headers: { "Access-Control-Allow-Origin": "*" }, contentType: "text/javascript", body: "export const initializeApp = () => ({});" });
    }
    if (url.pathname.endsWith("/firebase-auth.js")) {
      return route.fulfill({
        headers: { "Access-Control-Allow-Origin": "*" }, contentType: "text/javascript",
        body: `
          if (location.search || location.hash) throw new Error("OAuth query reached Firebase");
          export const inMemoryPersistence = {}, browserPopupRedirectResolver = {};
          export const initializeAuth = (_, options) => {
            if (options.persistence !== inMemoryPersistence) throw new Error("Expected in-memory persistence");
            return {};
          };
          function credential(auth, email, emailVerified = true) {
            const user = {email, emailVerified, getIdToken: () => "synthetic"};
            auth.currentUser = user;
            return {user};
          }
          export const signInWithPopup = (auth, provider) => {
            if (location.search || location.hash) throw new Error("OAuth query reached a popup");
            const finish = () => credential(auth, provider.id + "@example.invalid");
            if (provider.id === "apple.com") {
              return new Promise((resolve) => { window.completePopup = () => resolve(finish()); });
            }
            return finish();
          };
          export const signInWithEmailAndPassword = (auth, email) => credential(auth, email, !email.startsWith("unverified"));
          export const signOut = async (auth) => { auth.currentUser = null; window.signedOut = true; };
          export const sendPasswordResetEmail = async () => {};
          export class OAuthProvider {
            constructor(id) {this.id = id;}
            setCustomParameters() {}
            addScope() {}
          }
          export class GoogleAuthProvider extends OAuthProvider { constructor() {super("google.com");} }
          export class FacebookAuthProvider extends OAuthProvider { constructor() {super("facebook.com");} }
          export class GithubAuthProvider extends OAuthProvider { constructor() {super("github.com");} }`,
      });
    }
    if (url.pathname === "/oauth/firebase-config") return json({});
    if (url.pathname === "/mcp/grants") {
      assert.equal(req.headers().authorization, "Bearer synthetic");
      const { query, currency_setup } = req.postDataJSON();
      if (currency_setup) {
        assert.equal(query, "state=synthetic");
        currencyActions.push(currency_setup);
        if (currencyFailures[currency_setup.action] > 0) {
          currencyFailures[currency_setup.action]--;
          return route.fulfill({ status: 503, json: { error: "synthetic_currency_failure" } });
        }
        if (currency_setup.action === "open") return json({ revision: "7", proof: "browser-review" });
        if (currency_setup.action === "country") return json({ suggested_currency: currency_setup.country === "BR" ? "BRL" : "" });
        if (currency_setup.action === "confirm") return json({ saved: true });
        throw Error("Unexpected currency action");
      }
      grants++;
      if (failLoad) {
        failLoad = false;
        return route.fulfill({ status: 503 });
      }
      assert.match(query, /^(state=synthetic(&scope=read)?)?$/);
      if (query.includes("scope=read")) return json({
        client: "ChatGPT", contacts: true, cancel: "https://sneat.fixture/cancelled",
        spaces: [
          spaces[0], { space_id: "family2", type: "family", title: "Other home" },
          spaces[1], { space_id: "personal2", type: "personal", title: "Other self" },
        ],
        suggested_general_access: {},
      });
      return json(query ? {
          client: "ChatGPT", spaces, suggested_general_access: { family: "write", personal: "write" },
          write: true, debtus: true, contacts: true, calendar: !setupOnly, saved_event_setup: true, budget: true, currency_setup: true,
        }
        : { spaces, connections: [{ client: "ChatGPT", expires: "2099-12-31", ...posted }] });
    }
    if (url.pathname === "/mcp/consent") {
      if (rejectConsent) {
        rejectConsent = false;
        return route.fulfill({ status: 403, json: { error: "invalid_contacts_access" } });
      }
      posted = req.postDataJSON();
      return json({ redirect: "https://sneat.fixture/approved" });
    }
    if (url.pathname === "/approved") return text("Fixture approved", "text/html");
    if (url.pathname === "/cancelled") return text("Fixture cancelled", "text/html");
    return route.abort();
  });
  await page.goto("https://sneat.fixture/mcp/authorize?state=synthetic");
  const button = (name) => page.getByRole("button", { name, exact: true });
  for (const provider of ["Google", "Apple", "Microsoft", "Facebook", "GitHub"]) {
    await wait(button("Sign in with " + provider));
  }
  await noOverflow(page.locator("html"));
  assert.equal(grants, 0);
  await button("Sign in with Apple").click(timeout);
  await button("Stop waiting").click(timeout);
  await wait(page.getByText("Stopped waiting. You can try again."));
  await button("Sign in with Google").click(timeout);
  await wait(page.getByText("Close the earlier sign-in window, then try again."));
  assert.equal(grants, 0);
  await page.evaluate(() => window.completePopup());
  await page.waitForFunction(() => window.signedOut);
  assert.equal(grants, 0);
  await button("Sign in with Google").click(timeout);
  assert.equal(page.url(), "https://sneat.fixture/mcp/authorize");
  await button("Set default currency").click(timeout);
  await active(page.getByLabel("Country", { exact: true }));
  await button("Skip").click(timeout);
  assert.deepEqual(currencyActions, [{ action: "open" }]);
  const currencyControlsReleased = async (includeSkip = true) => {
    for (const name of ["Allow access", "Cancel", "Switch account", ...(includeSkip ? ["Skip"] : [])])
      assert(await button(name).isEnabled(), name + " remained disabled");
  };
  currencyFailures.open = 2;
  for (let attempt = 0; attempt < 2; attempt++) {
    await button("Set default currency").click(timeout);
    await wait(page.getByText(/Currency setup is unavailable/));
    await active(button("Set default currency"));
    await currencyControlsReleased(false);
  }
  assert.equal(await page.getByText(/Currency setup is unavailable/).count(), 1);
  await button("Set default currency").click(timeout);
  const country = page.getByLabel("Country", { exact: true });
  await country.selectOption({ label: "Germany" });
  assert.equal(await country.inputValue(), "DE");
  await country.selectOption({ label: "Vietnam" });
  assert.equal(await country.inputValue(), "VN");
  currencyFailures.country = 1;
  await button("Suggest currency").click(timeout);
  await wait(page.getByText(/Could not look up a currency/));
  await active(country);
  await currencyControlsReleased();
  assert(await button("Suggest currency").isEnabled());
  await button("Suggest currency").click(timeout);
  await wait(page.getByText(/No currency was suggested/));
  await active(country);
  await currencyControlsReleased();
  await country.selectOption("BR");
  await button("Suggest currency").click(timeout);
  await active(button("Use BRL as my default"));
  assert.deepEqual(currencyActions.at(-1), { action: "country", country: "BR" });
  await noOverflow(page.locator("html"));
  if (process.env.PREVIEW_DIR) await page.locator(".currency-preference").screenshot({ path: path.join(process.env.PREVIEW_DIR, "onboarding-currency-" + width + ".png") });
  currencyFailures.confirm = 1;
  await button("Use BRL as my default").click(timeout);
  await wait(page.getByText(/Could not confirm the currency/));
  await active(button("Reload currency preference"));
  await currencyControlsReleased();
  assert(await button("Use BRL as my default").isEnabled());
  await button("Reload currency preference").click(timeout);
  await active(country);
  await country.selectOption("BR");
  await button("Suggest currency").click(timeout);
  if (setupOnly) await button("Use BRL as my default").click(timeout);
  else {
    await button("Choose currency").click(timeout);
    await active(page.getByLabel("Currency code"));
    await page.getByLabel("Currency code").fill("eur");
    await page.getByLabel("Currency code").press("Enter");
  }
  await wait(page.getByText("Default currency saved · " + (setupOnly ? "BRL" : "EUR")));
  assert.deepEqual(currencyActions.at(-1), { action: "confirm", currency: setupOnly ? "BRL" : "EUR", revision: "7", proof: "browser-review" });
  const defaultSpace = page.getByRole("combobox", { name: "Default Space" });
  const group = (name, space = "Family · Home") => page.getByRole("group", { name: name + " for " + space, exact: true });
  const radio = (name, access, space) => group(name, space).getByRole("radio", { name: access, exact: true });
  const approve = page.getByRole("button", { name: "Allow access" });
  await wait(defaultSpace);
  assert.equal(await page.getByRole("combobox").count(), 1);
  assert.deepEqual(await defaultSpace.locator("option").evaluateAll((options) => options.map((o) => o.value)), ["", "family", "personal"]);
  assert.equal(await defaultSpace.inputValue(), "family");
  await wait(page.getByText(/Family · Home is used when you don’t name a Space/));
  for (const space of ["Family · Home", "Personal · Self"]) {
    assert.equal(await radio("General access", "Read & write", space).isChecked(), true);
    assert.equal(await radio("Contacts", "No access", space).isChecked(), true);
  }
  await page.emulateMedia({ forcedColors: "active" });
  const fill = (access) => radio("General access", access)
    .evaluate((input) => getComputedStyle(input.nextElementSibling).backgroundColor);
  assert.notEqual(await fill("Read & write"), await fill("No access"));
  const checked = radio("General access", "Read & write");
  await checked.press("Space");
  const selectedStyle = await checked.evaluate((input) => {
    const style = getComputedStyle(input.nextElementSibling);
    return { background: style.backgroundColor, outline: style.outlineColor, focused: input.matches(":focus-visible") };
  });
  assert.equal(selectedStyle.focused, true);
  assert.equal(selectedStyle.outline, selectedStyle.background);
  await page.emulateMedia({ forcedColors: "none" });
  assert.equal(await page.getByText("Other Spaces (41)").evaluate((summary) => summary.parentElement.open), false);
  await page.getByText("What access includes", { exact: true }).click(timeout);
  await wait(page.getByText(/add participants with Contacts read and an expected cost/i));
  await wait(page.getByText(/view this Space’s agenda and happening details, including descriptions, and to edit its happenings/));
  if (!setupOnly) await wait(page.getByText(/supports the happening editor and saved event setup/));
  await radio("Contacts", "No access").press("ArrowRight");
  assert.equal(await radio("Contacts", "Read names").isChecked(), true);
  await active(radio("Contacts", "Read names"));
  await radio("Contacts", "Read names").press("ArrowRight");
  await page.getByLabel("More permissions for Family · Home", { exact: true }).click(timeout);
  if (setupOnly) {
    assert.equal(await radio(calendarLabel, calendarAccess, "Personal · Self").count(), 0);
    await radio("General access", "Read only").check(timeout);
    assert(await radio(calendarLabel, calendarAccess).isDisabled());
    await wait(page.getByText("This connection currently supports saved event setup only. Requires General access: Read & write.", { exact: true }));
    await radio("General access", "Read & write").check(timeout);
  }
  for (const [name, access] of [["Debtus", "Read & record"], [calendarLabel, calendarAccess], ["Budget", "Read summaries"]]) {
    assert.equal(await radio(name, "No access").isChecked(), true);
    await radio(name, access).check(timeout);
  }
  await defaultSpace.selectOption("personal");
  await radio("General access", "No access", "Personal · Self").check(timeout);
  await wait(page.locator("#default-approval-warning").getByText("Your previous choice lost general access. Choose a new default."));
  assert.equal(await approve.isDisabled(), true);
  await radio("General access", "Read & write", "Personal · Self").check(timeout);
  await defaultSpace.selectOption("personal");
  assert.equal(await approve.isEnabled(), true);
  await page.getByText("Review access for 2 Spaces", { exact: true }).click(timeout);
  await wait(page.getByText("Default Space · Personal · Self", { exact: true }));
  await wait(page.getByText(`General access · Read & write, Debtus · Read & record, Contacts · Read & edit, ${calendarLabel} · ${calendarAccess}, Budget · Read summaries`, { exact: false }));
  assert.equal(posted, undefined);
  await noOverflow(page.locator("html"));
  await approve.click(timeout);
  await wait(page.getByText("Fixture approved"));
  assert.deepEqual(posted.contacts, { family: "write" });
  assert.deepEqual(posted.calendar, { family: "write" });
  assert.deepEqual(posted.budget, { family: "read" });
  assert.deepEqual(posted.debtus, { family: "write" });
  assert.deepEqual(posted.spaces, { family: "write", personal: "write" });
  assert.equal(posted.default_space_id, "personal");
  await page.goto("https://sneat.fixture/mcp/connections");
  await button("Sign in with GitHub").click(timeout);
  await wait(page.getByText("github.com@example.invalid"));
  await button("Switch account").click(timeout);
  await wait(button("Sign in with Apple"));
  assert.equal(await page.getByText("github.com@example.invalid").count(), 0);
  const email = page.getByLabel("Email address");
  const password = page.getByLabel("Password", { exact: true });
  await button("Forgot password?").click(timeout);
  await email.fill("person@example.invalid");
  await button("Send password reset link").click(timeout);
  await wait(page.getByText(/you’ll receive a password reset link/));
  await button("Back to sign in").click(timeout);
  const grantsBefore = grants;
  await email.fill("unverified@example.invalid");
  await password.fill("fixture-password");
  await button("Sign in").click(timeout);
  await wait(page.getByText(/Verify your email address in Sneat/));
  assert.equal(grants, grantsBefore);
  failLoad = true;
  await email.fill("person@example.invalid");
  await password.fill("fixture-password");
  await button("Sign in").click(timeout);
  await active(button("Retry loading access settings"));
  await button("Retry loading access settings").click(timeout);
  await wait(page.getByText("person@example.invalid"));
  for (const label of ["Default Space · Personal · Self", "Debtus · Read & record", "Contacts · Read & edit",
    "Calendar · View & edit calendar", "Budget · Read summaries"]) {
    await wait(page.getByText(new RegExp(label)));
  }
  await noOverflow(page.locator("html"));
  const saved = posted;
  await page.goto("https://sneat.fixture/mcp/authorize?state=synthetic&scope=read");
  await button("Sign in with Google").click(timeout);
  await wait(radio("General access", "No access"));
  assert.equal(await page.getByRole("radio", { name: "Read & write", exact: true }).count(), 0);
  assert.equal(await page.getByRole("radio", { name: "Read & edit", exact: true }).count(), 0);
  assert.equal(await page.getByRole("radio", { name: "No access", checked: true }).count(), 8);
  assert.equal(await defaultSpace.isDisabled(), true);
  assert.equal(await approve.isDisabled(), true);
  await radio("General access", "Read only").check(timeout);
  assert.equal(await defaultSpace.inputValue(), "family");
  await radio("General access", "Read only", "Family · Other home").check(timeout);
  assert.equal(await defaultSpace.inputValue(), "");
  await wait(page.getByText(/the assistant will ask which Space to use/));
  await defaultSpace.selectOption("family2");
  assert.equal(await defaultSpace.inputValue(), "family2");
  await noOverflow(page.locator("html"));
  rejectConsent = true;
  await approve.click(timeout);
  await wait(page.getByText(/Space access changed while you were reviewing/));
  assert.equal(await approve.count(), 0);
  await active(button("Retry loading access settings"));
  await button("Retry loading access settings").click(timeout);
  await wait(radio("General access", "No access"));
  assert.equal(await approve.isDisabled(), true);
  await button("Cancel").click(timeout);
  await wait(page.getByText("Fixture cancelled"));
  assert.equal(posted, saved);
  assert.deepEqual(errors, []);
  await page.close();
  console.log(`Consent ${width}px: shared sign-in, late popup cleanup, account switch, email verification, password reset and retry, reviewed default Space and permissions, no overflow.`);
}

(async () => {
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_EXECUTABLE || undefined });
  try {
    for (const width of [320, 960]) {
      await testContacts(browser, width);
      await testCalendar(browser, width);
      await testConsent(browser, width);
    }
  } finally {
    await browser.close();
  }
})().catch((err) => { console.error(err); process.exitCode = 1; });
