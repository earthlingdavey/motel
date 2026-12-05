// Without this script the header's links wrap under the wordmark on a
// narrow screen. With it, they fold under a Menu button there: site.css
// hides them only on a nav of class "menu", which this adds with the
// button, and only below the width at which they fit in one row.
//
// It is loaded from inside the header and not deferred, so the links
// fold before anything under them is drawn: a deferred script runs only
// once the whole page has arrived, and on a slow link the page would
// first be drawn under the unfolded links, then jump up.
(function () {
  "use strict";
  var links = document.getElementById("nav-links");
  var nav = links && links.parentElement;
  if (!nav) {
    return;
  }
  var button = document.createElement("button");
  button.type = "button";
  button.className = "nav-toggle";
  button.textContent = "Menu";
  button.setAttribute("aria-controls", links.id);
  function show(open) {
    button.setAttribute("aria-expanded", open ? "true" : "false");
    nav.classList.toggle("open", open);
  }
  button.addEventListener("click", function () {
    show(button.getAttribute("aria-expanded") !== "true");
  });
  links.addEventListener("click", function (e) {
    if (e.target.closest("a")) {
      show(false);
    }
  });
  document.addEventListener("keydown", function (e) {
    if (e.key !== "Escape" || !nav.classList.contains("open")) {
      return;
    }
    // A link focused in the list would be hidden with it.
    var inside = nav.contains(document.activeElement);
    show(false);
    if (inside) {
      button.focus();
    }
  });
  show(false);
  nav.insertBefore(button, links);
  nav.classList.add("menu");
})();
