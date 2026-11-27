import { formatDuration, STATE_COLORS } from "../format";
import type { Snapshot, VehicleState } from "../types";

export function KpiGrid({ snapshot }: { snapshot: Snapshot | null }) {
  if (!snapshot) return <div className="card kpis-loading">Waiting for fleet data…</div>;
  const { stats, vehicles, rides } = snapshot;
  const n = vehicles.length;
  const offline = stats.by_state.offline ?? 0;
  const tiles: [string, string][] = [
    [`${n - offline} / ${n}`, "vehicles online"],
    [String(rides.filter((r) => r.status === "requested").length), "riders waiting"],
    [stats.assigned ? formatDuration(stats.avg_pickup_eta_s) : "–", "avg pickup ETA"],
    [`${Math.round(stats.p95_assign_latency_ms)} ms`, "p95 request → assign"],
    [String(stats.completed), "rides completed"],
    [`${Math.round(stats.fleet_avg_battery)}%`, "fleet avg battery"],
    [String(stats.redispatched), "re-dispatches"],
    [String(stats.unserved), "unserved"],
  ];
  return (
    <div className="card">
      <div className="kpis">
        {tiles.map(([value, label]) => (
          <div className="kpi" key={label}>
            <b>{value}</b>
            <small>{label}</small>
          </div>
        ))}
      </div>
      <div className="bar">
        {(Object.keys(STATE_COLORS) as VehicleState[]).map((s) => (
          <div key={s} title={`${s}: ${stats.by_state[s] ?? 0}`}
            style={{ width: `${((stats.by_state[s] ?? 0) / Math.max(n, 1)) * 100}%`, background: STATE_COLORS[s] }} />
        ))}
      </div>
    </div>
  );
}
