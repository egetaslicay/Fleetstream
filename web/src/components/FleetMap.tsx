import { useEffect, useRef, useState } from "react";
import { project, STATE_COLORS, STATE_LABELS, unproject } from "../format";
import type { Point, Snapshot, VehicleState } from "../types";

// Approximate geography so the map reads as Austin: Lady Bird Lake / Colorado River and I-35.
const RIVER: [number, number][] = [[30.291, -97.83], [30.283, -97.8], [30.272, -97.785], [30.265, -97.77], [30.262, -97.75], [30.258, -97.735], [30.252, -97.72], [30.248, -97.7], [30.245, -97.66]];
const I35: [number, number][] = [[30.2, -97.765], [30.235, -97.748], [30.26, -97.737], [30.29, -97.725], [30.33, -97.705], [30.36, -97.69]];

interface Props {
  snapshot: Snapshot | null;
  highlight: string | null;
  onRequest: (pickup: Point, dropoff: Point) => void;
}

export function FleetMap({ snapshot, highlight, onRequest }: Props) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const latest = useRef({ snapshot, highlight, draft: null as Point | null });
  const [draft, setDraft] = useState<Point | null>(null);
  latest.current = { snapshot, highlight, draft };

  useEffect(() => {
    const canvas = canvasRef.current!;
    const ctx = canvas.getContext("2d")!;
    let frame = 0;
    let raf = 0;

    const resize = () => {
      const r = canvas.getBoundingClientRect();
      const dpr = window.devicePixelRatio || 1;
      canvas.width = r.width * dpr;
      canvas.height = r.height * dpr;
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    };
    resize();
    window.addEventListener("resize", resize);

    const line = (pts: [number, number][], color: string, width: number, w: number, h: number) => {
      ctx.beginPath();
      pts.forEach(([lat, lng], i) => {
        const [x, y] = project({ lat, lng }, w, h);
        if (i) ctx.lineTo(x, y);
        else ctx.moveTo(x, y);
      });
      ctx.strokeStyle = color;
      ctx.lineWidth = width;
      ctx.stroke();
    };

    const draw = () => {
      frame++;
      const { width: w, height: h } = canvas.getBoundingClientRect();
      const { snapshot: s, highlight: hl, draft: d } = latest.current;
      ctx.clearRect(0, 0, w, h);

      ctx.strokeStyle = "#161b22";
      ctx.lineWidth = 1;
      for (let x = 0; x < w; x += 40) { ctx.beginPath(); ctx.moveTo(x, 0); ctx.lineTo(x, h); ctx.stroke(); }
      for (let y = 0; y < h; y += 40) { ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(w, y); ctx.stroke(); }
      line(RIVER, "#173a5e", 10, w, h);
      line(I35, "#2d333b", 4, w, h);

      if (s) {
        const rideByVehicle = new Map(s.rides.filter((r) => r.vehicle_id).map((r) => [r.vehicle_id!, r]));

        // Waiting riders pulse.
        const k = (frame % 60) / 60;
        for (const r of s.rides) {
          if (r.status !== "requested") continue;
          const [x, y] = project(r.pickup, w, h);
          ctx.beginPath(); ctx.arc(x, y, 4 + k * 12, 0, Math.PI * 2);
          ctx.strokeStyle = `rgba(230,237,243,${1 - k})`; ctx.lineWidth = 1.5; ctx.stroke();
          ctx.beginPath(); ctx.arc(x, y, 3, 0, Math.PI * 2); ctx.fillStyle = "#e6edf3"; ctx.fill();
        }

        // Routes to pickup / drop-off.
        for (const v of s.vehicles) {
          const r = rideByVehicle.get(v.vehicle_id);
          if (!r || (v.state !== "en_route_pickup" && v.state !== "on_trip")) continue;
          const target = v.state === "on_trip" ? r.dropoff : r.pickup;
          const [a, b] = project(v.position, w, h);
          const [c, e] = project(target, w, h);
          ctx.setLineDash([4, 4]);
          ctx.beginPath(); ctx.moveTo(a, b); ctx.lineTo(c, e);
          ctx.strokeStyle = STATE_COLORS[v.state] + "88"; ctx.lineWidth = 1.2; ctx.stroke();
          ctx.setLineDash([]);
          ctx.fillStyle = STATE_COLORS[v.state];
          ctx.fillRect(c - 3, e - 3, 6, 6);
        }

        // Vehicles.
        for (const v of s.vehicles) {
          const [x, y] = project(v.position, w, h);
          const color = STATE_COLORS[v.state] ?? "#888";
          ctx.beginPath(); ctx.arc(x, y, 5, 0, Math.PI * 2);
          ctx.fillStyle = color; ctx.shadowColor = color;
          ctx.shadowBlur = v.state === "offline" ? 14 : 6;
          ctx.fill(); ctx.shadowBlur = 0;
          const selected = v.vehicle_id === hl;
          if (selected) {
            ctx.beginPath(); ctx.arc(x, y, 11 + Math.sin(frame / 6) * 2, 0, Math.PI * 2);
            ctx.strokeStyle = "#ffffff"; ctx.lineWidth = 2; ctx.stroke();
          }
          if (selected || v.state === "offline") {
            ctx.font = "600 11px system-ui";
            ctx.fillStyle = selected ? "#ffffff" : "#f85149";
            ctx.fillText(v.vehicle_id, x + 10, y + 4);
          }
        }
      }

      if (d) {
        const [x, y] = project(d, w, h);
        ctx.beginPath(); ctx.arc(x, y, 6, 0, Math.PI * 2);
        ctx.strokeStyle = "#1f6feb"; ctx.lineWidth = 2; ctx.stroke();
      }
      raf = requestAnimationFrame(draw);
    };
    raf = requestAnimationFrame(draw);
    return () => {
      cancelAnimationFrame(raf);
      window.removeEventListener("resize", resize);
    };
  }, []);

  const onClick = (e: React.MouseEvent<HTMLCanvasElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const p = unproject(e.clientX - r.left, e.clientY - r.top, r.width, r.height);
    if (!draft) {
      setDraft(p);
    } else {
      onRequest(draft, p);
      setDraft(null);
    }
  };

  return (
    <div className="card map">
      <canvas ref={canvasRef} onClick={onClick} />
      <div className="legend">
        {(Object.keys(STATE_COLORS) as VehicleState[]).map((s) => (
          <span key={s} style={{ "--c": STATE_COLORS[s] } as React.CSSProperties}>{STATE_LABELS[s]}</span>
        ))}
      </div>
      <div className="hint">{draft ? "Now click the drop-off" : "Click the map to set a pickup, then a drop-off"}</div>
    </div>
  );
}
