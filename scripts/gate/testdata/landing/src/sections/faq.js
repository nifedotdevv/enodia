const questions = [
  ["Is Lantern free?", "Yes: the Free plan has no time limit."],
  ["Does it work offline?", "Yes, and it syncs when you are back online."],
  ["Can I export my notes?", "They are plain text files already."],
  ["Which platforms?", "Mac, Windows, Linux and the web."],
];

export default function faq() {
  const s = document.createElement("section");
  s.id = "faq";
  s.innerHTML = "<h2>Questions</h2>" + questions.map(([q, a]) => `<h3>${q}</h3><p>${a}</p>`).join("");
  return s;
}
