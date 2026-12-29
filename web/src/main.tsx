import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter, RouterProvider } from "react-router";
// Latin subsets only: other scripts fall back to the system font.
import "@fontsource/ibm-plex-sans/latin-400.css";
import "@fontsource/ibm-plex-sans/latin-500.css";
import "@fontsource/ibm-plex-sans/latin-600.css";
import "@fontsource/ibm-plex-sans/latin-ext-400.css";
import "@fontsource/ibm-plex-sans/latin-ext-500.css";
import "@fontsource/ibm-plex-sans/latin-ext-600.css";
import "@fontsource/ibm-plex-mono/latin-400.css";
import "@fontsource/ibm-plex-mono/latin-500.css";
import "./generated/tailwind.css";
import { App } from "./App";
import { CrashPage } from "./components/CrashPage";
import { runningUploads, unsavedEdits } from "./lib/unsaved";

// Browsers fetch a font only when text first needs it, so weights unused on
// the sign-in screen would load (and swap visibly) right after signing in.
// Ask for all of them up front instead.
for (const face of ["400 1em 'IBM Plex Sans'", "500 1em 'IBM Plex Sans'", "600 1em 'IBM Plex Sans'", "400 1em 'IBM Plex Mono'", "500 1em 'IBM Plex Mono'"]) {
  document.fonts?.load(face).catch(() => {});
}

// Closing or reloading the page would lose these: the browser asks first.
window.addEventListener("beforeunload", (e) => {
  if (unsavedEdits.list().length + runningUploads.list().length > 0) e.preventDefault();
});

// App declares the routes itself. The router is a data router only because
// asking before leaving a page (useBlocker) needs one.
const router = createBrowserRouter([{ path: "*", element: <App />, errorElement: <CrashPage /> }]);

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <RouterProvider router={router} />
  </StrictMode>,
);
