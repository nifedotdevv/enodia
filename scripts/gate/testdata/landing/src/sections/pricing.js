import { Button } from "../components/Button.js";

export default function pricing() {
  const s = document.createElement("section");
  s.id = "pricing";
  s.innerHTML = "<h2>Pricing</h2>";
  for (const [plan, price, label] of [["Free", "$0", "Start free"], ["Pro", "$6 a month", "Go Pro"]]) {
    const card = document.createElement("div");
    card.style.border = "1px solid var(--lantern-mist)";
    card.innerHTML = `<h3>${plan}</h3><p>${price}</p>`;
    card.append(Button({ label, href: "#signup" }));
    s.append(card);
  }
  return s;
}
