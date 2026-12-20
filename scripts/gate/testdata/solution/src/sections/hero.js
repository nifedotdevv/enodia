import { Button } from "../components/Button.js";

export default function hero() {
  const s = document.createElement("section");
  s.id = "hero";
  s.style.background = "var(--lantern-paper)";
  s.innerHTML = "<h1>Notes that light the way</h1><p>Lantern keeps every idea one search away.</p>";
  s.append(Button({ label: "Get Lantern", href: "#pricing" }));
  return s;
}
