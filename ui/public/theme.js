/* global localStorage, document */
// Paint the theme chosen on this device before the app loads (no flash).
try {
  var t = JSON.parse(localStorage.getItem("brine.prefs") || "{}").theme;
  if (t) document.documentElement.dataset.theme = t;
} catch {
  /* private mode */
}
