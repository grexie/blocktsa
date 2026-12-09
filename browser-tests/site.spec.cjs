const { test, expect } = require("@playwright/test");
const { createHash } = require("node:crypto");
const { readFile } = require("node:fs/promises");
const { unzipSync } = require("fflate");
test("responsive pages and themes", async ({ page }, info) => {
  for (const [name, width, height] of [
    ["desktop", 1360, 900],
    ["mobile", 390, 844],
  ]) {
    await page.setViewportSize({ width, height });
    await page.emulateMedia({ colorScheme: "light" });
    await page.goto("/");
    await expect(
      page.getByRole("heading", { name: "Timestamp a document" }),
    ).toBeVisible();
    for (const theme of ["light", "dark"]) {
      if (theme === "dark")
        await page.getByRole("button", { name: "Switch color theme" }).click();
      await expect(page.locator("html")).toHaveCSS("color-scheme", theme);
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
      await page.screenshot({
        path: info.outputPath(name + "-" + theme + ".png"),
        fullPage: true,
        timeout: 15000,
      });
    }
    await page.getByRole("button", { name: "Switch color theme" }).click();
  }
  for (const [path, heading] of [
    ["/verify", "Verify a proof."],
    ["/explorer", "Manifest explorer."],
    ["/statistics", "Service statistics."],
    ["/documentation", "Documentation"],
  ]) {
    await page.goto(path);
    await expect(
      page.getByRole("heading", { name: heading, exact: true }),
    ).toBeVisible();
  }
});
test("salted document to independent finalized ZIP verification", async ({
  page,
}) => {
  const explorerPage = await page.context().newPage();
  await explorerPage.goto("/explorer");
  await expect(explorerPage.getByText("No retained manifests.")).toBeVisible();
  const requests = [];
  page.on("request", (r) => {
    if (r.url().includes("/submit/"))
      requests.push({ url: r.url(), body: r.postData() });
  });
  await page.goto("/");
  await page.getByRole("button", { name: "Text", exact: true }).click();
  await page.getByLabel("Original text").fill("browser proof vector");
  await page.getByText("Hashing options", { exact: true }).click();
  await page.getByLabel("Private salted hash").check();
  await page.getByRole("button", { name: "Create timestamp" }).click();
  const btn = page.getByRole("button", { name: "Download proof ZIP" });
  await expect(btn).toBeVisible({ timeout: 135000 });
  const download = page.waitForEvent("download");
  await btn.click();
  const dl = await download;
  const file = await dl.path();
  const zip = unzipSync(await readFile(file));
  expect(Object.keys(zip).sort()).toEqual([
    "README.txt",
    "manifest.txt",
    "proof.json",
  ]);
  const p = JSON.parse(Buffer.from(zip["proof.json"]).toString());
  const hash = createHash("sha512")
    .update(Buffer.from("BlockTSA:salted:v1\0"))
    .update(Buffer.from(p.salt, "hex"))
    .update("browser proof vector")
    .digest("hex");
  expect(requests).toEqual([
    { url: "http://127.0.0.1:18931/submit/0x" + hash, body: null },
  ]);
  expect(p.documentHash).toBe("0x" + hash);
  const card = explorerPage.locator("#list article").first();
  await expect(card.locator(".status")).toHaveText("finalized");
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await explorerPage.bringToFront();
  for (const [label, value] of [["SHA-512 hash", p.digest], ["transaction ID", p.transaction]]) {
    const short = "0x" + value.slice(2, 8).toUpperCase() + "..." + value.slice(-6).toUpperCase();
    await expect(card.getByText(short, {exact: true})).toBeVisible();
    const button = card.getByRole("button", {name: "Copy full " + label});
    await expect(button.locator("svg")).toBeVisible();
    await button.click();
    expect(await explorerPage.evaluate(() => navigator.clipboard.readText())).toBe(value);
  }
  await explorerPage.close();
  await page.bringToFront();
  await page.goto("/verify");
  await page.getByRole("button", { name: "Text", exact: true }).click();
  await page.getByLabel("Original text").fill("browser proof vector");
  await page.getByLabel("Proof ZIP or manifest").setInputFiles(file);
  await expect(page.getByRole("status")).toContainText("loaded");
  await page.locator("summary").click();
  await page.getByLabel("RPC endpoint").fill("http://127.0.0.1:18932");
  await page.getByRole("button", { name: "Verify proof" }).click();
  await expect(page.getByRole("status")).toContainText("Finalized");
  await expect(page.locator(".steps .passed")).toHaveCount(6);
  await page.getByLabel("Original text").fill("changed");
  await page.getByRole("button", { name: "Verify proof" }).click();
  await expect(page.getByRole("status")).toContainText("absent");
});
test("bounded large-file hashing agrees with Node SHA-256", async ({
  page,
}) => {
  const data = Buffer.alloc(5 * 1024 * 1024, 42),
    expected = createHash("sha256").update(data).digest("hex");
  await page.goto("/");
  await page
    .getByLabel("Original document")
    .setInputFiles({
      name: "large.bin",
      mimeType: "application/octet-stream",
      buffer: data,
    });
  await page.getByText("Hashing options", { exact: true }).click();
  await page.getByLabel("Hash algorithm").selectOption("sha256");
  const r = page.waitForRequest(
    (r) => r.method() === "POST" && r.url().includes("/submit/"),
  );
  await page.getByRole("button", { name: "Create timestamp" }).click();
  expect((await r).url()).toBe("http://127.0.0.1:18931/submit/0x" + expected);
});

