import type { Point, VehicleState } from "./types";

export const STATE_COLORS: Record<VehicleState, string> = {
  idle: "#3fb950",
  en_route_pickup: "#d29922",
  on_trip: "#58a6ff",
  charging: "#a371f7",
  offline: "#f85149",
};

export const STATE_LABELS: Record<VehicleState, string> = {
  idle: "idle",
  en_route_pickup: "to pickup",
  on_trip: "on trip",
  charging: "charging",
  offline: "offline",
};

export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return "–";
  if (seconds < 60) return `${Math.round(seconds)}s`;
  const m = Math.floor(seconds / 60);
  return `${m}m ${Math.round(seconds % 60)}s`;
}

export function humanize(kind: string): string {
  return kind.replace(/_/g, " ");
}

// Austin service area; must match geo.Austin in Go.
export const BOUNDS = { minLat: 30.2, maxLat: 30.36, minLng: -97.83, maxLng: -97.66 };

export function project(p: Point, w: number, h: number): [number, number] {
  return [
    ((p.lng - BOUNDS.minLng) / (BOUNDS.maxLng - BOUNDS.minLng)) * w,
    ((BOUNDS.maxLat - p.lat) / (BOUNDS.maxLat - BOUNDS.minLat)) * h,
  ];
}

export function unproject(x: number, y: number, w: number, h: number): Point {
  return {
    lat: BOUNDS.maxLat - (y / h) * (BOUNDS.maxLat - BOUNDS.minLat),
    lng: BOUNDS.minLng + (x / w) * (BOUNDS.maxLng - BOUNDS.minLng),
  };
}
