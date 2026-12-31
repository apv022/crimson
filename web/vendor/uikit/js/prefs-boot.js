/* Classic script for <head>: applies stored appearance before first paint. Same rules as prefs.js. */
(function () {
  try {
    var o = {theme: ['light', 'dark'], density: ['compact'], text: ['large', 'larger'], accent: ['teal', 'plum', 'rust', 'forest', 'graphite'], look: ['glass', 'material']};
    var a = {theme: 'uiTheme', density: 'uiDensity', text: 'uiText', accent: 'uiAccent', look: 'uiLook'};
    var p = JSON.parse(localStorage.getItem('ui-prefs') || '{}');
    for (var k in o) if (o[k].indexOf(p[k]) !== -1) document.documentElement.dataset[a[k]] = p[k];
  } catch (e) { /* storage blocked or malformed: defaults */ }
})();
