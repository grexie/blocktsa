try {
  const theme = localStorage.getItem("theme");
  if (theme) document.documentElement.dataset.theme = theme;
} catch {}
document.querySelector("#theme").onclick = () => {
  const v =
    getComputedStyle(document.documentElement).colorScheme === "dark"
      ? "light"
      : "dark";
  document.documentElement.dataset.theme = v;
  try {
    localStorage.setItem("theme", v);
  } catch {}
};
