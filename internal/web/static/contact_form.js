// Clones the empty <template id="number-row-template"> row into
// #number-rows on click. No framework, no build step - if JS is
// disabled, the form still works with whatever rows were rendered
// server-side (see contacts_form.go's default row count).
document.getElementById("add-number-row").addEventListener("click", function () {
  var template = document.getElementById("number-row-template");
  var clone = template.content.cloneNode(true);
  document.getElementById("number-rows").appendChild(clone);
});
