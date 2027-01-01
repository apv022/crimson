// Host back integration (Android WebView, desktop shells): close the topmost transient UI first.
// Returns true when something was dismissed, so the host can fall through to history.back() on false.
export function dismissTop(doc = document) {
  const menus = [...doc.querySelectorAll('.ui-menu, .ui-popover')].filter(isOpenPopover);
  if (menus.length) {
    const menu = menus[menus.length - 1];
    if (menu.hidePopover && menu.matches(':popover-open')) menu.hidePopover();
    else menu.hidden = true;
    menu.dispatchEvent(new CustomEvent('ui:dismiss', {bubbles: true}));
    return true;
  }
  const dialogs = [...doc.querySelectorAll('dialog[open]')];
  if (dialogs.length) {
    // Shared pickers can precede their opener in markup. If focus has left
    // the modal, a hit on its backdrop targets the top modal itself.
    const dialog = doc.activeElement?.closest('dialog[open]') ??
      doc.elementFromPoint(0, 0)?.closest('dialog[open]') ?? dialogs.at(-1);
    // A cancel event lets guarded dialogs ask before discarding unsaved work.
    const cancel = new Event('cancel', {cancelable: true});
    if (dialog.dispatchEvent(cancel)) dialog.close('cancel');
    return true;
  }
  return false;
}

function isOpenPopover(el) {
  try { if (el.matches(':popover-open')) return true; } catch { /* unsupported selector */ }
  return el.dataset.uiOpen === 'true' && !el.hidden;
}
