import { enableCopy } from "./copy.js";

const main = document.querySelector("main[data-events]");
enableCopy(main);
const connection = document.querySelector("#connection");
const current = new Map(
  [...main.querySelectorAll("[data-live]")].map((el) => [el.id, el.innerHTML]),
);

function applyUpdate(sections) {
  for (const [key, value] of Object.entries(sections)) {
    if (key.startsWith("metric-")) {
      const field = document.getElementById(key);
      if (field && field.textContent !== value) field.textContent = value;
    } else {
      applyCards(value);
    }
  }
}

function applyCards(html) {
  const template = document.createElement("template");
  template.innerHTML = html;
  for (const next of template.content.querySelectorAll("[data-live]")) {
    const markup = next.innerHTML;
    if (!current.has(next.id) || current.get(next.id) === markup) continue;
    document.getElementById(next.id).replaceChildren(...next.childNodes);
    current.set(next.id, markup);
  }
}

let stream, retry;
function close() {
  clearTimeout(retry);
  if (stream) {
    stream.onmessage = null;
    stream.onerror = null;
    stream.close();
  }
}
function connect() {
  close();
  stream = new EventSource(main.dataset.events);
  stream.onmessage = (event) => {
    applyUpdate(JSON.parse(event.data));
    if (connection.textContent !== "Live updates connected")
      connection.textContent = "Live updates connected";
    connection.hidden = false;
  };
  stream.onerror = () => {
    connection.textContent = "Connection interrupted. Reconnecting…";
    connection.hidden = false;
    if (stream.readyState === EventSource.CLOSED)
      retry = setTimeout(connect, 60000);
  };
}
window.addEventListener("pagehide", close);
window.addEventListener("pageshow", (event) => {
  if (event.persisted) connect();
});
if (window.EventSource) connect();
