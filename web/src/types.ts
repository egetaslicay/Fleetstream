// Mirrors the JSON shapes in internal/events and internal/gateway.

export type VehicleState = "idle" | "en_route_pickup" | "on_trip" | "charging" | "offline";
export type RideStatus = "requested" | "assigned" | "picked_up" | "completed" | "vehicle_fault" | "unserved";
export type Severity = "info" | "warning" | "critical";

export interface Point {
  lat: number;
  lng: number;
}

export interface Telemetry {
  vehicle_id: string;
  position: Point;
  battery_pct: number;
  state: VehicleState;
  ride_id?: string;
  speed_mps: number;
  ts: string;
}

export interface Ride {
  ride_id: string;
  vehicle_id?: string;
  status: RideStatus;
  pickup: Point;
  dropoff: Point;
  pickup_eta_s?: number;
  attempt?: number;
  requested_at: string;
  updated_at: string;
}

export interface Alert {
  vehicle_id?: string;
  ride_id?: string;
  kind: string;
  severity: Severity;
  message: string;
  ts: string;
}

export interface Incident {
  id: string;
  alert_kind: string;
  vehicle_id?: string;
  ride_id?: string;
  severity: Severity;
  headline: string;
  summary: string;
  actions: string[];
  suggested_vehicle?: string;
  source: "claude" | "rules";
  latency_ms: number;
  ts: string;
}

export interface Stats {
  requested: number;
  assigned: number;
  completed: number;
  unserved: number;
  faults: number;
  redispatched: number;
  avg_pickup_eta_s: number;
  p95_assign_latency_ms: number;
  by_state: Partial<Record<VehicleState, number>>;
  events_per_sec: number;
  fleet_avg_battery: number;
}

export interface Snapshot {
  vehicles: Telemetry[];
  rides: Ride[];
  alerts: Alert[];
  incidents: Incident[];
  stats: Stats;
  at: string;
}
