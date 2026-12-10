import { enableCopy } from "./copy.js";
import {
  hex,
  raw,
  alg,
  normalize,
  hashSource,
  validateProof,
  makeProofFile,
  readProofInput,
  chainVerify,
} from "./proof.js";
const $ = (s) => document.querySelector(s),
  main = $("#main"),
  path = location.pathname;
for (const a of document.querySelectorAll("nav a"))
  if (a.pathname === path) a.setAttribute("aria-current", "page");
const escapeText = (v) =>
  String(v ?? "").replace(
    /[&<>"']/g,
    (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[
        c
      ],
  );
let serverOffsetMs = 0;
async function api(url, options) {
  const res = await fetch(url, options);
  const serverDate = Date.parse(res.headers.get("Date"));
  if (Number.isFinite(serverDate)) serverOffsetMs = serverDate - Date.now();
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
const copyIcon =
  '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><rect x="8" y="8" width="12" height="13" rx="2"/><path d="M15.5 5.5V5A2 2 0 0 0 13.5 3h-8a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2H6"/></svg>';
function identifier(value, label, link = null) {
  if (!/^0x(?:[a-f0-9]{64}|[a-f0-9]{128})$/i.test(value))
    return escapeText(value);
  const short =
    "0x" +
    value.slice(2, 8).toUpperCase() +
    "..." +
    value.slice(-6).toUpperCase();
  const text = link
    ? '<a href="' +
      escapeText(link) +
      '" title="View transaction on BaseScan">' +
      short +
      "</a>"
    : "<span>" + short + "</span>";
  return (
    '<span class="identifier">' +
    text +
    '<button type="button" class="copy-id" data-value="' +
    value +
    '" aria-label="Copy full ' +
    label +
    '" title="Copy full ' +
    label +
    '">' +
    copyIcon +
    '</button><span class="copy-feedback" aria-live="polite"></span></span>'
  );
}
const confirmations = {
  pending: { title: "Submission received", detail: "Your hash will join the next one-minute batch." },
  batched: { title: "Batch sealed", detail: "Waiting for the blockchain transaction." },
  broadcast: { title: "Transaction sent", detail: "Waiting for the transaction to appear in a block." },
  included: { title: "Included on-chain", detail: "Waiting for the block to become safe." },
  safe: { title: "Safe on-chain", detail: "Your proof is ready to download.", tone: "confirmed" },
  finalized: { title: "Finalized on-chain", detail: "Your proof is ready to download.", tone: "confirmed" },
  retrying: { title: "Anchor queued for retry", detail: "BlockTSA will try again." },
};

function resultMessage(target, { title, detail, tone = "pending" }) {
  const summary = document.createElement("div");
  summary.className = "outcome-summary";
  summary.dataset.tone = tone;
  const text = document.createElement("div");
  const heading = document.createElement("h3");
  heading.textContent = title;
  text.append(heading);
  if (detail) {
    const message = document.createElement("p");
    message.textContent = detail;
    text.append(message);
  }
  summary.append(text);
  target.replaceChildren(summary);
}

function resultBlockTime(target, stamp) {
  const time = new Date(stamp);
  const label = document.createElement("dt");
  label.textContent = "Block time";
  const value = document.createElement("dd");
  const formatted = document.createElement("time");
  formatted.dateTime = time.toISOString();
  formatted.textContent =
    new Intl.DateTimeFormat("en-GB", {
      year: "numeric", month: "short", day: "numeric", hour: "2-digit",
      minute: "2-digit", second: "2-digit", hourCycle: "h23", timeZone: "UTC",
    }).format(time) + " UTC";
  value.append(formatted);
  const group = document.createElement("div");
  group.append(label, value);
  const details = document.createElement("dl");
  details.className = "outcome-details";
  details.append(group);
  target.append(details);
}

enableCopy(main);
function sourceUI() {
  return '<div class="tabs" aria-label="Input type"><button data-mode="file" aria-pressed="true">File</button><button data-mode="text" aria-pressed="false">Text</button><button data-mode="hash" aria-pressed="false">Hash</button></div><div class="source" id="source"></div>';
}
let mode = "file",
  chosen;
function installSource(onMode = () => {}) {
  function select(m) {
    if (m === mode && $("#source").hasChildNodes()) return;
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
    '<details class="settings" id="options"><summary>Hashing options</summary><div class="options" id="hashOptions"><label class="field">Algorithm ' +
    algorithms +
    '</label><label class="check"><input type="checkbox" id="private"> Private salted hash</label></div><label class="field" id="existingSalt" hidden>Private salt for this hash (optional)<input id="providedSalt" spellcheck="false" placeholder="64 hex digits"></label><p class="hint">A salted proof includes the salt. Anyone you share it with can use it to check the original document.</p></details><p class="note" id="warning" hidden>Save your salt. You need it to verify this document.</p><div class="actionbar"><span class="privacy"><svg aria-hidden="true" width="14" height="16" viewBox="0 0 16 18" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="3" y="7" width="10" height="8" rx="2"/><path d="M5 7V5a3 3 0 0 1 6 0v2"/></svg>Only the hash leaves your device.</span><button class="primary" id="submit">Create timestamp</button></div><div class="outcome" id="submissionResult" hidden><div id="result" role="status"></div><dl class="outcome-details" id="submissionDetails" hidden></dl><p id="submissionError" class="outcome-error" role="status" hidden></p><p id="countdown" class="wait-clock" role="timer" aria-live="off" hidden></p><div class="actions outcome-actions" id="links"></div></div></section><section class="terminal"><div class="terminal-head"><h2>From the terminal</h2><select id="syntax" aria-label="Command format"><option>CLI</option><option>curl</option></select></div><div class="command"><code id="snippet"></code><button class="copy" id="copy">Copy</button></div><div class="terminal-links"><a href="/documentation">Developer docs</a><a href="/docs/agent-skill">Agent skill</a></div></section>';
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
    $("#hashOptions").hidden = m === "hash";
    $("#existingSalt").hidden = m !== "hash";
    $("#warning").hidden = m === "hash" || !$("#private").checked;
  });
  $("#private").onchange = () =>
    ($("#warning").hidden = !$("#private").checked);
  let timer,
    ticker,
    generation = 0;
  const clock = $("#countdown");
  function stopClock() {
    clearInterval(ticker);
    clock.hidden = true;
  }
  function countTo(label, deadline) {
    stopClock();
    const update = () => {
      const remaining = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
      const text =
        label +
        " " +
        Math.floor(remaining / 60) +
        ":" +
        String(remaining % 60).padStart(2, "0");
      if (clock.textContent !== text) clock.textContent = text;
    };
    update();
    clock.hidden = false;
    ticker = setInterval(update, 250);
  }
  $("#submit").onclick = async () => {
    clearTimeout(timer);
    stopClock();
    const gen = ++generation;
    $("#links").replaceChildren();
    const out = $("#result");
    const refs = $("#submissionDetails");
    const error = $("#submissionError");
    const btn = $("#submit");
    btn.disabled = true;
    $("#submissionResult").hidden = false;
    refs.hidden = true;
    error.hidden = true;
    resultMessage(out, { title: "Preparing your hash" });
    let salt = null;
    try {
      const a = $("#algorithm").value;
      if (mode === "hash" && $("#providedSalt").value.trim()) {
        const supplied = $("#providedSalt").value.trim();
        if (!/^[a-f0-9]{64}$/i.test(supplied))
          throw Error("Enter the original 32-byte salt as 64 hex digits.");
        salt = raw(supplied);
      } else if (mode !== "hash" && $("#private").checked)
        salt = crypto.getRandomValues(new Uint8Array(32));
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
      receiptLink.href = "/" + h + "/status";
      receiptLink.textContent = "Submission status";
      receiptLink.className = "actionlink";
      $("#links").append(receiptLink);
      async function show(st) {
        if (gen !== generation) return;
        error.hidden = true;
        resultMessage(out, confirmations[st.status] ?? { title: "Checking submission" });
        const m = st.status === "pending" ? null : st.batches[0];
        refs.innerHTML =
          '<div><dt>Document hash</dt><dd>' +
          identifier(h, "document hash") +
          '</dd></div>' +
          (m?.transaction
            ? '<div><dt>Transaction</dt><dd>' + identifier(m.transaction, "transaction ID", explorer(m)) + '</dd></div>'
            : "");
        refs.hidden = false;
        if (m && (m.status === "safe" || m.finalized)) {
          stopClock();
          const bundle = document.createElement("button");
          bundle.className = "primary";
          bundle.textContent = "Download proof file";
          bundle.onclick = async () => {
            try {
              const proof = validateProof(await (
                await api("/" + h + "/proof?batch=" + m.id)
              ).json());
              if (proof.merkleRoot !== m.merkleRoot || proof.documentHash !== h ||
                  proof.transaction !== m.transaction || proof.blockHash !== m.blockHash || proof.salt)
                throw Error("The batch changed. Check the submission status again.");
              download(
                "blocktsa-" + h.slice(2, 14) + ".txt",
                makeProofFile({ ...proof, ...privateData }),
                "text/plain;charset=utf-8",
              );
            } catch (e) {
              error.textContent = e.message;
              error.hidden = false;
            }
          };
          $("#links").prepend(bundle);
          return;
        }
        const boundary = Date.parse(st.nextBatchAt) - serverOffsetMs;
        const toBoundary = boundary - Date.now();
        const batching = st.status === "pending" && toBoundary > 0;
        const delay = batching ? Math.min(12000, toBoundary + 750) : 12000;
        if (batching) countTo("Minute closes in", boundary);
        else countTo("Next confirmation check in", Date.now() + delay);
        const poll = async () => {
          if (gen !== generation) return;
          try {
            const fresh = await (
              await api("/" + h + "/status")
            ).json();
            await show(fresh);
          } catch (e) {
            if (gen !== generation) return;
            error.textContent = e.message;
            error.hidden = false;
            countTo("Retry in", Date.now() + 12000);
            timer = setTimeout(poll, 12000);
          }
        };
        timer = setTimeout(poll, delay);
      }
      await show(status);
    } catch (e) {
      resultMessage(out, { title: "Timestamp unavailable", detail: e.message, tone: "error" });
    } finally {
      btn.disabled = false;
    }
  };
}
async function verify() {
  main.innerHTML =
    '<h1 class="page">Verify a proof.</h1><p class="intro">Choose a file, text, or hash and open its BlockTSA proof file.</p><div class="work"><section class="card"><h2>Original document</h2>' +
    sourceUI() +
    '<label class="field">Hash algorithm' +
    algorithms +
    '</label><label class="field">Proof file<input type="file" id="proofFile"></label><p class="hint"><a href="/docs/proof-file">Proof file format</a></p><details id="settings"><summary>Blockchain and hashing settings</summary><label class="field">RPC endpoint<input type="url" id="rpc" value="https://mainnet.base.org"></label><label class="field">Chain ID<input type="text" id="chain" value="8453"></label><label class="field">Contract address<input type="text" id="address" placeholder="0x…"></label><label class="field">Private salt (hex, if used)<input type="text" id="salt"></label></details><button class="primary" id="check">Verify proof →</button><div class="outcome" id="result" role="status"></div></section><aside class="aside"><h2>Verification steps</h2><ol class="steps">' +
    [
      "Document hash calculated",
      "Document hash matches the proof",
      "Merkle inclusion verified locally",
      "Blockchain commitment matches",
      "Transaction inclusion verified",
      "Blockchain confirmation checked",
    ]
      .map((x) => "<li>" + x + "</li>")
      .join("") +
    '</ol><div class="fact"><h3>What the evidence establishes</h3><p>A matching finalized commitment supports existence by the block timestamp. Authorship, accuracy and the truth of a document require separate evidence.</p></div></aside></div>';
  let loaded,
    loadError,
    hashDraft = "";
  function fillHash() {
    const field = $("#hash");
    if (field && !field.value.trim() && loaded)
      field.value = loaded.documentHash;
  }
  installSource((m) => {
    if (m !== "hash") return;
    const field = $("#hash");
    field.value = hashDraft;
    fillHash();
    field.oninput = () => {
      hashDraft = field.value;
    };
  });
  const input = $("#proofFile");
  input.onchange = async () => {
    loaded = null;
    loadError = null;
    $("#result").textContent = "";
    for (const step of document.querySelectorAll(".steps li"))
      step.classList.remove("passed");
    const file = input.files[0];
    $("#check").disabled = !!file;
    if (!file) return;
    try {
      const p = await readProofInput(file);
      if (input.files[0] !== file) return;
      loaded = p;
      $("#chain").value = p.chainId;
      $("#address").value = p.contract;
      $("#algorithm").value = p.hashAlgorithm;
      $("#salt").value = p.salt || "";
      const rpc = $("#rpc");
      if (p.chainId === 84532 && rpc.value === "https://mainnet.base.org")
        rpc.value = "https://sepolia.base.org";
      if (p.chainId === 8453 && rpc.value === "https://sepolia.base.org")
        rpc.value = "https://mainnet.base.org";
      fillHash();
      resultMessage($("#result"), { title: "Proof file loaded" });
    } catch (e) {
      if (input.files[0] !== file) return;
      loadError = e;
      resultMessage($("#result"), { title: "Could not open proof", detail: e.message, tone: "error" });
    } finally {
      if (input.files[0] === file) $("#check").disabled = !!loadError;
    }
  };
  $("#check").onclick = async () => {
    const btn = $("#check");
    const f = input.files[0];
    const proofInput = loaded;
    btn.disabled = true;
    const steps = [...document.querySelectorAll(".steps li")];
    for (const s of steps) s.classList.remove("passed");
    const result = $("#result");
    const step = (i) => {
      if (input.files[0] === f) steps[i].classList.add("passed");
    };
    let localVerified = false;
    try {
      if (!f || !proofInput) throw Error("Choose a proof file first.");
      const salt = $("#salt").value.trim().toLowerCase();
      if (salt && !/^[0-9a-f]{64}$/.test(salt))
        throw Error("Invalid 32-byte salt.");
      const h = await selectedHash($("#algorithm").value, salt ? raw(salt) : null);
      step(0);
      if (h !== proofInput.documentHash)
        throw Error("Document hash differs from the proof.");
      step(1);
      validateProof(proofInput);
      step(2);
      localVerified = true;
      if (input.files[0] === f)
        resultMessage(result, { title: "Local inclusion verified", detail: "Checking blockchain evidence." });
      if (String(proofInput.chainId) !== $("#chain").value.trim() ||
          proofInput.contract.toLowerCase() !== $("#address").value.trim().toLowerCase())
        throw Error("Chain or contract differs from the proof file.");
      const { time, state } = await chainVerify($("#rpc").value, proofInput, step);
      if (input.files[0] === f) {
        const { title, tone } = confirmations[state.toLowerCase()];
        const detail = {
          Included: "The transaction is in a canonical block. Safety is pending.",
          Safe: "The proof matches the blockchain. Finality is pending.",
          Finalized: "The proof matches a finalized blockchain commitment.",
        }[state];
        resultMessage(result, { title, detail, tone });
        resultBlockTime(result, time);
      }
    } catch (e) {
      if (input.files[0] === f)
        resultMessage(result, {
          title: localVerified ? "Local inclusion verified" : "Proof could not be verified",
          detail: localVerified ? "Blockchain verification failed. " + e.message : e.message,
          tone: "error",
        });
    } finally {
      if (input.files[0] === f) btn.disabled = false;
    }
  };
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
    }[path] || timestamp
  )(),
).catch(failure);
