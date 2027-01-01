// Shared live regions. Created once per document, before any message, so screen readers register them.
const regions = new WeakMap();

function region(doc, politeness) {
  let pair = regions.get(doc);
  if (!pair) {
    pair = {};
    for (const p of ['polite', 'assertive']) {
      const el = doc.createElement('div');
      el.className = 'ui-visually-hidden';
      el.setAttribute('aria-live', p);
      el.setAttribute('aria-atomic', 'true');
      el.dataset.uiLive = p;
      doc.body.append(el);
      pair[p] = el;
    }
    regions.set(doc, pair);
  }
  return pair[politeness];
}

/** Announce text to assistive technology without moving focus. */
export function announce(text, {politeness = 'polite', doc = document} = {}) {
  const el = region(doc, politeness === 'assertive' ? 'assertive' : 'polite');
  el.textContent = '';
  // A new text node on the next frame makes repeated identical messages announce again.
  doc.defaultView.requestAnimationFrame(() => { el.textContent = String(text); });
}

/** Create the regions early (call during init) so the first announcement is not lost. */
export function prepare(doc = document) {
  region(doc, 'polite');
  region(doc, 'assertive');
}
