import { mount } from "svelte";
import "./app.css";
import App from "./App.svelte";
import { t } from "./lib/i18n.svelte";

const target = document.getElementById("app")!;
if (location.hash === "#gemini-connected") {
  history.replaceState(null, "", "/");
  const channel = new BroadcastChannel("camarades-gemini");
  channel.postMessage("connected");
  channel.close();
  target.textContent = t(
    "Google sign-in complete. You can close this tab and return to the panel.",
  );
} else {
  mount(App, { target });
}
requestAnimationFrame(() => document.documentElement.classList.add("ready"));
