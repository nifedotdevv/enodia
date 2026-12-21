export default function features() {
  const s = document.createElement("section");
  s.id = "features";
  s.style.color = "var(--lantern-ink)";
  s.innerHTML = `<h2>Features</h2>
    <h3>Instant search</h3><p>Find any note as you type.</p>
    <h3>Offline first</h3><p>Write anywhere; Lantern syncs later.</p>
    <h3>Plain text</h3><p>Your notes stay yours, in files you can read.</p>`;
  return s;
}
