import { describe, expect, it } from "vitest";
import { formatDuration, project, unproject } from "./format";

describe("formatDuration", () => {
  it("formats seconds and minutes", () => {
    expect(formatDuration(42)).toBe("42s");
    expect(formatDuration(372)).toBe("6m 12s");
    expect(formatDuration(0)).toBe("–");
  });
});

describe("map projection", () => {
  it("round-trips a point", () => {
    const p = { lat: 30.2672, lng: -97.7431 };
    const [x, y] = project(p, 800, 600);
    const q = unproject(x, y, 800, 600);
    expect(q.lat).toBeCloseTo(p.lat, 6);
    expect(q.lng).toBeCloseTo(p.lng, 6);
  });
});
