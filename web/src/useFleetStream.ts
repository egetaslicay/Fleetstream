import { useEffect, useState } from "react";
import type { Point, Snapshot } from "./types";

// Subscribes to the gateway's Server-Sent Events stream and reconnects on drop.
export function useFleetStream(): { snapshot: Snapshot | null; connected: boolean } {
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const [connected, setConnected] = useState(false);

  useEffect(() => {
    let es: EventSource | null = null;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const connect = () => {
      es = new EventSource("/api/stream");
      es.onmessage = (e) => {
        setConnected(true);
        setSnapshot(JSON.parse(e.data) as Snapshot);
      };
      es.onerror = () => {
        setConnected(false);
        es?.close();
        retry = setTimeout(connect, 1500);
      };
    };
    connect();
    return () => {
      es?.close();
      clearTimeout(retry);
    };
  }, []);

  return { snapshot, connected };
}

export async function requestRide(body?: { pickup: Point; dropoff: Point }): Promise<void> {
  await fetch("/api/rides", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body ?? {}),
  });
}
