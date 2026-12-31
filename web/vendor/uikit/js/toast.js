// Toasts: brief, non-blocking confirmation of something that already happened.
// Field errors belong inline, not in toasts. Plain toasts leave after 6 s (paused on hover or focus);
// toasts with an action or an error tone stay until dismissed, so nobody has to race a timer (WCAG 2.2.1).
//   import {toast} from './toast.js';
//   const t = toast('3 tasks deleted', {action: {label: 'Undo', onAction: restore}});
import {prepare} from './live.js';
import {icon} from './icon.js';

const MAX = 3;

function stack(doc) {
  let region = doc.querySelector('.ui-toasts');
  if (!region) {
    region = doc.createElement('section');
    region.className = 'ui-toasts';
    region.setAttribute('aria-label', 'Notifications');
    doc.body.append(region);
  }
  return region;
}

export function init(root = document) {
  const doc = root.ownerDocument ?? root;
  prepare(doc);
  stack(doc);
  return function destroy() {};
}

export function toast(message, {tone = 'default', action, timeout, doc = document} = {}) {
  prepare(doc);
  const region = stack(doc);
  const item = doc.createElement('div');
  item.className = 'ui-toast';
  if (tone !== 'default') item.dataset.tone = tone;
  // Each toast is its own live region so it is announced once when inserted.
  item.setAttribute('role', tone === 'danger' ? 'alert' : 'status');
  const text = doc.createElement('div');
  text.className = 'ui-toast-text';
  item.append(text);
  let timer;
  const dismiss = () => { clearTimeout(timer); item.remove(); };
  if (action) {
    const b = doc.createElement('button');
    b.type = 'button';
    b.className = 'ui-button';
    b.dataset.variant = 'primary';
    b.dataset.size = 'sm';
    b.textContent = action.label;
    b.addEventListener('click', () => { dismiss(); action.onAction?.(); });
    item.append(b);
  }
  const close = doc.createElement('button');
  close.type = 'button';
  close.className = 'ui-button ui-icon-button';
  close.dataset.size = 'sm';
  close.setAttribute('aria-label', 'Dismiss notification');
  close.append(icon('close', doc));
  close.addEventListener('click', dismiss);
  item.append(close);
  region.append(item);
  // Insert the text after the element is in the tree so the status role announces it.
  doc.defaultView.requestAnimationFrame(() => { text.textContent = message; });
  while (region.children.length > MAX) region.firstElementChild.remove();

  const persistent = action || tone === 'danger';
  const ms = timeout ?? (persistent ? 0 : 6000);
  if (ms > 0) {
    let remaining = ms;
    let started = Date.now();
    const run = () => { started = Date.now(); timer = setTimeout(dismiss, remaining); };
    const pause = () => { clearTimeout(timer); remaining -= Date.now() - started; };
    item.addEventListener('pointerenter', pause);
    item.addEventListener('pointerleave', run);
    item.addEventListener('focusin', pause);
    item.addEventListener('focusout', run);
    run();
  }
  return {element: item, dismiss};
}
