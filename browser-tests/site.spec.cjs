const { test, expect } = require("@playwright/test");
const { createHash } = require("node:crypto");
const { readFile } = require("node:fs/promises");
const { gunzipSync, gzipSync } = require("node:zlib");
const { execFileSync } = require("node:child_process");
const { writeFile } = require("node:fs/promises");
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
    ["/explorer", "Merkle batch explorer."],
    ["/statistics", "Service statistics."],
    ["/documentation", "Documentation"],
  ]) {
    await page.goto(path);
    await expect(
      page.getByRole("heading", { name: heading, exact: true }),
    ).toBeVisible();
  }
});
test("salted proof file verifies text, file and hash independently", async ({
  page,
}, info) => {
  const explorerPage = await page.context().newPage();
  await explorerPage.goto("/explorer");
  await expect(explorerPage.getByText("No retained Merkle batches.")).toBeVisible();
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
  const btn = page.getByRole("button", { name: "Download proof file" });
  await expect(btn).toBeVisible({ timeout: 135000 });
  const download = page.waitForEvent("download");
  await btn.click();
  const dl = await download;
  const file = await dl.path();
  expect(dl.suggestedFilename()).toMatch(/\.txt$/);
  const bytes = await readFile(file);
  const lines = bytes.toString().trimEnd().split("\n");
  expect(lines.shift()).toBe("--- BEGIN BLOCKTSA PROOF ---");
  expect(lines.pop()).toBe("--- END BLOCKTSA PROOF ---");
  expect(lines.slice(0,-1).every(line => line.length === 80)).toBe(true);
  expect(lines.at(-1).length).toBeLessThanOrEqual(80);
  const p = JSON.parse(gunzipSync(Buffer.from(lines.join(""), "base64")));
  expect(p.commitmentAlgorithm).toBe("blocktsa-merkle-sha512-v1");
  expect(p.merkleProof).toEqual([]);
  expect(p.chain).toBe("local");
  expect(p.chainId).toBe(1337);
  expect(p.contract).toMatch(/^0x[0-9a-f]{40}$/i);
  expect(p.salt).toMatch(/^[0-9a-f]{64}$/);
  expect(p.hashing).toBe("blocktsa-salted-v1");
  const hash = createHash("sha512")
    .update(Buffer.from("BlockTSA:salted:v1\0"))
    .update(Buffer.from(p.salt, "hex"))
    .update("browser proof vector")
    .digest("hex");
  expect(requests).toEqual([
    { url: "http://127.0.0.1:18931/submit/0x" + hash, body: null },
  ]);
  expect(p.documentHash).toBe("0x" + hash);
  expect(p.merkleRoot).toBe("0x" + createHash("sha512").update(Buffer.from("0002" + hash, "hex")).digest("hex"));
  const card = explorerPage.locator("#list article").first();
  await expect(card.locator(".status")).toHaveText("finalized", {timeout: 60000});
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await explorerPage.bringToFront();
  for (const [label, value] of [["Merkle root", p.merkleRoot], ["transaction ID", p.transaction]]) {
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
  await page.getByLabel("Proof file", {exact:true}).setInputFiles(file);
  await expect(page.getByRole("status")).toContainText("loaded");
  await page.locator("summary").click();
  await page.getByLabel("RPC endpoint").fill("http://127.0.0.1:18932");
  await page.getByRole("button", { name: "Verify proof" }).click();
  await expect(page.getByRole("status")).toContainText("Finalized");
  await expect(page.locator(".steps .passed")).toHaveCount(6);
  await page.getByLabel("Original text").fill("changed");
  await page.getByRole("button", { name: "Verify proof" }).click();
  await expect(page.getByRole("status")).toContainText("differs from the proof");
  await page.getByRole("button", {name:"File",exact:true}).click();
  await page.getByLabel("Original document").setInputFiles({name:"original.txt",mimeType:"text/plain",buffer:Buffer.from("browser proof vector")});
  await page.getByRole("button", {name:"Verify proof"}).click();
  await expect(page.getByRole("status")).toContainText("Finalized");
  await page.getByRole("button", {name:"Hash",exact:true}).click();
  const field = page.getByLabel("Document hash");
  await expect(field).toHaveValue(p.documentHash);
  await field.fill("0x"+"01".repeat(32));
  const upload = {name:"saved.txt",mimeType:"text/plain",buffer:bytes};
  await page.getByLabel("Proof file",{exact:true}).setInputFiles(upload);
  await expect(page.getByRole("status")).toContainText("loaded");
  await expect(field).toHaveValue("0x"+"01".repeat(32));
  await field.fill("");
  await page.getByLabel("Proof file",{exact:true}).setInputFiles(upload);
  await expect(field).toHaveValue(p.documentHash);
  // A safe receipt is usable before the finalized head reaches it.
  await page.route("http://127.0.0.1:18932", async route => {
    const call=route.request().postDataJSON();
    if(call.method==="eth_getBlockByNumber" && call.params[0]==="finalized")
      return route.fulfill({json:{jsonrpc:"2.0",id:call.id,result:{number:"0x0"}}});
    return route.continue();
  });
  await page.getByRole("button", {name:"Verify proof"}).click();
  await expect(page.getByRole("status")).toContainText("Safe on-chain");
  await expect(page.locator("#result time")).toContainText("UTC");
  await page.locator("#result").screenshot({ path: info.outputPath("verify-result.png") });
  const bad={...p,merkleRoot:"0x"+"0".repeat(128)};
  const wrapped=gzipSync(JSON.stringify(bad)).toString("base64").match(/.{1,80}/g);
  await page.getByLabel("Proof file",{exact:true}).setInputFiles({...upload,buffer:Buffer.from(["--- BEGIN BLOCKTSA PROOF ---",...wrapped,"--- END BLOCKTSA PROOF ---",""].join("\n"))});
  await expect(page.getByRole("status")).toContainText("Merkle root mismatch");
  await expect(page.getByRole("button",{name:"Verify proof"})).toBeDisabled();
  const original=info.outputPath("original.txt");
  await writeFile(original,"browser proof vector");
  const cli=execFileSync("go",["run",".","verify",original,"--proof",file,"--chain","local","--chain-id","1337","--contract",p.contract,"--rpc","http://127.0.0.1:18932"],{encoding:"utf8"});
  expect(cli).toContain("finalized");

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
  expect(guides).toHaveLength(8);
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

test("statistics and retained batch cards work with JavaScript disabled", async ({ browser }, info) => {
  const context = await browser.newContext({javaScriptEnabled: false, extraHTTPHeaders: {"X-Forwarded-For": "192.0.2.7"}});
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
    const batch = page.locator(".batch-card").first();
    await expect(batch.getByRole("heading")).toContainText("Merkle batch");
    await expect(batch.getByText("Block number", {exact: true})).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await batch.screenshot({path: info.outputPath("batch-" + width + ".png")});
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

test("timestamp counts down through inclusion and unlocks the proof at safe", async ({page}, info) => {
  const h="0x"+"12".repeat(32);
  const merkleRoot="0x"+createHash("sha512").update(Buffer.from("0001"+h.slice(2),"hex")).digest("hex");
  const t=new Date("2026-01-01T00:00:25Z");
  const record={id:1,network:"base",chainId:8453,contract:"0x"+"ab".repeat(20),transaction:"0x"+"cd".repeat(32),merkleRoot,blockHash:"0x"+"ef".repeat(32),blockNumber:4,logIndex:0,timestamp:"2026-01-01T00:00:25Z",finalized:false,leafCount:1};
  const {chainId,contract,transaction,blockHash,blockNumber,logIndex,timestamp,leafCount}=record;
  const proofJSON={version:1,commitmentAlgorithm:"blocktsa-merkle-sha512-v1",documentHash:h,hashAlgorithm:"sha256",chain:"base",merkleRoot,leafCount,leafIndex:0,merkleProof:[],chainId,contract,transaction,blockHash,blockNumber,logIndex,timestamp};
  await page.clock.install({time:t});
  const reply=(route,obj)=>route.fulfill({headers:{"Content-Type":"application/json","Date":t.toUTCString()},body:JSON.stringify(obj)});
  await page.route("**/stats",route=>reply(route,{anchoring:"active"}));
  await page.route("**/submit/*",route=>reply(route,{status:"pending",batches:[],nextBatchAt:"2026-01-01T00:01:00Z"}));
  let status="included";
  await page.route("**/status",route=>reply(route,{status,batches:[{...record,status}]}));
  await page.route("**/proof?batch=1",route=>reply(route,proofJSON));
  await page.goto("/");
  await page.getByRole("button",{name:"Hash",exact:true}).click();
  await page.getByLabel("Document hash").fill(h);
  await page.getByRole("button",{name:"Create timestamp"}).click();
  await expect(page.getByRole("timer")).toContainText("Minute closes in 0:");
  await expect(page.getByRole("button",{name:"Download proof file"})).toHaveCount(0);
  await page.clock.fastForward(12010);
  await expect(page.getByRole("timer")).toContainText("Next confirmation check in");
  await expect(page.getByRole("button",{name:"Download proof file"})).toHaveCount(0);
  status="safe";
  await page.clock.fastForward(12010);
  const proof=page.getByRole("button",{name:"Download proof file"});
  await expect(proof).toBeVisible();
  await expect(page.getByRole("status").getByRole("heading", { name: "Safe on-chain" })).toBeVisible();
  await expect(page.getByRole("term").filter({ hasText: "Document hash" })).toBeVisible();
  await expect(page.getByRole("term").filter({ hasText: "Transaction" })).toBeVisible();
  await expect(page.getByRole("timer")).toBeHidden();
  const outcome = page.locator("#submissionResult");
  await expect(outcome.getByRole("button", { name: "Copy full document hash" })).toBeVisible();
  for (const [width, scheme] of [[1280, "light"], [390, "dark"]]) {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ colorScheme: scheme });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await outcome.screenshot({path: info.outputPath(`timestamp-result-${scheme}.png`)});
  }
  const downloaded=page.waitForEvent("download");
  await proof.click();
  const body=(await readFile(await (await downloaded).path(),"utf8")).trim().split("\n").slice(1,-1).join("");
  const p=JSON.parse(gunzipSync(Buffer.from(body,"base64")));
  expect(p.documentHash).toBe(h);
  expect(p.salt).toBeUndefined();
  expect(p.hashAlgorithm).toBe("sha256");
});

test("voluntary sponsorship on desktop and mobile", async ({ page }, info) => {
  await page.goto("/statistics");
  const supportLink = page.getByRole("link", { name: "Support BlockTSA" });
  await expect(supportLink).toHaveAttribute("href", "/sponsor");
  await supportLink.click();
  const options = page.getByRole("table", { name: "Suggested contributions" });
  const monthlyAndOneTime = [
    ["Supporter", "$1", "$12"],
    ["Contributor", "$5", "$60"],
    ["Patron", "$10", "$120"],
    ["Corporate Sponsor", "$50", "$600"],
    ["Infrastructure Sponsor", "$100", "$1,200"],
  ];
  for (const [tier, monthly, once] of monthlyAndOneTime) {
    const row = options.getByRole("row").filter({ has: page.getByRole("rowheader", { name: tier, exact: true }) });
    await expect(row.getByRole("cell")).toHaveText([monthly, once]);
  }
  await expect(page.getByRole("link", { name: "Sponsor on GitHub" })).toHaveAttribute(
    "href", "https://github.com/sponsors/grexie?metadata_project=blocktsa",
  );

  for (const width of [320, 390, 761, 841, 1360]) {
    await page.setViewportSize({ width, height: 900 });
    for (const theme of ["light", "dark"]) {
      await page.emulateMedia({ colorScheme: theme });
      await expect(page.locator("html")).toHaveCSS("color-scheme", theme);
      await expect(page.getByRole("heading", { name: "Help keep BlockTSA free." })).toBeVisible();
      const navLink = page.getByRole("navigation").getByRole("link", { name: "Sponsor" });
      await expect(navLink).toHaveAttribute("aria-current", "page");
      await expect(navLink).toBeInViewport();
      await expect(page.getByRole("contentinfo").getByRole("link", { name: "Sponsor" })).toHaveAttribute("href", "/sponsor");
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      await page.screenshot({ path: info.outputPath(`sponsor-${width}-${theme}.png`), fullPage: true });
    }
  }
});
