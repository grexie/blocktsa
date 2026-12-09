export function enableCopy(main) {
  main.addEventListener("click", async (event) => {
    const button = event.target.closest("button.copy-id");
    if (!button) return;
    const feedback = button.nextElementSibling;
    try {
      await navigator.clipboard.writeText(button.dataset.value);
      feedback.textContent = "Copied";
      setTimeout(() => {
        feedback.textContent = "";
      }, 1600);
    } catch {
      const field = document.createElement("input");
      field.readOnly = true;
      field.value = button.dataset.value;
      field.setAttribute("aria-label", "Full identifier to copy");
      feedback.replaceChildren(field);
      field.focus();
      field.select();
    }
  });
}
