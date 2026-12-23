// Adds a Show / Hide button to every password field.
// Nothing is sent anywhere: this only changes how the field looks on this device.
(function () {
  "use strict";

  document.querySelectorAll('input[type="password"]').forEach(function (input) {
    if (!input.id) return;

    var wrap = document.createElement("div");
    wrap.className = "password-field";
    input.parentNode.insertBefore(wrap, input);
    wrap.appendChild(input);

    var label = document.querySelector('label[for="' + input.id + '"]');
    var name = label ? label.textContent.trim().toLowerCase() : "password";

    var btn = document.createElement("button");
    btn.type = "button"; // never submits the form
    btn.className = "toggle-password";
    btn.setAttribute("aria-controls", input.id);
    wrap.appendChild(btn);

    function set(show) {
      input.type = show ? "text" : "password";
      btn.textContent = show ? "Hide" : "Show";
      btn.setAttribute("aria-label", (show ? "Hide " : "Show ") + name);
    }
    set(false);

    btn.addEventListener("click", function () {
      set(input.type === "password");
      input.focus();
    });

    // Hide again when the form is sent, and when the page is restored from the
    // browser's back button, so a password is never left showing by accident.
    if (input.form) input.form.addEventListener("submit", function () { set(false); });
    window.addEventListener("pageshow", function () { set(false); });
  });
})();