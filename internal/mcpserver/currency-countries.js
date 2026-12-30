function populateCurrencyCountries(select) {
  const display = new Intl.DisplayNames(["en"], { type: "region", fallback: "none" });
  const labels = new Map(), letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";
  for (const first of letters) for (const second of letters) {
    const code = first + second;
    if (["EU", "EZ", "QO", "UN", "XA", "XB", "ZZ"].includes(code)) continue;
    if (new Intl.Locale("und-" + code).region !== code) continue;
    const label = display.of(code);
    if (label && label !== code && !labels.has(label)) labels.set(label, code);
  }
  select.replaceChildren(new Option("Choose a country", ""), ...[...labels].sort(([a], [b]) =>
    a.localeCompare(b, "en")).map(([label, code]) => new Option(label, code)));
}
