import { humanize } from "../format";
import type { Alert } from "../types";

interface Props {
  alerts: Alert[];
  onSelectVehicle: (id: string) => void;
}

export function AlertsFeed({ alerts, onSelectVehicle }: Props) {
  return (
    <div className="card panel">
      <h3>Live alerts · fleet.alerts</h3>
      <ul>
        {alerts.map((a, i) => (
          <li key={`${a.ts}-${i}`} className={`alert ${a.severity}`}
            onClick={() => a.vehicle_id && onSelectVehicle(a.vehicle_id)}>
            <i />
            <div>
              <b>{humanize(a.kind)}</b> {a.vehicle_id && <code>{a.vehicle_id}</code>} {a.ride_id && <code>{a.ride_id}</code>}
              <br />
              <em>{a.message}</em>
            </div>
            <em>{new Date(a.ts).toLocaleTimeString()}</em>
          </li>
        ))}
      </ul>
    </div>
  );
}
