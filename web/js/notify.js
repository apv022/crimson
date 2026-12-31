// The kit keeps errors and toasts with an action until they are dismissed.
// Here they leave after a while: every one is also visible in its place.
import { toast as show } from "../vendor/uikit/js/toast.js";

export const toast = (message, opts = {}) => show(message, { timeout: opts.action || opts.tone === "danger" ? 12000 : 5000, ...opts });
