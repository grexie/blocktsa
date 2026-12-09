import {
  hex,
  raw,
  alg,
  normalize,
  hashSource,
  membership,
  makeBundle,
  openBundle,
  chainVerify,
} from "./proof.js";
const $ = (s) => document.querySelector(s),
  main = $("#main"),
  path = location.pathname;
for (const a of document.querySelectorAll("nav a"))
  if (a.pathname === path) a.setAttribute("aria-current", "page");
try {
  const theme = localStorage.getItem("theme");
  if (theme) document.documentElement.dataset.theme = theme;
} catch {}
$("#theme").onclick = () => {
  const v =
    getComputedStyle(document.documentElement).colorScheme === "dark"
      ? "light"
      : "dark";
  document.documentElement.dataset.theme = v;
  try {
    localStorage.setItem("theme", v);
  } catch {}
};
const escapeText = (v) =>
  String(v ?? "").replace(
    /[&<>"']/g,
    (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[
        c
      ],
  );
async function api(url, options) {
  const res = await fetch(url, options);
  if (!res.ok) {
    const m = await res.json().catch(() => ({}));
    throw Error(m.error || "HTTP " + res.status);
  }
  return res;
}
function download(name, bytes, type) {
  const url = URL.createObjectURL(new Blob([bytes], { type })),
    a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 2000);
}
function explorer(m) {
  const root = {
    8453: "https://basescan.org",
    84532: "https://sepolia.basescan.org",
  }[m.chainId];
  return root && /^0x[0-9a-f]{64}$/i.test(m.transaction || "")
    ? root + "/tx/" + m.transaction
    : null;
}
function sourceUI() {
  return '<div class="tabs" aria-label="Input type"><button data-mode="file" aria-pressed="true">File</button><button data-mode="text" aria-pressed="false">Text</button><button data-mode="hash" aria-pressed="false">Hash</button></div><div class="source" id="source"></div>';
}
let mode = "file",
  chosen;
function installSource(onMode = () => {}) {
  function select(m) {
    mode = m;
    chosen = null;
    for (const b of document.querySelectorAll("[data-mode]"))
      b.setAttribute("aria-pressed", String(m === b.dataset.mode));
    $("#source").innerHTML =
      m === "file"
        ? '<label class="drop"><img src="/document.svg" alt="" width="85" height="74"><strong id="filename">Drop your document here</strong><span class="browse">or choose a file</span><input type="file" id="doc" aria-label="Original document"></label>'
        : m === "text"
          ? '<label class="field">Original text<textarea id="text" placeholder="Enter text exactly as it should be timestamped"></textarea></label>'
          : '<label class="field">Document hash<input id="hash" type="text" spellcheck="false" placeholder="0x…"></label>';
    if (m === "file") {
      const input = $("#doc"),
        drop = $(".drop");
      const set = (f) => {
        if (f) {
          chosen = f;
          $("#filename").textContent = f.name;
          $(".browse").textContent = "Choose a different file";
        }
      };
      input.onchange = () => set(input.files[0]);
      drop.ondragover = (e) => {
        e.preventDefault();
        drop.classList.add("drag");
      };
      drop.ondragleave = () => drop.classList.remove("drag");
      drop.ondrop = (e) => {
        e.preventDefault();
        drop.classList.remove("drag");
        set(e.dataTransfer.files[0]);
      };
    }
    onMode(m);
  }
  for (const b of document.querySelectorAll("[data-mode]"))
    b.onclick = () => select(b.dataset.mode);
  select("file");
}
async function selectedHash(a, salt) {
  if (mode === "hash") return normalize($("#hash").value);
  if (mode === "file" && !chosen) throw Error("Choose a file first.");
  return hashSource(mode === "text" ? $("#text").value : chosen, a, salt);
}
const algorithms =
  '<select id="algorithm" aria-label="Hash algorithm"><option value="sha512">SHA-512</option><option value="sha256">SHA-256</option></select>';
async function timestamp() {
  main.classList.add("home");
  main.innerHTML =
    '<section class="heading"><h1>Timestamp a document</h1><p>Get a proof you can keep and verify yourself. Start with a file, some text, or a hash you already have.</p></section><p id="serviceNotice" class="notice hint" hidden></p><section class="card tool" aria-label="Create a timestamp">' +
    sourceUI() +
    '<details class="settings" id="options"><summary>Hashing options</summary><div class="options"><label class="field">Algorithm ' +
    algorithms +
    '</label><label class="check"><input type="checkbox" id="private"> Private salted hash</label></div><p class="hint">A random salt makes predictable documents harder to guess.</p></details><p class="note" id="warning" hidden>Save your salt. You need it to verify this document.</p><div class="actionbar"><span class="privacy"><svg aria-hidden="true" width="14" height="16" viewBox="0 0 16 18" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="3" y="7" width="10" height="8" rx="2"/><path d="M5 7V5a3 3 0 0 1 6 0v2"/></svg>Only the hash leaves your device.</span><button class="primary" id="submit">Create timestamp</button></div><div class="result" id="result" role="status"></div><div class="actions" id="links"></div></section><section class="terminal"><div class="terminal-head"><h2>From the terminal</h2><select id="syntax" aria-label="Command format"><option>CLI</option><option>curl</option></select></div><div class="command"><code id="snippet"></code><button class="copy" id="copy">Copy</button></div><div class="terminal-links"><a href="/documentation">Developer docs</a><a href="/SKILL.md">Agent skill</a></div></section>';
  const snippet = $("#snippet");
  function command() {
    snippet.textContent =
      $("#syntax").value === "CLI"
        ? "blocktsa submit document.pdf" +
          (location.origin === "https://blocktsa.com"
            ? ""
            : " --service " + location.origin)
        : 'HASH=0x$(openssl dgst -sha512 -r document.pdf | cut -d" " -f1)\ncurl -X POST "' +
          location.origin +
          '/submit/$HASH"';
    $("#copy").textContent = "Copy";
  }
  command();
  $("#syntax").onchange = command;
  $("#copy").onclick = async () => {
    try {
      await navigator.clipboard.writeText(snippet.textContent);
      $("#copy").textContent = "Copied";
    } catch {
      const r = document.createRange();
      r.selectNodeContents(snippet);
      const sel = getSelection();
      sel.removeAllRanges();
      sel.addRange(r);
      $("#copy").textContent = "Selected";
    }
  };
  api("/stats")
    .then((r) => r.json())
    .then((v) => {
      if (v.anchoring === "paused") {
        const n = $("#serviceNotice");
        n.textContent =
          "Blockchain anchoring is paused. You can submit a hash now and check back for its proof.";
        n.hidden = false;
      }
    })
    .catch(() => {});
  installSource((m) => {
    $("#options").hidden = m === "hash";
    $("#warning").hidden = m === "hash" || !$("#private").checked;
  });
  $("#private").onchange = () =>
    ($("#warning").hidden = !$("#private").checked);
  let timer,
    generation = 0;
  $("#submit").onclick = async () => {
    clearTimeout(timer);
    const gen = ++generation;
    $("#links").replaceChildren();
    const out = $("#result"),
      btn = $("#submit");
    btn.disabled = true;
    let salt = null;
    try {
      const a = $("#algorithm").value;
      if (mode !== "hash" && $("#private").checked)
        salt = crypto.getRandomValues(new Uint8Array(32));
      out.textContent = "Calculating hash…";
      const h = await selectedHash(a, salt);
      const privateData = salt
        ? { salt: hex(salt), hashing: "blocktsa-salted-v1" }
        : {};
      if (salt) {
        const save = document.createElement("button");
        save.className = "secondary";
        save.textContent = "Save salt";
        save.onclick = () =>
          download("blocktsa-salt.txt", hex(salt) + "\n", "text/plain");
        $("#links").append(save);
      }
      const status = await (
        await api("/submit/" + h, { method: "POST" })
      ).json();
      const receiptLink = document.createElement("a");
      receiptLink.href = "/" + h + "/status?kind=document";
      receiptLink.textContent = "View submission status";
      receiptLink.className = "actionlink";
      $("#links").append(receiptLink);
      async function show(st) {
        if (gen !== generation) return;
        out.textContent =
          ({
            pending: "Received. Waiting for the minute to close.",
            batched: "Batched. Waiting for the blockchain transaction.",
            broadcast: "Transaction sent. Waiting for inclusion.",
            included: "Included in a block. Waiting for finality.",
            safe: "Safe on-chain. Waiting for finality.",
            finalized: "Finalized. Your proof is ready to download.",
            retrying: "Queued for another anchoring attempt.",
          }[st.status] || st.status) +
          " " +
          h;
        const m = st.status === "pending" ? null : st.manifests[0];
        if (m?.finalized) {
          const proof = {
            ...m,
            documentHash: h,
            hashAlgorithm: alg(h),
            ...privateData,
          };
          const link = document.createElement("a");
          link.textContent = "Manifest";
          link.href = "/" + normalize(m.digest) + "/manifest";
          link.className = "actionlink";
          const bundle = document.createElement("button");
          bundle.className = "primary";
          bundle.textContent = "Download proof ZIP";
          bundle.onclick = async () => {
            try {
              const data = new Uint8Array(
                await (await api(link.href)).arrayBuffer(),
              );
              membership(data, h);
              if ((await hashSource(new Blob([data]), "sha512")) !== m.digest)
                throw Error("Manifest digest mismatch.");
              download(
                "blocktsa-proof.zip",
                makeBundle(data, proof),
                "application/zip",
              );
            } catch (e) {
              out.textContent = e.message;
            }
          };
          $("#links").append(link, bundle);
          const url = explorer(m);
          if (url) {
            const a = document.createElement("a");
            a.href = url;
            a.textContent = "Transaction ↗";
            $("#links").append(a);
          }
          return;
        }
        timer = setTimeout(async () => {
          try {
            await show(
              await (await api("/" + h + "/status?kind=document")).json(),
            );
          } catch (e) {
            if (gen === generation) {
              out.textContent = e.message + " · Checking again.";
              timer = setTimeout(() => show(st), 8000);
            }
          }
        }, 12000);
      }
      await show(status);
    } catch (e) {
      out.textContent = e.message;
    } finally {
      btn.disabled = false;
    }
  };
}
async function verify() {
  main.innerHTML =
    '<h1 class="page">Verify a proof.</h1><p class="intro">Check your document, manifest and blockchain record independently.</p><div class="work"><section class="card"><h2>Original document</h2>' +
    sourceUI() +
    '<label class="field">Hash algorithm' +
    algorithms +
    '</label><label class="field">Proof ZIP or manifest<input type="file" id="proofFile"></label><details id="settings"><summary>Blockchain and hashing settings</summary><label class="field">RPC endpoint<input type="url" id="rpc" value="https://mainnet.base.org"></label><label class="field">Chain ID<input type="text" id="chain" value="8453"></label><label class="field">Contract address<input type="text" id="address" placeholder="0x…"></label><label class="field">Transaction hash<input type="text" id="transaction" placeholder="0x…"></label><label class="field">Private salt (hex, if used)<input type="text" id="salt"></label></details><button class="primary" id="check">Verify proof →</button><div class="result" id="result" role="status"></div></section><aside class="aside"><h2>Verification steps</h2><ol class="steps">' +
    [
      "Document hash calculated",
      "Hash found in manifest",
      "Manifest SHA-512 calculated",
      "Blockchain commitment matches",
      "Transaction inclusion verified",
      "Blockchain finality verified",
    ]
      .map((x) => "<li>" + x + "</li>")
      .join("") +
    '</ol><div class="fact"><h3>What the evidence establishes</h3><p>A matching finalized commitment supports existence by the block timestamp. Authorship, accuracy and the truth of a document require separate evidence.</p></div></aside></div>';
  installSource();
  let loaded;
  $("#proofFile").onchange = async () => {
    loaded = null;
    const f = $("#proofFile").files[0];
    if (!f) return;
    try {
      const sig = new Uint8Array(await f.slice(0, 2).arrayBuffer());
      if (sig[0] === 80 && sig[1] === 75) {
        loaded = await openBundle(f);
        const p = loaded.proof;
        $("#chain").value = p.chainId;
        $("#address").value = p.contract;
        $("#transaction").value = p.transaction;
        $("#algorithm").value = p.hashAlgorithm;
        $("#salt").value = p.salt || "";
        if (p.chainId === 84532) $("#rpc").value = "https://sepolia.base.org";
        $("#result").textContent = "Proof bundle loaded.";
      } else {
        $("#settings").open = true;
        $("#result").textContent =
          "Enter the chain, contract and transaction for this manifest.";
      }
    } catch (e) {
      $("#result").textContent = e.message;
    }
  };
  $("#check").onclick = async () => {
    const btn = $("#check");
    btn.disabled = true;
    const steps = [...document.querySelectorAll(".steps li")];
    for (const s of steps) s.classList.remove("passed");
    const step = (i, time) => {
      steps[i].classList.add("passed");
      if (time) $("#result").textContent = "Included " + time;
    };
    try {
      const f = $("#proofFile").files[0];
      if (!f || f.size > 1500000)
        throw Error("Select a proof ZIP or a manifest under 1.5 MB.");
      const salt = $("#salt").value.trim();
      if (salt && !/^[0-9a-f]{64}$/i.test(salt))
        throw Error("Invalid 32-byte salt.");
      if (loaded?.proof.salt && loaded.proof.hashing !== "blocktsa-salted-v1")
        throw Error("Unknown salting procedure.");
      const h = await selectedHash(
        $("#algorithm").value,
        salt ? raw(salt) : null,
      );
      step(0);
      const data = loaded?.manifest || new Uint8Array(await f.arrayBuffer());
      membership(data, h);
      step(1);
      const d = await hashSource(new Blob([data]), "sha512");
      step(2);
      const p = {
        chainId: $("#chain").value,
        contract: $("#address").value.trim(),
        transaction: $("#transaction").value.trim(),
      };
      if (loaded) {
        const m = loaded.proof;
        if (
          m.digest !== d ||
          m.documentHash !== h ||
          BigInt(m.chainId) !== BigInt(p.chainId) ||
          m.contract.toLowerCase() !== p.contract.toLowerCase() ||
          m.transaction.toLowerCase() !== p.transaction.toLowerCase() ||
          !m.blockHash ||
          m.blockNumber == null ||
          m.logIndex == null ||
          !m.timestamp
        )
          throw Error("Bundle metadata mismatch.");
        Object.assign(p, m);
      }
      const at = await chainVerify($("#rpc").value, p, d, step);
      $("#result").textContent = "Finalized · blockchain time " + at;
    } catch (e) {
      $("#result").textContent = e.message;
    } finally {
      btn.disabled = false;
    }
  };
}
async function list() {
  main.innerHTML =
    '<h1 class="page">Manifest explorer.</h1><p class="intro">Browse retained manifests and their blockchain commitments.</p><div class="list" id="list"></div><div class="pagenav"><button class="secondary" id="prev">Previous</button><button class="secondary" id="next">Next</button></div><p class="note">Anyone can archive public manifests indefinitely. Predictable documents can be guessed from unsalted hashes.</p>';
  let cursors = [0],
    last = 0;
  async function page() {
    const ms = await (
      await api("/manifests?limit=20&before=" + cursors.at(-1))
    ).json();
    $("#list").innerHTML = ms.length
      ? ms
          .map(
            (m) =>
              '<article><div class="row"><strong>Manifest ' +
              escapeText(m.id) +
              '</strong><span class="status">' +
              escapeText(m.status) +
              '</span></div><p class="digest">' +
              escapeText(m.digest) +
              '</p><p class="hint">' +
              escapeText(m.entries) +
              " entries · " +
              escapeText(m.size) +
              " bytes · Block time " +
              escapeText(m.timestamp || "pending") +
              " · Expires " +
              escapeText(m.expiresAt || "after finality") +
              '</p><p class="digest">' +
              escapeText(m.transaction || "Awaiting broadcast") +
              '</p><a href="/' +
              normalize(m.digest) +
              '/manifest">Download manifest ↓</a></article>',
          )
          .join("")
      : '<p class="empty">No retained manifests.</p>';
    last = ms.at(-1)?.id;
    $("#prev").disabled = cursors.length < 2;
    $("#next").disabled = ms.length < 20;
  }
  $("#next").onclick = () => {
    cursors.push(last);
    page().catch(failure);
  };
  $("#prev").onclick = () => {
    cursors.pop();
    page().catch(failure);
  };
  await page();
}
async function statistics() {
  const v = await (await api("/stats")).json();
  main.innerHTML =
    '<h1 class="page">Service statistics.</h1><p class="intro">Observed activity on ' +
    escapeText(v.network) +
    " · chain " +
    escapeText(v.chainId) +
    '</p><section class="metrics">' +
    Object.entries({
      accepted: "Accepted submissions",
      generated: "Generated manifests",
      anchored: "Anchored manifests",
      finalized: "Finalized manifests",
      pending: "Pending submissions",
      averageManifestBytes: "Average manifest bytes",
      databaseBytes: "Database bytes",
      uptimeSeconds: "Uptime (seconds)",
      nextBatchAt: "Next batch (UTC)",
      dailyWei: "Daily spend (wei)",
      monthlyWei: "Monthly spend (wei)",
      annualWei: "Annual spend (wei)",
    })
      .map(
        ([k, label]) =>
          "<article><small>" +
          label +
          "</small><strong>" +
          escapeText(
            typeof v[k] === "number" ? Math.round(v[k]).toLocaleString() : v[k],
          ) +
          "</strong></article>",
      )
      .join("") +
    '</section><h2>Recent transaction costs</h2><div class="list">' +
    (v.recentCosts.length
      ? v.recentCosts
          .map(
            (r) =>
              "<article><p>" +
              escapeText(r.costWei) +
              " wei · " +
              escapeText(r.timestamp) +
              '</p><p class="digest">' +
              escapeText(r.transaction) +
              "</p></article>",
          )
          .join("")
      : '<p class="empty">No finalized transaction costs recorded.</p>') +
    "</div>";
}
function docs() {
  main.innerHTML =
    '<h1 class="page">Documentation.</h1><p class="intro">Implement the protocol, verify an archived proof or operate an independent instance.</p><div class="docs">' +
    [
      [
        "/protocol",
        "Manifest protocol",
        "Canonical bytes, salted hashing, blockchain events and the portable proof format.",
      ],
      [
        "/docs/api.md",
        "API & client examples",
        "Submit and verify with curl, Bash, Go, Python and JavaScript.",
      ],
      [
        "/docs/operations.md",
        "Self-hosting",
        "Configure a wallet, deploy the contract, back up the database and recover the service.",
      ],
      [
        "/docs/architecture.md",
        "Architecture",
        "Durable submissions, nonce recovery, finality and retention.",
      ],
      [
        "/SKILL.md",
        "AI agent skill",
        "Download SKILL.md for automated timestamping and independent proof verification.",
      ],
      [
        "/openapi.json",
        "OpenAPI specification",
        "Machine-readable routes, parameters and response models.",
      ],
      [
        "/contract/BlockTSA.sol",
        "Smart contract",
        "Review the non-upgradeable event-only Solidity contract.",
      ],
    ]
      .map(
        ([href, name, desc]) =>
          '<article class="card"><a href="' +
          href +
          '">' +
          name +
          " ↗</a><p>" +
          desc +
          "</p></article>",
      )
      .join("") +
    "</div>";
}
function failure(e) {
  const p = document.createElement("p");
  p.className = "result";
  p.textContent = e.message;
  main.append(p);
}
Promise.resolve(
  (
    {
      "/": timestamp,
      "/verify": verify,
      "/explorer": list,
      "/statistics": statistics,
      "/documentation": docs,
    }[path] || timestamp
  )(),
).catch(failure);
