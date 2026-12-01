// "Copiar link" (SPEC §2): copies the value of the field named in data-copy.
// The only JavaScript of the invites page; without it the read-only field
// can still be selected and copied by hand.
document.addEventListener("click", (event) => {
  const button = event.target.closest("[data-copy]");
  if (!button) return;
  const field = document.getElementById(button.dataset.copy);
  if (!field) return;
  const done = () => { button.textContent = "Link copiado"; };
  if (navigator.clipboard) {
    navigator.clipboard.writeText(field.value).then(done, () => field.select());
  } else {
    field.select();
  }
});
