// Without this script every screen is shown, one under another. With
// it, the buttons above them show one screen at a time.
(function () {
  "use strict";
  var bar = document.querySelector("[data-tab-buttons]");
  if (!bar) {
    return;
  }
  var buttons = Array.prototype.slice.call(
    bar.querySelectorAll("button[aria-controls]"));
  function pick(chosen) {
    buttons.forEach(function (b) {
      var on = b === chosen;
      b.setAttribute("aria-pressed", on ? "true" : "false");
      var screen = document.getElementById(b.getAttribute("aria-controls"));
      if (screen) {
        screen.hidden = !on;
      }
    });
  }
  buttons.forEach(function (b) {
    b.addEventListener("click", function () {
      pick(b);
    });
  });
  bar.hidden = false;
  pick(buttons[0]);
})();
