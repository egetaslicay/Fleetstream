import { useEffect, useState } from "react";
import { AlertsFeed } from "./components/AlertsFeed";
import { CopilotPanel } from "./components/CopilotPanel";
import { FleetMap } from "./components/FleetMap";
import { KpiGrid } from "./components/KpiGrid";
import { requestRide, useFleetStream } from "./useFleetStream";

export function App() {
  const { snapshot, connected } = useFleetStream();
  const [highlight, setHighlight] = useState<string | null>(null);

  // Clear the map highlight after a few seconds.
  useEffect(() => {
    if (!highlight) return;
    const t = setTimeout(() => setHighlight(null), 6000);
    return () => clearTimeout(t);
  }, [highlight]);

  return (
    <>
      <header>
        <div className={`dot ${connected ? "" : "down"}`} />
        <h1>FleetStream</h1>
        <span className="sub">Robotaxi operations · Austin</span>
        <span className="spacer" />
        <span className="sub">{snapshot ? `${Math.round(snapshot.stats.events_per_sec)} events/s` : ""}</span>
        <button className="ghost" onClick={() => Promise.all(Array.from({ length: 10 }, () => requestRide()))}>Demand surge ×10</button>
        <button onClick={() => requestRide()}>Request ride</button>
      </header>
      <main>
        <FleetMap snapshot={snapshot} highlight={highlight} onRequest={(pickup, dropoff) => requestRide({ pickup, dropoff })} />
        <aside>
          <KpiGrid snapshot={snapshot} />
          <CopilotPanel incidents={snapshot?.incidents ?? []} onSelectVehicle={setHighlight} />
          <AlertsFeed alerts={snapshot?.alerts ?? []} onSelectVehicle={setHighlight} />
        </aside>
      </main>
    </>
  );
}