test("documentation guides render without JavaScript", async ({ browser }, info) => {
  const page = await browser.newPage({ javaScriptEnabled: false, viewport: { width: 390, height: 844 } });
  await page.goto("http://127.0.0.1:18931/documentation");
  const guides = await page.locator("main article a").evaluateAll(links => links.map(link => [link.href, link.textContent]));
  expect(guides).toHaveLength(7);
  for (const [url, title] of guides) {
    const response = await page.goto(url);
    expect(response.headers()["content-type"]).toMatch(/^text\/html/);
    await expect(page.getByRole("heading", { name: title, exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  }
  await page.goto("http://127.0.0.1:18931/docs/api.md");
  await expect(page.locator("article table")).toBeVisible();
  await expect(page.getByRole("heading", {name: "Bash and curl"})).toBeVisible();
  await page.screenshot({path: info.outputPath("mobile-api.png")});
  await page.setViewportSize({width: 1360, height: 900});
  await page.emulateMedia({colorScheme:"dark"});
  await page.screenshot({path: info.outputPath("desktop-dark-api.png")});
  expect((await page.request.get("http://127.0.0.1:18931/SKILL.md")).headers()["content-type"]).toContain("text/markdown");
  expect((await page.request.get("http://127.0.0.1:18931/openapi.json")).headers()["content-type"]).toContain("application/json");
  await page.close();
});

test("an open statistics page receives a submission and reconnects", async ({ page }) => {
  const snapshotReads = [];
  page.on("request", r => {
    if (new URL(r.url()).pathname === "/stats") snapshotReads.push(r.url());
  });
  await page.goto("/statistics");
  const count = page.locator("#metric-accepted");
  await expect(page.getByRole("status")).toHaveText("Live updates connected");
  for (const period of ["daily", "monthly", "annual"]) {
    await expect(page.locator("#metric-" + period + "Eth")).toHaveText(/^\d+\.\d{9}$/);
  }
  const before = Number((await count.textContent()).replaceAll(",", ""));
  const hash = createHash("sha256").update("statistics browser test").digest("hex");
  const submitted = await page.request.post("/submit/0x" + hash);
  expect(submitted.status()).toBe(202);
  await expect(count).toHaveText((before + 1).toLocaleString());
  const uptime = page.locator("#metric-uptimeSeconds");
  const firstTime = await uptime.textContent();
  await expect(uptime).not.toHaveText(firstTime);
  // Safari and Chromium can restore an open page from the back-forward cache.
  await page.evaluate(() => {
    window.dispatchEvent(new PageTransitionEvent("pagehide", {persisted:true}));
    window.dispatchEvent(new PageTransitionEvent("pageshow", {persisted:true}));
  });
  const restoredTime = await uptime.textContent();
  await expect(uptime).not.toHaveText(restoredTime);
  expect(snapshotReads).toEqual([]);
});

test("statistics and retained manifest cards work with JavaScript disabled", async ({ browser }, info) => {
  const context = await browser.newContext({javaScriptEnabled: false});
  const page = await context.newPage();
  const events = [];
  page.on("request", r => { if (new URL(r.url()).pathname.endsWith("/events")) events.push(r.url()); });
  const origin = "http://127.0.0.1:18931";
  const costs = await (await page.request.get(origin + "/stats")).json();
  if (!costs.recentCosts.length) {
    const hash = createHash("sha512").update("server-rendered card fixture").digest("hex");
    expect((await page.request.post(origin + "/submit/0x" + hash)).ok()).toBe(true);
    await expect.poll(async () => (await (await page.request.get(origin + "/stats")).json()).recentCosts.length,
      {timeout: 110000, intervals: [10000]}).toBeGreaterThan(0);
  }
  for (const width of [390, 1280]) {
    await page.setViewportSize({width, height: 900});
    await page.goto("http://127.0.0.1:18931/explorer");
    const manifest = page.locator(".manifest-card").first();
    await expect(manifest.getByRole("heading")).toContainText("Manifest");
    await expect(manifest.getByRole("link", {name: "Download manifest"})).toHaveAttribute("href", /^\/0x[0-9a-f]{128}\/manifest$/);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await manifest.screenshot({path: info.outputPath("manifest-" + width + ".png")});
    await page.goto("http://127.0.0.1:18931/statistics");
    await expect(page.locator("#metric-dailyEth")).toHaveText(/^\d+\.\d{9}$/);
    const fee = page.locator("#costs .fee-card").first();
    await expect(fee.locator(".fee-amount")).toContainText("ETH");
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await fee.screenshot({path: info.outputPath("fee-" + width + ".png")});
  }
  expect(events).toEqual([]);
  await context.close();
});
