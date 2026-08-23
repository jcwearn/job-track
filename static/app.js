// The only client-side code in the program.
//
// htmx handles every interaction that talks to the server, so this file exists
// for the two things htmx does not do: confirming a destructive action, and
// putting the cursor where it belongs on a form page.

document.addEventListener("htmx:confirm", (e) => {
  const message = e.detail.elt.getAttribute("data-confirm");
  if (!message) return;
  e.preventDefault();
  if (window.confirm(message)) e.detail.issueRequest(true);
});

document.addEventListener("DOMContentLoaded", () => {
  const focus = document.querySelector("[data-autofocus]");
  if (focus) focus.focus();
});
