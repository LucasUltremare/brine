import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { loadTexts } from "./lib/i18n";
import { applyTheme } from "./lib/prefs";
import "./styles.css";

applyTheme();

const root = document.getElementById("root");
if (!root) throw new Error("missing #root");

// The texts first, then the app: many of its modules read their texts as they
// load, so they must not load before them. Nothing else here imports the app.
void loadTexts()
  .then((shown) => {
    document.documentElement.lang = shown;
    return import("./app");
  })
  .then(({ App }) => {
    createRoot(root).render(
      <StrictMode>
        <App />
      </StrictMode>,
    );
  });

// Installable PWA; service workers only run in secure contexts (localhost, HTTPS).
if (import.meta.env.PROD && "serviceWorker" in navigator && window.isSecureContext) {
  void navigator.serviceWorker.register("/sw.js");
}
