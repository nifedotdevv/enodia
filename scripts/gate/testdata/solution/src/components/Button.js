export function Button({ label, href }) {
  const a = document.createElement("a");
  a.className = "lantern-button";
  a.href = href;
  a.textContent = label;
  return a;
}
