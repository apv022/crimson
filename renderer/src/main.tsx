import { Component, type ErrorInfo, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import App from "./App";
import "@fontsource/inter/400.css";
import "@fontsource/inter/500.css";
import "@fontsource/inter/600.css";
import "@fontsource/inter/700.css";
import "@fontsource/dm-mono/400.css";
import "@fontsource/dm-mono/500.css";
import "flexlayout-react/style/dark.css";
import "./styles.css";

class RendererErrorBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidCatch(error: Error, _info: ErrorInfo) {
    window.crimson.reportError({ name: error.name, message: error.message, stack: error.stack });
  }

  render() {
    if (this.state.failed) {
      return <main role="alert">An unexpected error occurred. Reload Crimson to continue.</main>;
    }
    return this.props.children;
  }
}

window.addEventListener("error", event => {
  window.crimson.reportError({
    name: event.error instanceof Error ? event.error.name : "WindowError",
    message: event.message || "Window error",
    stack: event.error instanceof Error ? event.error.stack : undefined,
  });
});

window.addEventListener("unhandledrejection", event => {
  const reason = event.reason;
  window.crimson.reportError(reason instanceof Error
    ? { name: reason.name, message: reason.message, stack: reason.stack }
    : { name: "UnhandledRejection", message: typeof reason === "string" ? reason : "Unhandled promise rejection" });
});

createRoot(document.getElementById("root")!).render(<RendererErrorBoundary><App /></RendererErrorBoundary>);
