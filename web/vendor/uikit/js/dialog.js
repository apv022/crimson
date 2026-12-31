// Dialogs on native <dialog>. Markup:
//   <button class="ui-button" data-ui-dialog="d1">Edit</button>
//   <dialog class="ui-dialog" id="d1" aria-labelledby="d1-title"> ... <button data-ui-close>Cancel</button></dialog>
// Options on the <dialog>:
//   data-ui-light-dismiss   close on a click on the backdrop
//   data-ui-guard           ask before discarding edits when the form inside changed
// Focus returns to the opener; an opener inside a menu returns to the menu's trigger;
// a removed opener falls back to [data-ui-focus-fallback] or <main>.
// <a href="#id" data-ui-close> closes the dialog and moves focus to #id.

const openers = new WeakMap();

export function init(root = document) {
  const doc = root.ownerDocument ?? root;
  const ac = new AbortController();
  const {signal} = ac;

  root.addEventListener('click', event => {
    const opener = event.target.closest?.('[data-ui-dialog]');
    if (opener && root.contains(opener)) {
      const dialog = doc.getElementById(opener.dataset.uiDialog);
      if (dialog instanceof HTMLDialogElement) { event.preventDefault(); open(dialog, opener); }
      return;
    }
    const closer = event.target.closest?.('[data-ui-close]');
    if (closer) {
      const dialog = closer.closest('dialog');
      if (!dialog) return;
      event.preventDefault();
      // A same-page link that also closes: focus goes to the link's target instead of the opener.
      const hash = closer.matches('a[href^="#"]') ? closer.getAttribute('href') : '';
      const target = hash.length > 1 ? doc.getElementById(decodeURIComponent(hash.slice(1))) : null;
      if (target) openers.set(dialog, target);
      requestClose(dialog, closer.dataset.uiClose || 'cancel');
      if (target && !dialog.open) doc.defaultView.history.pushState(null, '', hash);
      return;
    }
    const dialog = event.target;
    if (dialog instanceof HTMLDialogElement && dialog.open && dialog.hasAttribute('data-ui-light-dismiss')) {
      const r = dialog.getBoundingClientRect();
      const inside = event.clientX >= r.left && event.clientX <= r.right && event.clientY >= r.top && event.clientY <= r.bottom;
      if (!inside && event.detail > 0) requestClose(dialog, 'cancel');
    }
  }, {signal});

  // Track edits for guarded dialogs.
  root.addEventListener('input', event => {
    const dialog = event.target.closest?.('dialog[data-ui-guard]');
    if (dialog) dialog.dataset.uiDirty = 'true';
  }, {signal});

  root.addEventListener('cancel', event => {
    const dialog = event.target;
    if (!(dialog instanceof HTMLDialogElement) || !dialog.hasAttribute('data-ui-guard') || dialog.dataset.uiDirty !== 'true') return;
    event.preventDefault();
    confirm({title: dialog.dataset.uiGuardTitle || 'Discard changes?', body: dialog.dataset.uiGuardBody || 'Your edits in this dialog will be lost.', confirmLabel: 'Discard', cancelLabel: 'Keep editing', tone: 'danger', doc})
      .then(ok => { if (ok) { delete dialog.dataset.uiDirty; dialog.close('cancel'); } });
  }, {signal, capture: true});

  return function destroy() { ac.abort(); };
}

/** Open a dialog modally and remember where focus should return. */
export function open(dialog, opener = dialog.ownerDocument.activeElement) {
  if (dialog.open) return;
  const doc = dialog.ownerDocument;
  let returnTo = opener;
  const menu = opener?.closest?.('[role="menu"]');
  if (menu?.id) returnTo = doc.querySelector(`[data-ui-menu="${CSS.escape(menu.id)}"]`) ?? opener;
  // An action folded into a row's More button (fold.js) is hidden: focus goes back to More.
  if (opener?.dataset?.uiFolded !== undefined) returnTo = opener.parentElement.querySelector('[data-ui-menu]') ?? opener;
  openers.set(dialog, returnTo);
  delete dialog.dataset.uiDirty;
  dialog.showModal();
  const autofocus = dialog.querySelector('[autofocus]');
  if (autofocus) autofocus.focus();
  dialog.addEventListener('close', () => restore(dialog), {once: true});
  dialog.dispatchEvent(new CustomEvent('ui:dialog-open', {bubbles: true, detail: {opener: returnTo}}));
}

/** Close through the cancel path so guards run, unless a returnValue other than cancel is given. */
export function requestClose(dialog, value = 'cancel') {
  if (value === 'cancel') {
    const cancel = new Event('cancel', {cancelable: true});
    if (!dialog.dispatchEvent(cancel)) return;
  }
  dialog.close(value);
}

function restore(dialog) {
  const doc = dialog.ownerDocument;
  const target = openers.get(dialog);
  openers.delete(dialog);
  const fallback = doc.querySelector('[data-ui-focus-fallback]') ?? doc.querySelector('main');
  const el = target?.isConnected && !target.closest('[hidden]') ? target : fallback;
  if (el) {
    if (!el.matches('a[href], button, input, select, textarea, [tabindex]')) el.tabIndex = -1;
    el.focus({preventScroll: false});
  }
  dialog.dispatchEvent(new CustomEvent('ui:dialog-close', {bubbles: true, detail: {returnValue: dialog.returnValue}}));
}

/**
 * Ask for confirmation with an alert dialog built from text (never HTML).
 * Resolves true only when the confirm button is used. Focus starts on Cancel for destructive tones.
 */
export function confirm({title, body = '', confirmLabel = 'Confirm', cancelLabel = 'Cancel', tone = 'default', doc = document} = {}) {
  return new Promise(resolve => {
    const id = `ui-confirm-${Math.random().toString(36).slice(2, 8)}`;
    const dialog = doc.createElement('dialog');
    dialog.className = 'ui-dialog';
    dialog.setAttribute('role', 'alertdialog');
    dialog.setAttribute('aria-labelledby', `${id}-t`);
    if (body) dialog.setAttribute('aria-describedby', `${id}-b`);
    const head = el(doc, 'div', 'ui-dialog-header');
    const h = el(doc, 'h2', '', title);
    h.id = `${id}-t`;
    head.append(h);
    const content = el(doc, 'div', 'ui-dialog-body');
    if (body) { const p = el(doc, 'p', '', body); p.id = `${id}-b`; content.append(p); }
    const foot = el(doc, 'div', 'ui-dialog-footer');
    const cancel = el(doc, 'button', 'ui-button', cancelLabel);
    cancel.type = 'button';
    const ok = el(doc, 'button', 'ui-button', confirmLabel);
    ok.type = 'button';
    ok.dataset.variant = tone === 'danger' ? 'danger' : 'primary';
    foot.append(cancel, ok);
    dialog.append(head, content, foot);
    doc.body.append(dialog);
    const opener = doc.activeElement;
    let result = false;
    cancel.addEventListener('click', () => dialog.close());
    ok.addEventListener('click', () => { result = true; dialog.close('confirm'); });
    dialog.addEventListener('close', () => {
      dialog.remove();
      if (opener?.isConnected) opener.focus();
      resolve(result);
    }, {once: true});
    dialog.showModal();
    (tone === 'danger' ? cancel : ok).focus();
  });
}

function el(doc, tag, className, text) {
  const node = doc.createElement(tag);
  if (className) node.className = className;
  if (text != null) node.textContent = text;
  return node;
}
