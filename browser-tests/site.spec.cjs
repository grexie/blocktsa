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
    ["/documentation", "Documentation."],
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
