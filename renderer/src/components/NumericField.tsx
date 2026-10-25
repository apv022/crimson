export function NumericField({ label, unit, value, onChange }: { label: string; unit: string; value: number; onChange: (value: number) => void }) {
  return <label className="numeric-field"><span>{label}</span><div><input type="number" value={value} onChange={event => onChange(Number(event.target.value))} /><span className="field-unit">{unit}</span></div></label>;
}
