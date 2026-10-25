export function TimelinePanel({ runs }: { runs: CrimsonRun[] }) {
  const latest = runs[0];
  return <div className="timeline-panel">
    <div className="timeline-header"><span>RUN TIMELINE</span><span className="muted">{latest ? latest.title : "No runs yet"}</span></div>
    <input type="range" min="0" max="100" defaultValue="0" disabled={!latest} />
    <div className="timeline-footer"><span>0.000 s</span><span>{latest ? `${latest.signals?.[0]?.time.length ?? 0} samples · ${latest.run_id}` : "Run a tool to populate the timeline"}</span><span>End</span></div>
  </div>;
}
