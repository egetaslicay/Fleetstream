import { humanize } from "../format";
import type { Incident } from "../types";

interface Props {
  incidents: Incident[];
  onSelectVehicle: (id: string) => void;
}

export function CopilotPanel({ incidents, onSelectVehicle }: Props) {
  return (
    <div className="card panel copilot">
      <h3>Ops copilot · ops.incidents</h3>
      <ul>
        {incidents.length === 0 && <li className="empty">No incidents yet. The copilot writes one up when a vehicle faults, goes dark, or a rider is stranded.</li>}
        {incidents.map((inc) => (
          <li key={inc.id} className={`incident ${inc.severity}`}>
            <div className="incident-head">
              <i />
              <b>{inc.headline}</b>
              <span className={`badge ${inc.source}`} title={`${inc.latency_ms} ms`}>{inc.source === "claude" ? "Claude" : "rules"}</span>
            </div>
            <p>{inc.summary}</p>
            {inc.actions.length > 0 && (
              <ol>
                {inc.actions.map((a, i) => <li key={i}>{a}</li>)}
              </ol>
            )}
            <div className="chips">
              {inc.vehicle_id && <button className="chip" onClick={() => onSelectVehicle(inc.vehicle_id!)}>{inc.vehicle_id}</button>}
              {inc.suggested_vehicle && (
                <button className="chip suggest" onClick={() => onSelectVehicle(inc.suggested_vehicle!)}>send {inc.suggested_vehicle}</button>
              )}
              <em>{humanize(inc.alert_kind)} · {new Date(inc.ts).toLocaleTimeString()}</em>
            </div>
          </li>
        ))}
      </ul>
    </div>
  );
}
