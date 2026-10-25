import { Moon, Sun, X } from "lucide-react";
import type { Settings } from "../app/settings";

export function SettingsDialog({ settings, onChange, onClose, onResetLayout }: { settings: Settings; onChange: (settings: Settings) => void; onClose: () => void; onResetLayout: () => void }) {
  return <div className="modal-scrim" onMouseDown={event => { if (event.target === event.currentTarget) onClose(); }}><div className="settings-modal">
    <div className="modal-title"><div><div className="eyebrow">PREFERENCES</div><h2>Settings</h2></div><button className="icon-button" onClick={onClose}><X size={18} /></button></div>
    <label className="setting-row"><div><strong>Appearance</strong><small>Workbench, editor, and CodeMirror completion menus</small></div><span className="theme-setting"><select aria-label="Appearance theme" value={settings.theme} onChange={event => onChange({ ...settings, theme: event.target.value as Settings["theme"] })}><option value="dark">Dark</option><option value="light">Light</option></select>{settings.theme === "light" ? <Sun size={15} aria-hidden="true" /> : <Moon size={15} aria-hidden="true" />}</span></label>
    <label className="setting-row"><div><strong>Accent color</strong><small>Selection and action highlight</small></div><input type="color" value={settings.accent} onChange={event => onChange({ ...settings, accent: event.target.value })} /></label>
    <label className="setting-row"><div><strong>UI font size</strong><small>Scale panel text</small></div><input type="range" min="12" max="16" value={settings.fontSize} onChange={event => onChange({ ...settings, fontSize: Number(event.target.value) })} /></label>
    <div className="setting-row"><div><strong>Panel layout</strong><small>Drag tabs and splitters to customize; layout saves automatically.</small></div><button className="secondary-button" onClick={onResetLayout}>Reset layout</button></div>
    <div className="settings-foot"><span><Moon size={14} /> Preferences save locally on this device.</span><button className="primary-button" onClick={onClose}>Done</button></div>
  </div></div>;
}
