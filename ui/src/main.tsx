import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./app";
import { language } from "./lib/i18n";
import { applyTheme } from "./lib/prefs";
import "./styles.css";

applyTheme();
document.documentElement.lang = language;

const root = document.getElementById("root");
if (!root) throw new Error("missing #root");
createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);

// Installable PWA; service workers only run in secure contexts (localhost, HTTPS).
if (import.meta.env.PROD && "serviceWorker" in navigator && window.isSecureContext) {
  void navigator.serviceWorker.register("/sw.js");
}
